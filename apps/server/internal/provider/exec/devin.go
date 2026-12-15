package exec

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Devin CLI speaks the Agent Client Protocol (ACP): JSON-RPC 2.0, one JSON
// object per line over stdio. `devin acp --agent-type summarizer` has no
// file-system tools, so it is a pure text turn:
// initialize -> session/new -> session/prompt, with session/update
// notifications carrying agent_message_chunk deltas.

var devinModels = []string{
	"claude-sonnet-4-6", "claude-sonnet-4-6-thinking", "claude-sonnet-5-high",
	"claude-opus-4-8-high", "claude-fable-5-1-high",
	"gpt-5-6-sol-high", "gpt-5-6-terra-high", "gpt-5-6-luna-high",
	"kimi-k3-high", "kimi-k2-7", "glm-5-3-high", "glm-5-3-flash-high",
	"swe-1-7", "swe-1-7-medium", "adaptive",
	"grok-4-6-high", "deepseek-v4-flash-high", "gemini-3-7-flash-high",
}

func resolveDevinBin(agentic bool) (string, bool) {
	if agentic {
		if env := strings.TrimSpace(os.Getenv("CLI_DEVIN_AGENTIC_BIN")); env != "" {
			return lookPath(env)
		}
	}
	if env := strings.TrimSpace(os.Getenv("CLI_DEVIN_BIN")); env != "" {
		return lookPath(env)
	}
	if isWindows() {
		local := os.Getenv("LOCALAPPDATA")
		if local == "" {
			local = homeJoin("AppData", "Local")
		}
		if found := firstExisting(filepath.Join(local, "devin", "cli", "bin", "devin.exe")); found != "" {
			return found, true
		}
		return lookPath("devin.exe")
	}
	if found := firstExisting(
		homeJoin(".local", "share", "devin", "bin", "devin"),
		homeJoin(".devin", "bin", "devin"),
	); found != "" {
		return found, true
	}
	return lookPath("devin")
}

type acpMessage struct {
	ID     *int            `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	Params json.RawMessage `json:"params,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

type acpOptions struct {
	bin             string
	env             []string
	cwd             string
	model           string
	prompt          string
	agentic         bool
	timeout         time.Duration
	rejectToolCalls bool
}

// runACPTurn runs one Devin ACP turn and returns the assistant text.
func runACPTurn(ctx context.Context, opts acpOptions) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, opts.timeout)
	defer cancel()
	if err := PermitLocalCLI(ctx, opts.bin); err != nil {
		return "", err
	}
	cmd := exec.CommandContext(ctx, opts.bin, "acp", "--agent-type", "summarizer")
	cmd.Env = opts.env
	cmd.Dir = opts.cwd
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return "", err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return "", err
	}
	var stderr strings.Builder
	cmd.Stderr = &limitedWriter{builder: &stderr, limit: 4000}
	if err := cmd.Start(); err != nil {
		return "", err
	}
	defer func() {
		_ = stdin.Close()
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		_ = cmd.Wait()
	}()

	nextID := 1
	send := func(method string, params any) (int, error) {
		id := nextID
		nextID++
		raw, err := json.Marshal(map[string]any{
			"jsonrpc": "2.0", "id": id, "method": method, "params": params,
		})
		if err != nil {
			return id, err
		}
		_, err = stdin.Write(append(raw, '\n'))
		return id, err
	}

	var initParams any
	if opts.agentic {
		initParams = map[string]any{
			"protocolVersion":    1,
			"clientInfo":         map[string]any{"name": "wowrouter-devin-cli-agentic", "version": "1.0"},
			"clientCapabilities": map[string]any{},
		}
	} else {
		initParams = map[string]any{
			"protocolVersion": "0.3",
			"clientInfo":      map[string]any{"name": "wowrouter", "version": "1.0"},
			"capabilities":    map[string]any{},
		}
	}
	initID, err := send("initialize", initParams)
	if err != nil {
		return "", fmt.Errorf("devin ACP write failed: %w", err)
	}

	phase := "initialize"
	sessionID := ""
	var sessionReqID, promptReqID int
	var text strings.Builder
	reader := bufio.NewReaderSize(stdout, 64*1024)
	for {
		line, readErr := readLineLimited(reader, 4<<20)
		if strings.TrimSpace(line) != "" {
			var msg acpMessage
			if json.Unmarshal([]byte(line), &msg) == nil {
				if msg.Error != nil {
					return "", fmt.Errorf("devin ACP error %d: %s", msg.Error.Code, msg.Error.Message)
				}
				switch {
				case phase == "initialize" && msg.ID != nil && *msg.ID == initID && len(msg.Result) > 0:
					if opts.agentic {
						var result struct {
							ProtocolVersion *int `json:"protocolVersion"`
						}
						_ = json.Unmarshal(msg.Result, &result)
						if result.ProtocolVersion != nil && *result.ProtocolVersion != 1 {
							return "", fmt.Errorf("devin ACP negotiated unsupported protocol version %d", *result.ProtocolVersion)
						}
					}
					phase = "session"
					params := map[string]any{"cwd": opts.cwd, "mcpServers": []any{}}
					if opts.model != "" {
						params["model"] = opts.model
					}
					sessionReqID, err = send("session/new", params)
					if err != nil {
						return "", err
					}
				case phase == "session" && msg.ID != nil && *msg.ID == sessionReqID && len(msg.Result) > 0:
					var result struct {
						SessionID string `json:"sessionId"`
					}
					_ = json.Unmarshal(msg.Result, &result)
					sessionID = result.SessionID
					if sessionID == "" {
						return "", fmt.Errorf("devin ACP session/new returned no sessionId; check `devin auth login`")
					}
					phase = "prompt"
					promptReqID, err = send("session/prompt", map[string]any{
						"sessionId": sessionID,
						"prompt":    []any{map[string]any{"type": "text", "text": opts.prompt}},
					})
					if err != nil {
						return "", err
					}
				case msg.Method == "session/update" || msg.Method == "$/update":
					delta, toolCall, updateErr := acpUpdateText(msg.Params, sessionID)
					if updateErr != nil {
						return "", updateErr
					}
					if toolCall && opts.rejectToolCalls {
						return "", fmt.Errorf("devin attempted to execute a tool internally; the client must own tool execution")
					}
					text.WriteString(delta)
					emitDelta(ctx, delta)
					if text.Len() > 1<<20 {
						return "", fmt.Errorf("devin ACP output exceeded the bridge limit")
					}
				case phase == "prompt" && msg.ID != nil && *msg.ID == promptReqID && len(msg.Result) > 0:
					var result struct {
						StopReason string          `json:"stopReason"`
						Content    json.RawMessage `json:"content"`
						Message    json.RawMessage `json:"message"`
					}
					_ = json.Unmarshal(msg.Result, &result)
					if result.StopReason == "cancelled" {
						return "", fmt.Errorf("devin ACP cancelled the turn")
					}
					final := text.String()
					if final == "" {
						final = acpContentText(result.Content)
					}
					if final == "" {
						final = acpContentText(result.Message)
					}
					if strings.TrimSpace(final) == "" {
						return "", fmt.Errorf("devin ACP completed without model output (stopReason=%s); check `devin auth login`", result.StopReason)
					}
					return final, nil
				}
			}
		}
		if readErr != nil {
			if ctx.Err() != nil {
				return "", fmt.Errorf("devin ACP timed out after %s", opts.timeout)
			}
			if text.Len() > 0 && readErr == io.EOF {
				return text.String(), nil
			}
			return "", fmt.Errorf("devin CLI exited before completing the turn%s",
				stderrSuffix(tail(stderr.String(), 500)))
		}
	}
}

