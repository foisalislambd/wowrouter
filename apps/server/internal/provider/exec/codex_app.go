package exec

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"
)

// Codex app-server: JSON-RPC 2.0 to the Codex CLI, which owns and refreshes
// its own ChatGPT sign-in (~/.codex/auth.json). Two transports, as OmniRoute
// documents: a WebSocket sidecar (WOWROUTER_CODEX_APPSERVER_WS + capability
// token), or a locally spawned `codex app-server` over stdio.
// Turn flow: initialize -> thread/start -> turn/start, then
// item/agentMessage/delta notifications until turn/completed. Approval
// prompts from the server are denied unless the operator opts in, because
// they gate Codex's own host execution.

func resolveCodexBin() (string, bool) {
	for _, name := range []string{"CODEX_BIN", "CLI_CODEX_BIN"} {
		if env := strings.TrimSpace(os.Getenv(name)); env != "" {
			return lookPath(env)
		}
	}
	if isWindows() {
		if found := firstExisting(
			homeJoin("AppData", "Local", "Programs", "codex", "codex.exe"),
		); found != "" {
			return found, true
		}
		return lookPath("codex.exe")
	}
	if found := firstExisting(homeJoin(".local", "bin", "codex")); found != "" {
		return found, true
	}
	return lookPath("codex")
}

type codexConfig struct {
	wsURL       string
	token       string
	cwd         string
	approval    string
	sandbox     string
	autoApprove bool
}

func codexAppConfig() codexConfig {
	get := func(names ...string) string {
		for _, name := range names {
			if value := strings.TrimSpace(os.Getenv(name)); value != "" {
				return value
			}
		}
		return ""
	}
	cfg := codexConfig{
		wsURL:    get("WOWROUTER_CODEX_APPSERVER_WS", "OMNIROUTE_CODEX_APPSERVER_WS"),
		token:    get("WOWROUTER_CODEX_APPSERVER_WS_TOKEN", "OMNIROUTE_CODEX_APPSERVER_WS_TOKEN"),
		cwd:      get("WOWROUTER_CODEX_APPSERVER_CWD", "OMNIROUTE_CODEX_APPSERVER_CWD"),
		approval: get("WOWROUTER_CODEX_APPSERVER_APPROVAL", "OMNIROUTE_CODEX_APPSERVER_APPROVAL"),
		sandbox:  get("WOWROUTER_CODEX_APPSERVER_SANDBOX", "OMNIROUTE_CODEX_APPSERVER_SANDBOX"),
	}
	if cfg.token == "" {
		if file := get("WOWROUTER_CODEX_APPSERVER_WS_TOKEN_FILE", "OMNIROUTE_CODEX_APPSERVER_WS_TOKEN_FILE"); file != "" {
			if raw, err := os.ReadFile(file); err == nil {
				cfg.token = strings.TrimSpace(string(raw))
			}
		}
	}
	if cfg.cwd == "" {
		cfg.cwd, _ = os.Getwd()
	}
	if cfg.approval == "" {
		cfg.approval = "never"
	}
	if cfg.sandbox == "" {
		cfg.sandbox = "workspace-write"
	}
	switch strings.ToLower(get("WOWROUTER_CODEX_APPSERVER_AUTO_APPROVE", "OMNIROUTE_CODEX_APPSERVER_AUTO_APPROVE")) {
	case "true", "1", "yes":
		cfg.autoApprove = true
	}
	return cfg
}

// rpcTransport is one JSON-RPC message channel (stdio lines or WS frames).
type rpcTransport interface {
	Send(raw []byte) error
	Recv() ([]byte, error)
	Close() error
}

type stdioTransport struct {
	cmd   *exec.Cmd
	stdin interface {
		Write([]byte) (int, error)
		Close() error
	}
	reader *bufio.Reader
}

func (t *stdioTransport) Send(raw []byte) error {
	_, err := t.stdin.Write(append(raw, '\n'))
	return err
}
func (t *stdioTransport) Recv() ([]byte, error) {
	line, err := readLineLimited(t.reader, 16<<20)
	return []byte(strings.TrimSpace(line)), err
}
func (t *stdioTransport) Close() error {
	_ = t.stdin.Close()
	if t.cmd.Process != nil {
		_ = t.cmd.Process.Kill()
	}
	return t.cmd.Wait()
}

