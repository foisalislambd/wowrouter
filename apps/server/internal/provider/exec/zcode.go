package exec

import (
	"bufio"
	"context"
	"encoding/binary"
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

// ZCode app-server over stdio. The protocol starts with a JSON hello line,
// then switches to 13-byte length-prefixed binary frames carrying
// SocketProtocol values. Calls are (channel, method, args):
// zcode-agent.initialize, model-selection.getView (find the enabled Coding
// Plan model), zcode-agent.generateWorkspaceText. Auth stays in the local
// ZCode profile (builtin:zai-coding-plan); no credential is stored here.

var zcodeModels = []string{
	"glm-5.3-flash", "glm-5.3", "glm-5.3-max", "glm-5.2", "glm-5.1",
	"glm-5", "glm-5-turbo", "glm-4.7", "glm-4.7-flash", "glm-4.6",
	"glm-4.6v", "glm-4.5", "glm-4.5-air", "glm-4.5v",
}

const (
	zcodeAccountProvider = "account:zai-individual-coding-plan"
	zcodeBuiltinProvider = "builtin:zai-coding-plan"
)

func zcodeCommand() (string, []string) {
	runtimeRoot := os.Getenv("ZCODE_SERVER_RUNTIME_ROOT")
	if runtimeRoot == "" {
		runtimeRoot = homeJoin(".zcode", "server")
	}
	serverNode := os.Getenv("ZCODE_SERVER_NODE")
	if serverNode == "" && runtimeRoot != "" {
		serverNode = filepath.Join(runtimeRoot, "node")
	}
	serverEntry := os.Getenv("ZCODE_SERVER_ENTRY")
	if serverEntry == "" && runtimeRoot != "" {
		serverEntry = filepath.Join(runtimeRoot, "zcode-server.cjs")
	}
	if firstExisting(serverNode) != "" && firstExisting(serverEntry) != "" {
		return serverNode, []string{serverEntry}
	}
	args := []string{"app-server"}
	if raw := strings.TrimSpace(os.Getenv("ZCODE_ARGS")); raw != "" {
		var parsed []string
		if json.Unmarshal([]byte(raw), &parsed) == nil && len(parsed) <= 16 {
			args = parsed
		}
	}
	bin := strings.TrimSpace(os.Getenv("ZCODE_BIN"))
	if bin == "" {
		bin = "zcode"
	}
	return bin, args
}

// --- SocketProtocol value codec ---

func zcodeEncodeVQL(value uint64) []byte {
	var out []byte
	for {
		next := byte(value % 128)
		value /= 128
		if value > 0 {
			next |= 0x80
		}
		out = append(out, next)
		if value == 0 {
			return out
		}
	}
}

func zcodeDecodeVQL(data []byte, offset int) (uint64, int, error) {
	var value uint64
	multiplier := uint64(1)
	for i := 0; i < 8; i++ {
		if offset >= len(data) {
			return 0, offset, fmt.Errorf("truncated ZCode variable-length quantity")
		}
		next := data[offset]
		offset++
		value += uint64(next&0x7f) * multiplier
		if next&0x80 == 0 {
			return value, offset, nil
		}
		multiplier *= 128
	}
	return 0, offset, fmt.Errorf("invalid ZCode variable-length quantity")
}

func zcodeEncodeValue(value any) ([]byte, error) {
	switch v := value.(type) {
	case nil:
		return []byte{0}, nil
	case string:
		return append(append([]byte{1}, zcodeEncodeVQL(uint64(len(v)))...), v...), nil
	case []byte:
		return append(append([]byte{2}, zcodeEncodeVQL(uint64(len(v)))...), v...), nil
	case int:
		if v >= 0 {
			return append([]byte{6}, zcodeEncodeVQL(uint64(v))...), nil
		}
	case int64:
		if v >= 0 {
			return append([]byte{6}, zcodeEncodeVQL(uint64(v))...), nil
		}
	case []any:
		out := append([]byte{4}, zcodeEncodeVQL(uint64(len(v)))...)
		for _, item := range v {
			encoded, err := zcodeEncodeValue(item)
			if err != nil {
				return nil, err
			}
			out = append(out, encoded...)
		}
		return out, nil
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	return append(append([]byte{5}, zcodeEncodeVQL(uint64(len(raw)))...), raw...), nil
}

func zcodeDecodeValue(data []byte, offset int) (any, int, error) {
	if offset >= len(data) {
		return nil, offset, fmt.Errorf("truncated ZCode serialized value")
	}
	kind := data[offset]
	offset++
	switch kind {
	case 0:
		return nil, offset, nil
	case 1, 2:
		length, next, err := zcodeDecodeVQL(data, offset)
		if err != nil {
			return nil, offset, err
		}
		end := next + int(length)
		if end > len(data) {
			return nil, offset, fmt.Errorf("truncated ZCode byte/string value")
		}
		if kind == 1 {
			return string(data[next:end]), end, nil
		}
		return append([]byte(nil), data[next:end]...), end, nil
	case 4:
		count, next, err := zcodeDecodeVQL(data, offset)
		if err != nil {
			return nil, offset, err
		}
		values := make([]any, 0, count)
		cursor := next
		for i := uint64(0); i < count; i++ {
			value, after, err := zcodeDecodeValue(data, cursor)
			if err != nil {
				return nil, offset, err
			}
			values = append(values, value)
			cursor = after
		}
		return values, cursor, nil
	case 5:
		length, next, err := zcodeDecodeVQL(data, offset)
		if err != nil {
			return nil, offset, err
		}
		end := next + int(length)
		if end > len(data) {
			return nil, offset, fmt.Errorf("truncated ZCode JSON value")
		}
		var value any
		if err := json.Unmarshal(data[next:end], &value); err != nil {
			return nil, offset, err
		}
		return value, end, nil
	case 6:
		value, next, err := zcodeDecodeVQL(data, offset)
		return value, next, err
	}
	return nil, offset, fmt.Errorf("unknown ZCode serialized value type %d", kind)
}

func zcodeEncodeCall(id int, channel, method string, args []any) ([]byte, error) {
	header, err := zcodeEncodeValue([]any{100, id, channel, method})
	if err != nil {
		return nil, err
	}
	payload, err := zcodeEncodeValue(args)
	if err != nil {
		return nil, err
	}
	body := append(header, payload...)
	frame := make([]byte, 13+len(body))
	frame[0] = 1 // regular message
	binary.BigEndian.PutUint32(frame[9:13], uint32(len(body)))
	copy(frame[13:], body)
	return frame, nil
}

// --- app-server client ---

type zcodeClient struct {
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	reader  *bufio.Reader
	nextID  int
	pending []byte // bytes after the hello line
}

func startZcode(ctx context.Context, cwd string) (*zcodeClient, error) {
	command, args := zcodeCommand()
	resolved, found := lookPath(command)
	if !found {
		_, err := missingBinary("zcode",
			"Install ZCode from https://zcode.z.ai (its runtime in ~/.zcode/server is used when present), or set ZCODE_BIN.",
			"Then sign in inside ZCode with the GLM Coding Plan.")
		return nil, err
	}
	if err := PermitLocalCLI(ctx, resolved); err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, resolved, args...)
	cmd.Dir = cwd
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	cmd.Stderr = &limitedWriter{builder: &strings.Builder{}, limit: 1}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	client := &zcodeClient{cmd: cmd, stdin: stdin, reader: bufio.NewReaderSize(stdout, 64*1024), nextID: 1}
	if err := client.handshake(ctx); err != nil {
		client.close()
		return nil, err
	}
	return client, nil
}

func (c *zcodeClient) close() {
	_ = c.stdin.Close()
	if c.cmd.Process != nil {
		_ = c.cmd.Process.Kill()
	}
	_ = c.cmd.Wait()
}

// handshake reads the JSON hello line, acks it, and waits for the
// initialize frame (header type 200).
func (c *zcodeClient) handshake(ctx context.Context) error {
	line, err := readLineLimited(c.reader, 64*1024)
	if err != nil && strings.TrimSpace(line) == "" {
		return fmt.Errorf("zcode app-server did not start (no hello); sign in inside ZCode first")
	}
	var hello struct {
		Type string `json:"type"`
	}
	if json.Unmarshal([]byte(strings.TrimSpace(line)), &hello) != nil || hello.Type != "zcode-hello" {
		return fmt.Errorf("unexpected ZCode app-server hello")
	}
	ack, _ := json.Marshal(map[string]any{
		"type": "zcode-hello-ack", "version": "wowrouter",
		"clientId": fmt.Sprintf("wowrouter-%d", os.Getpid()),
	})
	if _, err := c.stdin.Write(append(ack, '\n')); err != nil {
		return err
	}
	deadline := time.Now().Add(envDuration("ZCODE_STARTUP_TIMEOUT_MS", 10*time.Second))
	for time.Now().Before(deadline) {
		header, _, err := c.readFrame()
		if err != nil {
			return fmt.Errorf("zcode app-server handshake failed: %w", err)
		}
		if kind, ok := headerKind(header); ok && kind == 200 {
			return nil
		}
	}
	return fmt.Errorf("zcode app-server handshake timed out")
}

func headerKind(header any) (uint64, bool) {
	list, ok := header.([]any)
	if !ok || len(list) == 0 {
		return 0, false
	}
	switch v := list[0].(type) {
	case uint64:
		return v, true
	case float64:
		return uint64(v), true
	}
	return 0, false
}

func (c *zcodeClient) readFrame() (header, payload any, err error) {
	var head [13]byte
	if _, err := io.ReadFull(c.reader, head[:]); err != nil {
		return nil, nil, err
	}
	length := binary.BigEndian.Uint32(head[9:13])
	if length > 32<<20 {
		return nil, nil, fmt.Errorf("zcode frame exceeds the safety limit")
	}
	body := make([]byte, length)
	if _, err := io.ReadFull(c.reader, body); err != nil {
		return nil, nil, err
	}
	if head[0] != 1 {
		return nil, nil, nil
	}
	header, offset, err := zcodeDecodeValue(body, 0)
	if err != nil {
		return nil, nil, err
	}
	payload, _, err = zcodeDecodeValue(body, offset)
	return header, payload, err
}

// call sends one RPC and waits for its response frame.
func (c *zcodeClient) call(channel, method string, args []any) (any, error) {
	id := c.nextID
	c.nextID++
	frame, err := zcodeEncodeCall(id, channel, method, args)
	if err != nil {
		return nil, err
	}
	if _, err := c.stdin.Write(frame); err != nil {
		return nil, err
	}
	for {
		header, payload, err := c.readFrame()
		if err != nil {
			return nil, fmt.Errorf("zcode RPC %s.%s failed: %w", channel, method, err)
		}
		list, ok := header.([]any)
		if !ok || len(list) < 2 {
			continue
		}
		kind, _ := headerKind(header)
		var responseID uint64
		switch v := list[1].(type) {
		case uint64:
			responseID = v
		case float64:
			responseID = uint64(v)
		}
		if int(responseID) != id {
			continue
		}
		switch kind {
		case 201:
			return payload, nil
		case 202, 203:
			return nil, fmt.Errorf("zcode RPC %s.%s error: %s", channel, method, zcodeErrorText(payload))
		}
	}
}

func zcodeErrorText(payload any) string {
	if record, ok := payload.(map[string]any); ok {
		if message, ok := record["message"].(string); ok && message != "" {
			return message
		}
	}
	if text, ok := payload.(string); ok {
		return text
	}
	raw, _ := json.Marshal(payload)
	return clip(raw)
}

// zcodeSelection finds the enabled Coding Plan entry for a model in the
// model-selection view.
func zcodeSelection(view any, model, providerPin string) (map[string]any, int, error) {
	record, _ := view.(map[string]any)
	providers, _ := record["providers"].([]any)
	allowed := []string{zcodeAccountProvider, zcodeBuiltinProvider}
	if providerPin != "" {
		allowed = []string{providerPin}
	}
	for _, providerID := range allowed {
		for _, rawProvider := range providers {
			provider, _ := rawProvider.(map[string]any)
			if provider["providerId"] != providerID {
				continue
			}
			models, _ := provider["models"].([]any)
			for _, rawModel := range models {
				entry, _ := rawModel.(map[string]any)
				modelID, _ := entry["modelId"].(string)
				if !strings.EqualFold(modelID, model) {
					continue
				}
				config, _ := entry["config"].(map[string]any)
				if enabled, ok := config["enabled"].(bool); ok && !enabled {
					continue
				}
				selection := map[string]any{"providerId": providerID, "modelId": modelID}
				maxTokens := 0
				if specs, ok := config["optionSpecs"].(map[string]any); ok {
					if reasoning, ok := specs["reasoningLevel"].(map[string]any); ok {
						if values, ok := reasoning["values"].([]any); ok && len(values) > 0 {
							level := fmt.Sprint(values[0])
							for _, value := range values {
								if value == "high" {
									level = "high"
								}
							}
							selection["options"] = map[string]any{"reasoningLevel": level}
						}
					}
					if tokens, ok := specs["maxOutputTokens"].(map[string]any); ok {
						if max, ok := tokens["max"].(float64); ok && max >= 1 {
							maxTokens = int(max)
						}
					}
				}
				return selection, maxTokens, nil
			}
		}
	}
	return nil, 0, fmt.Errorf(
		"ZCode Coding Plan model %q is not enabled in the native provider registry; sign in inside ZCode and enable it", model)
}

func resolveZcodeModel(model string) (string, error) {
	requested := strings.TrimSpace(model)
	requested = strings.TrimPrefix(requested, "zcode/")
	if requested == "" {
		return zcodeModels[0], nil
	}
	if strings.HasPrefix(requested, "-") {
		return "", fmt.Errorf("invalid ZCode model %q", requested)
	}
	for _, known := range zcodeModels {
		if known == requested {
			return requested, nil
		}
	}
	return "", fmt.Errorf("unknown ZCode model %q. Supported models: %s",
		requested, strings.Join(zcodeModels, ", "))
}

func zcodeChat(ctx context.Context, model, _ string, body []byte) (int, string, error) {
	safeModel, err := resolveZcodeModel(model)
	if err != nil {
		return http.StatusBadRequest, "", err
	}
	turnTimeout := envDuration("ZCODE_TURN_TIMEOUT_MS", 600*time.Second)
	ctx, cancel := context.WithTimeout(ctx, turnTimeout+30*time.Second)
	defer cancel()
	cwd := os.Getenv("ZCODE_CWD")
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	if abs, err := filepath.Abs(cwd); err == nil {
		cwd = abs
	}
	client, err := startZcode(ctx, cwd)
	if err != nil {
		if strings.Contains(err.Error(), "not found on this machine") {
			return http.StatusServiceUnavailable, "", err
		}
		return http.StatusBadGateway, "", err
	}
	defer client.close()

	workspace := map[string]any{"workspacePath": cwd, "workspaceIdentity": cwd}
	initialized, err := client.call("zcode-agent", "initialize", []any{workspace})
	if err != nil {
		return http.StatusBadGateway, "", err
	}
	if record, ok := initialized.(map[string]any); ok {
		if available, ok := record["available"].(bool); ok && !available {
			return http.StatusBadGateway, "", fmt.Errorf("zcode model runtime is unavailable; sign in inside ZCode")
		}
	}

	// The signed-in account can hydrate after initialize; wait briefly.
	var selection map[string]any
	var maxTokens int
	deadline := time.Now().Add(envDuration("ZCODE_STARTUP_TIMEOUT_MS", 10*time.Second))
	for {
		view, err := client.call("model-selection", "getView", []any{})
		if err != nil {
			return http.StatusBadGateway, "", err
		}
		selection, maxTokens, err = zcodeSelection(view, safeModel, os.Getenv("ZCODE_PROVIDER_ID"))
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			return http.StatusBadGateway, "", err
		}
		select {
		case <-ctx.Done():
			return http.StatusBadGateway, "", ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}

	messages := zcodeMessages(body)
	if len(messages) == 0 {
		return http.StatusBadRequest, "", fmt.Errorf("zcode model request requires messages")
	}
	request := map[string]any{
		"workspacePath": cwd, "workspaceIdentity": cwd,
		"selection": selection, "messages": messages, "tools": []any{},
		"querySource": "wowrouter", "requestTimeoutMs": int(turnTimeout / time.Millisecond),
	}
	if maxTokens > 0 {
		request["maxOutputTokens"] = maxTokens
	}
	result, err := client.call("zcode-agent", "generateWorkspaceText", []any{request})
	if err != nil {
		if strings.Contains(err.Error(), "Weekly/Monthly Limit Exhausted") {
			return http.StatusTooManyRequests, "", err
		}
		return http.StatusBadGateway, "", err
	}
	record, _ := result.(map[string]any)
	text, _ := record["text"].(string)
	if strings.TrimSpace(text) == "" {
		if calls, ok := record["toolCalls"].([]any); ok && len(calls) > 0 {
			raw, _ := json.Marshal(calls)
			text = string(raw)
		}
	}
	if strings.TrimSpace(text) == "" {
		return http.StatusBadGateway, "", fmt.Errorf("zcode returned no model output")
	}
	return http.StatusOK, strings.TrimSpace(text), nil
}

func zcodeMessages(body []byte) []any {
	var doc struct {
		Messages []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	if json.Unmarshal(body, &doc) != nil {
		return nil
	}
	var out []any
	for _, message := range doc.Messages {
		role := message.Role
		if role == "developer" {
			role = "system"
		}
		if role != "system" && role != "user" && role != "assistant" {
			continue
		}
		text := messageText(message.Content)
		if strings.TrimSpace(text) == "" {
			continue
		}
		out = append(out, map[string]any{"role": role, "content": text})
	}
	return out
}