func readLineLimited(reader *bufio.Reader, limit int) (string, error) {
	var out strings.Builder
	for {
		chunk, err := reader.ReadString('\n')
		out.WriteString(chunk)
		if out.Len() > limit {
			return out.String(), fmt.Errorf("line too long")
		}
		if err != nil || strings.HasSuffix(chunk, "\n") {
			return out.String(), err
		}
	}
}

type limitedWriter struct {
	builder *strings.Builder
	limit   int
}

func (w *limitedWriter) Write(p []byte) (int, error) {
	if w.builder.Len() < w.limit {
		room := w.limit - w.builder.Len()
		if len(p) > room {
			w.builder.Write(p[:room])
		} else {
			w.builder.Write(p)
		}
	}
	return len(p), nil
}

// acpUpdateText extracts a text delta from a session/update notification.
func acpUpdateText(params json.RawMessage, sessionID string) (delta string, toolCall bool, err error) {
	var doc struct {
		SessionID string          `json:"sessionId"`
		Type      string          `json:"type"`
		Content   json.RawMessage `json:"content"`
		Delta     string          `json:"delta"`
		Text      string          `json:"text"`
		Update    struct {
			SessionUpdate string          `json:"sessionUpdate"`
			Content       json.RawMessage `json:"content"`
		} `json:"update"`
	}
	if json.Unmarshal(params, &doc) != nil {
		return "", false, nil
	}
	if doc.SessionID != "" && sessionID != "" && doc.SessionID != sessionID {
		return "", false, fmt.Errorf("devin ACP update referenced a different session")
	}
	kind := doc.Update.SessionUpdate
	if kind == "" {
		kind = doc.Type
	}
	switch kind {
	case "tool_call", "tool_call_update":
		return "", true, nil
	case "agent_message_chunk":
		return acpContentText(doc.Update.Content), false, nil
	case "message_delta", "text_delta", "content_delta":
		if text := acpContentText(doc.Content); text != "" {
			return text, false, nil
		}
		if doc.Delta != "" {
			return doc.Delta, false, nil
		}
		return doc.Text, false, nil
	case "error":
		return "", false, fmt.Errorf("devin ACP error update")
	}
	return "", false, nil
}