var codexApprovalMethods = map[string]bool{
	"item/commandExecution/requestApproval": true,
	"item/fileChange/requestApproval":       true,
	"item/permissions/requestApproval":      true,
	"applyPatchApproval":                    true,
	"execCommandApproval":                   true,
}

type rpcClient struct {
	transport   rpcTransport
	nextID      int
	autoApprove bool
	// onNotification receives server notifications; returning an error ends
	// the current request wait. done reports a terminal notification.
	onNotification func(method string, params json.RawMessage) (done bool, err error)
}

func (c *rpcClient) send(payload map[string]any) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	return c.transport.Send(raw)
}

// request sends one JSON-RPC request and waits for its response, handling
// notifications and server requests on the way.
func (c *rpcClient) request(method string, params any) (json.RawMessage, error) {
	c.nextID++
	id := c.nextID
	if err := c.send(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}); err != nil {
		return nil, err
	}
	for {
		raw, err := c.transport.Recv()
		if len(raw) > 0 {
			result, done, handleErr := c.handle(raw, id)
			if handleErr != nil {
				return nil, handleErr
			}
			if done {
				return result, nil
			}
		}
		if err != nil {
			return nil, fmt.Errorf("codex app-server connection closed during %s: %w", method, err)
		}
	}
}

// waitTurn reads notifications until a terminal one arrives.
func (c *rpcClient) waitTurn() error {
	for {
		raw, err := c.transport.Recv()
		if len(raw) > 0 {
			_, _, handleErr := c.handle(raw, -1)
			if handleErr != nil {
				if handleErr == errTurnDone {
					return nil
				}
				return handleErr
			}
		}
		if err != nil {
			return fmt.Errorf("codex app-server connection closed during turn: %w", err)
		}
	}
}

var errTurnDone = fmt.Errorf("turn done")