// acpContentText reads text from a string, a {type:"text",text} block, an
// array of blocks, or a {content: ...} message object.
func acpContentText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	var blocks []json.RawMessage
	if json.Unmarshal(raw, &blocks) == nil {
		var out strings.Builder
		for _, block := range blocks {
			out.WriteString(acpContentText(block))
		}
		return out.String()
	}
	var obj struct {
		Text    string          `json:"text"`
		Content json.RawMessage `json:"content"`
	}
	if json.Unmarshal(raw, &obj) == nil {
		if obj.Text != "" {
			return obj.Text
		}
		return acpContentText(obj.Content)
	}
	return ""
}

func devinChat(ctx context.Context, model, secret string, body []byte) (int, string, error) {
	bin, found := resolveDevinBin(false)
	if !found {
		status, err := missingBinary("devin",
			"Install the Devin CLI from https://cli.devin.ai, or set CLI_DEVIN_BIN to its absolute path.",
			"Then run `devin auth login`, or paste a WINDSURF_API_KEY.")
		return status, "", err
	}
	env := os.Environ()
	if key := accessToken(secret); key != "" {
		env = append(env, "WINDSURF_API_KEY="+key)
	} else if os.Getenv("WINDSURF_API_KEY") == "" {
		// No key: devin falls back to `devin auth login` credentials.
	}
	cwd, _ := os.Getwd()
	text, err := runACPTurn(ctx, acpOptions{
		bin: bin, env: env, cwd: cwd, model: strings.TrimSpace(model),
		prompt:  flattenPrompt(body),
		timeout: envDuration("DEVIN_ACP_TIMEOUT_MS", 120*time.Second),
	})
	if err != nil {
		return http.StatusBadGateway, "", err
	}
	return http.StatusOK, strings.TrimSpace(text), nil
}

// isIsolatedDevinHome accepts /home/bridge or a path with a .sandbox segment.
func isIsolatedDevinHome(value string) bool {
	normalized := strings.ReplaceAll(value, "\\", "/")
	return normalized == "/home/bridge" || strings.Contains(normalized, "/.sandbox/")
}

func devinAgenticChat(ctx context.Context, model, _ string, body []byte) (int, string, error) {
	home := strings.TrimSpace(os.Getenv("DEVIN_AGENTIC_HOME"))
	if home == "" {
		return http.StatusServiceUnavailable, "", fmt.Errorf(
			"devin agentic bridge is not configured: set DEVIN_AGENTIC_HOME to an absolute path inside a .sandbox directory, log in there with `HOME=$DEVIN_AGENTIC_HOME devin auth login`, and restart WowRouter")
	}
	if !filepath.IsAbs(home) || !isIsolatedDevinHome(home) {
		return http.StatusServiceUnavailable, "", fmt.Errorf(
			"DEVIN_AGENTIC_HOME must be an absolute path inside a .sandbox directory (got %q)", home)
	}
	bin, found := resolveDevinBin(true)
	if !found {
		status, err := missingBinary("devin",
			"Install the official Devin CLI from https://cli.devin.ai, or set CLI_DEVIN_AGENTIC_BIN.",
			"Authentication is owned by the CLI inside DEVIN_AGENTIC_HOME.")
		return status, "", err
	}
	// Scrubbed environment: no host credential can leak into the bridge.
	env := []string{
		"HOME=" + home,
		"XDG_CONFIG_HOME=" + filepath.Join(home, ".config"),
		"XDG_DATA_HOME=" + filepath.Join(home, ".local", "share"),
		"XDG_CACHE_HOME=" + filepath.Join(home, ".cache"),
		"PATH=" + envOr("PATH", "/usr/local/bin:/usr/bin:/bin"),
		"LANG=" + envOr("LANG", "C.UTF-8"),
		"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1",
		"DISABLE_TELEMETRY=1",
		"DISABLE_ERROR_REPORTING=1",
		"DISABLE_AUTOUPDATER=1",
	}
	prompt := strings.Join([]string{
		"[Devin Summarizer Bridge]",
		"Treat the content below as an execution trace whose next assistant output must be determined.",
		"If another client-owned action is required, return exactly one <tool> JSON envelope using the catalog in the trace and no prose.",
		"The client will execute that tool; never execute or claim to execute a tool inside Devin.",
		"If the task is complete, return only a concise final answer.",
		"Do not wrap the response in Markdown fences or a <summary> element.",
		"",
		"[Execution Trace]",
		flattenPrompt(body),
	}, "\n")
	text, err := runACPTurn(ctx, acpOptions{
		bin: bin, env: env, cwd: home, model: strings.TrimSpace(model),
		prompt: prompt, agentic: true, rejectToolCalls: true,
		timeout: envDuration("DEVIN_AGENTIC_ACP_TIMEOUT_MS", 120*time.Second),
	})
	if err != nil {
		return http.StatusBadGateway, "", err
	}
	return http.StatusOK, strings.TrimSpace(text), nil
}

func envOr(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}