// handle dispatches one inbound message. It returns the result when the
// awaited response (wantID) arrives.
func (c *rpcClient) handle(raw []byte, wantID int) (json.RawMessage, bool, error) {
	var msg struct {
		ID     *int            `json:"id"`
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(raw, &msg) != nil {
		return nil, false, nil // non-JSON banner line
	}
	if msg.ID != nil && msg.Method == "" {
		if *msg.ID != wantID {
			return nil, false, nil
		}
		if msg.Error != nil {
			return nil, false, fmt.Errorf("codex app-server error %d: %s", msg.Error.Code, msg.Error.Message)
		}
		return msg.Result, true, nil
	}
	if msg.ID != nil && msg.Method != "" {
		// Server -> client request: always answer so the turn never stalls.
		if codexApprovalMethods[msg.Method] {
			decision := "denied"
			note := "router: denied by default (set WOWROUTER_CODEX_APPSERVER_AUTO_APPROVE to opt in)"
			if c.autoApprove {
				decision = "approved"
				note = "router: harness-controlled execution"
			}
			_ = c.send(map[string]any{"jsonrpc": "2.0", "id": *msg.ID,
				"result": map[string]any{"decision": decision, "note": note}})
			return nil, false, nil
		}
		_ = c.send(map[string]any{"jsonrpc": "2.0", "id": *msg.ID,
			"error": map[string]any{"code": -32601, "message": "router: unsupported server request " + msg.Method}})
		return nil, false, nil
	}
	if msg.Method != "" && c.onNotification != nil {
		done, err := c.onNotification(msg.Method, msg.Params)
		if err != nil {
			return nil, false, err
		}
		if done {
			return nil, false, errTurnDone
		}
	}
	return nil, false, nil
}

func codexAppChat(ctx context.Context, model, _ string, body []byte) (int, string, error) {
	cfg := codexAppConfig()
	ctx, cancel := context.WithTimeout(ctx, envDuration("CODEX_APPSERVER_TIMEOUT_MS", 10*time.Minute))
	defer cancel()

	var transport rpcTransport
	if cfg.wsURL != "" {
		if cfg.token == "" {
			return http.StatusServiceUnavailable, "", fmt.Errorf(
				"codex app-server WebSocket is configured but no capability token: set WOWROUTER_CODEX_APPSERVER_WS_TOKEN or WOWROUTER_CODEX_APPSERVER_WS_TOKEN_FILE")
		}
		ws, err := dialWebSocket(ctx, cfg.wsURL, cfg.token)
		if err != nil {
			return http.StatusBadGateway, "", fmt.Errorf(
				"cannot reach codex app-server at %s: %w. Start it with `codex app-server --listen %s --ws-auth capability-token` and sign in with `codex login`",
				cfg.wsURL, err, cfg.wsURL)
		}
		transport = ws
	} else {
		bin, found := resolveCodexBin()
		if !found {
			status, err := missingBinary("codex",
				"Install the Codex CLI or set CODEX_BIN, or set WOWROUTER_CODEX_APPSERVER_WS to a running app-server.",
				"Then run `codex login`.")
			return status, "", err
		}
		if err := PermitLocalCLI(ctx, bin); err != nil {
			return http.StatusForbidden, "", err
		}
		cmd := exec.CommandContext(ctx, bin, "app-server")
		cmd.Dir = cfg.cwd
		stdin, err := cmd.StdinPipe()
		if err != nil {
			return http.StatusBadGateway, "", err
		}
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			return http.StatusBadGateway, "", err
		}
		var stderr strings.Builder
		cmd.Stderr = &limitedWriter{builder: &stderr, limit: 4000}
		if err := cmd.Start(); err != nil {
			if isNotFound(err, "") {
				status, missErr := missingBinary("codex",
					"Install the Codex CLI or set CODEX_BIN.", "Then run `codex login`.")
				return status, "", missErr
			}
			return http.StatusBadGateway, "", err
		}
		transport = &stdioTransport{cmd: cmd, stdin: stdin, reader: bufio.NewReaderSize(stdout, 64*1024)}
	}
	defer transport.Close()

	var text strings.Builder
	client := &rpcClient{transport: transport, autoApprove: cfg.autoApprove}
	client.onNotification = func(method string, params json.RawMessage) (bool, error) {
		var doc struct {
			Delta string `json:"delta"`
			Error *struct {
				Message string `json:"message"`
			} `json:"error"`
			WillRetry bool `json:"willRetry"`
		}
		_ = json.Unmarshal(params, &doc)
		switch method {
		case "item/agentMessage/delta":
			text.WriteString(doc.Delta)
			emitDelta(ctx, doc.Delta)
		case "turn/completed":
			return true, nil
		case "error":
			if doc.WillRetry {
				return false, nil
			}
			message := "codex app-server reported an error"
			if doc.Error != nil && doc.Error.Message != "" {
				message = doc.Error.Message
			}
			if strings.Contains(strings.ToLower(message), "usage limit") {
				return false, fmt.Errorf("codex usage limit exceeded: %s", message)
			}
			return false, fmt.Errorf("%s (check `codex login`)", message)
		}
		return false, nil
	}

	if _, err := client.request("initialize", map[string]any{
		"clientInfo":   map[string]any{"name": "wowrouter-codex-app-server", "title": nil, "version": "1.0"},
		"capabilities": nil,
	}); err != nil {
		return http.StatusBadGateway, "", err
	}
	threadResult, err := client.request("thread/start", map[string]any{
		"cwd": cfg.cwd, "approvalPolicy": cfg.approval, "sandbox": cfg.sandbox,
	})
	if err != nil {
		return http.StatusBadGateway, "", err
	}
	var thread struct {
		ThreadID string `json:"threadId"`
		Thread   struct {
			ID string `json:"id"`
		} `json:"thread"`
	}
	_ = json.Unmarshal(threadResult, &thread)
	threadID := thread.Thread.ID
	if threadID == "" {
		threadID = thread.ThreadID
	}
	if threadID == "" {
		return http.StatusBadGateway, "", fmt.Errorf("codex app-server thread/start returned no thread id; check `codex login`")
	}
	turnParams := map[string]any{
		"threadId": threadID,
		"input": []any{map[string]any{
			"type": "text", "text": flattenPrompt(body), "text_elements": []any{},
		}},
	}
	if trimmed := strings.TrimSpace(model); trimmed != "" {
		turnParams["model"] = trimmed
	}
	if _, err := client.request("turn/start", turnParams); err != nil {
		return http.StatusBadGateway, "", err
	}
	if err := client.waitTurn(); err != nil {
		if strings.Contains(err.Error(), "usage limit") {
			return http.StatusTooManyRequests, "", err
		}
		return http.StatusBadGateway, "", err
	}
	if strings.TrimSpace(text.String()) == "" {
		return http.StatusBadGateway, "", fmt.Errorf("codex app-server completed without model output; check `codex login`")
	}
	return http.StatusOK, strings.TrimSpace(text.String()), nil
}
