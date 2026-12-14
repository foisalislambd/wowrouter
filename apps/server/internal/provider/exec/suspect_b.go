package exec

// Bespoke executors for freebuff, kie, qoder and dario. Request shapes,
// endpoints and headers follow OmniRoute (MIT); see THIRD_PARTY_NOTICES.md.

import (
	"bytes"
	"context"
	"crypto/rand"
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

func suspectBDo(ctx context.Context, method, target string, headers map[string]string, payload any) (int, []byte, error) {
	var reader io.Reader
	if payload != nil {
		data, err := json.Marshal(payload)
		if err != nil {
			return 0, nil, err
		}
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, target, reader)
	if err != nil {
		return 0, nil, err
	}
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	resp, err := httpClient().Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	return resp.StatusCode, data, err
}

func suspectBBodyMap(body []byte) map[string]any {
	doc := map[string]any{}
	_ = json.Unmarshal(body, &doc)
	return doc
}

// suspectBOpenAIText extracts assistant text from an OpenAI chat response,
// JSON or SSE. Tool calls surface as <tool>{...}</tool> text.
func suspectBOpenAIText(data []byte) string {
	var doc struct {
		Choices []struct {
			Message struct {
				Content   json.RawMessage `json:"content"`
				ToolCalls []struct {
					Function struct {
						Name      string `json:"name"`
						Arguments string `json:"arguments"`
					} `json:"function"`
				} `json:"tool_calls"`
			} `json:"message"`
			Text string `json:"text"`
		} `json:"choices"`
	}
	if json.Unmarshal(data, &doc) == nil && len(doc.Choices) > 0 {
		choice := doc.Choices[0]
		text := messageText(choice.Message.Content)
		if text == "" {
			text = choice.Text
		}
		for _, call := range choice.Message.ToolCalls {
			text += fmt.Sprintf("<tool>{\"name\":%q,\"arguments\":%s}</tool>", call.Function.Name, suspectBJSONString(call.Function.Arguments))
		}
		if text != "" {
			return text
		}
	}
	var out strings.Builder
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "data:"))
		if line == "" || line == "[DONE]" {
			continue
		}
		var chunk struct {
			Choices []struct {
				Delta struct {
					Content json.RawMessage `json:"content"`
				} `json:"delta"`
			} `json:"choices"`
		}
		if json.Unmarshal([]byte(line), &chunk) == nil && len(chunk.Choices) > 0 {
			out.WriteString(messageText(chunk.Choices[0].Delta.Content))
		}
	}
	return out.String()
}

func suspectBJSONString(value string) string {
	if json.Valid([]byte(value)) && value != "" {
		return value
	}
	data, _ := json.Marshal(value)
	return string(data)
}

func suspectBError(provider string, status int, data []byte) (int, string, error) {
	detail := clip(data)
	var doc struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
		Message string `json:"message"`
	}
	if json.Unmarshal(data, &doc) == nil {
		if doc.Error.Message != "" {
			detail = doc.Error.Message
		} else if doc.Message != "" {
			detail = doc.Message
		}
	}
	if status < 400 {
		status = http.StatusBadGateway
	}
	return status, "", fmt.Errorf("%s upstream error (%d): %s", provider, status, detail)
}

// --- freebuff (Codebuff free tier) ---

var suspectBFreebuffAgents = map[string]string{
	"deepseek/deepseek-v4-flash":      "base2-free-deepseek-flash",
	"deepseek/deepseek-v4-pro":        "base2-free-deepseek",
	"openai/gpt-5.6-luna":             "base2-free-luna",
	"minimax/minimax-m3":              "base2-free-minimax-m3",
	"mimo/mimo-v2.5":                  "base2-free-mimo",
	"z-ai/glm-5.2":                    "base2-free-glm",
	"crof/kimi-k3-eco":                "base2-free-kimi-k3-eco",
	"anthropic/claude-fable-5":        "base2-free-fable",
	"meta/muse-spark-1.2-contributor": "base2-free-muse-spark",
}

func suspectBClientSessionID() string {
	const alphabet = "0123456789abcdefghijklmnopqrstuvwxyz"
	buf := make([]byte, 13)
	if _, err := rand.Read(buf); err != nil {
		return "wowroutersess"
	}
	for i, b := range buf {
		buf[i] = alphabet[int(b)%len(alphabet)]
	}
	return string(buf)
}

func freebuffChat(ctx context.Context, model, secret string, body []byte) (int, string, error) {
	token := accessToken(secret)
	if token == "" {
		return http.StatusUnauthorized, "", fmt.Errorf("freebuff auth token required: sign in at codebuff.com and paste your Freebuff/Codebuff token")
	}
	requested := strings.TrimPrefix(strings.TrimSpace(model), "freebuff/")
	if requested == "" {
		requested = "deepseek/deepseek-v4-flash"
	}
	agentID := suspectBFreebuffAgents[requested]
	if agentID == "" {
		agentID = "base2-free"
	}
	auth := map[string]string{
		"Authorization": "Bearer " + token,
		"Content-Type":  "application/json",
		"User-Agent":    "codebuff/0.1.0 (darwin-arm64)",
	}
	sessionHeaders := map[string]string{"x-freebuff-model": requested}
	for k, v := range auth {
		sessionHeaders[k] = v
	}
	status, data, err := suspectBDo(ctx, http.MethodPost, "https://www.codebuff.com/api/v1/freebuff/session", sessionHeaders, map[string]any{})
	if err != nil {
		return http.StatusBadGateway, "", fmt.Errorf("freebuff session network error: %w", err)
	}
	if status < 200 || status >= 300 {
		return suspectBError("freebuff session", status, data)
	}
	var session struct {
		InstanceID string `json:"instanceId"`
	}
	_ = json.Unmarshal(data, &session)

	runID := ""
	if status, data, err := suspectBDo(ctx, http.MethodPost, "https://www.codebuff.com/api/v1/agent-runs", auth, map[string]any{"action": "START", "agentId": agentID}); err == nil && status >= 200 && status < 300 {
		var run struct {
			RunID string `json:"runId"`
		}
		_ = json.Unmarshal(data, &run)
		runID = run.RunID
	}

	payload := suspectBBodyMap(body)
	messages, _ := payload["messages"].([]any)
	hasBuffy := false
	if len(messages) > 0 {
		if first, ok := messages[0].(map[string]any); ok {
			if first["role"] == "system" {
				if content, ok := first["content"].(string); ok && strings.HasPrefix(strings.TrimSpace(content), "You are Buffy") {
					hasBuffy = true
				}
			}
		}
	}
	if !hasBuffy {
		messages = append([]any{map[string]any{"role": "system", "content": "You are Buffy, the strategic coding assistant."}}, messages...)
	}
	metadata := map[string]any{
		"run_id":               runID,
		"cost_mode":            "free",
		"client_id":            suspectBClientSessionID(),
		"freebuff_instance_id": session.InstanceID,
	}
	if existing, ok := payload["codebuff_metadata"].(map[string]any); ok {
		for k, v := range existing {
			metadata[k] = v
		}
	}
	payload["model"] = requested
	payload["messages"] = messages
	payload["stream"] = true
	payload["codebuff_metadata"] = metadata

	headers := map[string]string{
		"Authorization":          "Bearer " + token,
		"Content-Type":           "application/json",
		"User-Agent":             "ai-sdk/openai-compatible/1.0.25/codebuff",
		"Accept":                 "application/json, text/event-stream",
		"x-freebuff-instance-id": session.InstanceID,
		"x-codebuff-agent-id":    agentID,
	}
	if runID != "" {
		headers["x-codebuff-run-id"] = runID
	}
	status, data, err = suspectBDo(ctx, http.MethodPost, "https://www.codebuff.com/api/v1/chat/completions", headers, payload)
	if runID != "" {
		finishCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		go func() {
			defer cancel()
			_, _, _ = suspectBDo(finishCtx, http.MethodPost, "https://www.codebuff.com/api/v1/agent-runs", auth, map[string]any{
				"action": "FINISH", "runId": runID, "status": "completed", "totalSteps": 1, "directCredits": 0, "totalCredits": 0,
			})
		}()
	}
	if err != nil {
		return http.StatusBadGateway, "", fmt.Errorf("freebuff chat network error: %w", err)
	}
	if status < 200 || status >= 300 {
		return suspectBError("freebuff", status, data)
	}
	text := suspectBOpenAIText(data)
	if text == "" {
		return http.StatusBadGateway, "", fmt.Errorf("freebuff returned an empty response: %s", clip(data))
	}
	return http.StatusOK, text, nil
}

// --- kie (KIE.AI) ---
// OmniRoute routes kie chat through its default OpenAI executor against
// https://api.kie.ai/v1/chat/completions; kie.ts itself is the async jobs
// (media) helper. This executor pins that chat endpoint and auth.

func kieChat(ctx context.Context, model, secret string, body []byte) (int, string, error) {
	token := accessToken(secret)
	if token == "" {
		return http.StatusUnauthorized, "", fmt.Errorf("kie API key required: create one at kie.ai and paste it")
	}
	payload := suspectBBodyMap(body)
	if strings.TrimSpace(model) != "" {
		payload["model"] = model
	}
	if _, ok := payload["stream"]; !ok {
		payload["stream"] = false
	}
	status, data, err := suspectBDo(ctx, http.MethodPost, "https://api.kie.ai/v1/chat/completions", map[string]string{
		"Authorization": "Bearer " + token,
		"Content-Type":  "application/json",
	}, payload)
	if err != nil {
		return http.StatusBadGateway, "", fmt.Errorf("kie network error: %w", err)
	}
	if status < 200 || status >= 300 {
		return suspectBError("kie", status, data)
	}
	text := suspectBOpenAIText(data)
	if text == "" {
		return http.StatusBadGateway, "", fmt.Errorf("kie returned an empty response: %s", clip(data))
	}
	return http.StatusOK, text, nil
}

// --- qoder ---
// PATs (pt-*) only work through the local qodercli binary, which performs
// Qoder's WASM-signed Cosy auth. Non-PAT tokens go to the DashScope
// OpenAI-compatible endpoint, unwrapping Qoder's {statusCodeValue, body}
// error envelope inside HTTP 200 SSE.

var suspectBQoderLevels = map[string]string{
	"qwen3.8-max-preview": "qmodel_preview",
	"qwen3.7-max":         "qmodel_latest",
	"qwen3.7-plus":        "qmodel",
	"kimi-k3":             "kmodel_latest",
	"kimi-k2.7-code":      "kmodel",
	"glm-5.2":             "gm51model",
	"deepseek-v4-pro":     "dmodel",
	"deepseek-v4-flash":   "dfmodel",
	"minimax-m3":          "mmodel",
}

func suspectBQoderPrompt(body []byte) string {
	user, system := chatText(body)
	if system != "" && user != "" {
		return system + "\n\n" + user
	}
	return user + system
}

func suspectBQoderCLI(ctx context.Context, model, token string, body []byte) (int, string, error) {
	payload := suspectBBodyMap(body)
	if tools, ok := payload["tools"].([]any); ok && len(tools) > 0 {
		return http.StatusBadRequest, "", fmt.Errorf("qoder PAT/CLI connections do not support caller tool calling; use a DashScope API key or another provider")
	}
	bin := os.Getenv("CLI_QODER_BIN")
	if bin == "" {
		bin = "qodercli"
	}
	path, err := exec.LookPath(bin)
	if err != nil {
		return http.StatusBadGateway, "", fmt.Errorf("qoder CLI (qodercli) was not found on this host: install it from https://qoder.com or set CLI_QODER_BIN to its path")
	}
	// Same opt-in + allow-list gate as every other local CLI executor:
	// an ordinary chat request must not spawn a local binary by default.
	if err := PermitLocalCLI(ctx, path); err != nil {
		return http.StatusBadRequest, "", err
	}
	level := suspectBQoderLevels[model]
	if level == "" {
		level = "auto"
	}
	configDir := os.Getenv("QODER_CLI_CONFIG_DIR")
	if configDir == "" {
		home, _ := os.UserHomeDir()
		configDir = filepath.Join(home, ".omniroute", "qoder-cli")
	}
	_ = os.MkdirAll(configDir, 0o700)
	workspace := os.Getenv("QODER_CLI_WORKSPACE")
	if workspace == "" {
		workspace = configDir
	}
	runCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(runCtx, path, "--print", "--output-format", "json", "--model", level, "--tools", "", "--config-dir", configDir)
	cmd.Dir = workspace
	cmd.Stdin = strings.NewReader(suspectBQoderPrompt(body))
	cmd.Env = append(os.Environ(), "QODER_PERSONAL_ACCESS_TOKEN="+token)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		detail := strings.TrimSpace(stderr.String())
		if detail == "" {
			detail = err.Error()
		}
		return http.StatusBadGateway, "", fmt.Errorf("qodercli failed: %s", clip([]byte(detail)))
	}
	text := suspectBQoderResultText(stdout.Bytes())
	if text == "" {
		return http.StatusBadGateway, "", fmt.Errorf("qodercli returned an empty result: %s", clip(stdout.Bytes()))
	}
	return http.StatusOK, text, nil
}

func suspectBQoderResultText(data []byte) string {
	var doc map[string]any
	if json.Unmarshal(data, &doc) == nil {
		for _, key := range []string{"result", "text", "content", "output"} {
			if value, ok := doc[key].(string); ok && strings.TrimSpace(value) != "" {
				return value
			}
		}
	}
	// JSON-lines output: last result-bearing line wins.
	text := ""
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var doc map[string]any
		if json.Unmarshal([]byte(line), &doc) == nil {
			for _, key := range []string{"result", "text", "content"} {
				if value, ok := doc[key].(string); ok && strings.TrimSpace(value) != "" {
					text = value
				}
			}
		}
	}
	return text
}

func qoderChat(ctx context.Context, model, secret string, body []byte) (int, string, error) {
	token := accessToken(secret)
	if token == "" {
		return http.StatusUnauthorized, "", fmt.Errorf("qoder access token or API key is required: sign in or set a PAT (pt-...) / DashScope API key")
	}
	resolved := strings.TrimSpace(model)
	if resolved == "" {
		resolved = "qwen3.8-max-preview"
	}
	if strings.HasPrefix(token, "pt-") {
		return suspectBQoderCLI(ctx, resolved, token, body)
	}
	mapped := resolved
	switch resolved {
	case "qwen3.5-plus", "qwen3.6-plus":
		mapped = "coder-model"
	case "vision-model":
		mapped = "qwen3-vl-plus"
	}
	endpoint := "https://dashscope.aliyuncs.com/compatible-mode/v1/chat/completions"
	if base := suspectBSecretField(secret, "customApiBase", "resourceUrl"); base != "" {
		if !strings.HasPrefix(base, "http") {
			base = "https://" + base
		}
		base = strings.TrimSuffix(base, "/")
		if !strings.HasSuffix(base, "/v1") {
			base += "/v1"
		}
		endpoint = base + "/chat/completions"
	}
	payload := suspectBBodyMap(body)
	payload["model"] = mapped
	status, data, err := suspectBDo(ctx, http.MethodPost, endpoint, map[string]string{
		"Authorization": "Bearer " + token,
		"Content-Type":  "application/json",
		"User-Agent":    "Qoder-Cli",
	}, payload)
	if err != nil {
		return http.StatusBadGateway, "", fmt.Errorf("qoder network error: %w", err)
	}
	if status < 200 || status >= 300 {
		return suspectBError("qoder", status, data)
	}
	if code, detail, bad := suspectBQoderEnvelopeError(data); bad {
		return code, "", fmt.Errorf("qoder error %d: %s", code, clip([]byte(detail)))
	}
	text := suspectBOpenAIText(data)
	if text == "" {
		return http.StatusBadGateway, "", fmt.Errorf("qoder returned an empty response: %s", clip(data))
	}
	return http.StatusOK, text, nil
}

func suspectBSecretField(secret string, keys ...string) string {
	var doc map[string]any
	if json.Unmarshal([]byte(strings.TrimSpace(secret)), &doc) != nil {
		return ""
	}
	for _, key := range keys {
		if value, ok := doc[key].(string); ok && strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

// suspectBQoderEnvelopeError detects {statusCodeValue, body} errors wrapped
// in an HTTP 200 SSE stream. Billing blocks map to 429, queue throttles to
// 503, mirroring OmniRoute so healthy accounts are not parked.
func suspectBQoderEnvelopeError(data []byte) (int, string, bool) {
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		raw := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if raw == "[DONE]" {
			return 0, "", false
		}
		var envelope struct {
			StatusCodeValue *int            `json:"statusCodeValue"`
			Body            json.RawMessage `json:"body"`
		}
		if json.Unmarshal([]byte(raw), &envelope) != nil || envelope.StatusCodeValue == nil {
			return 0, "", false
		}
		code := *envelope.StatusCodeValue
		if code == 200 {
			return 0, "", false
		}
		detail := ""
		_ = json.Unmarshal(envelope.Body, &detail)
		if detail == "" {
			detail = string(envelope.Body)
		}
		if strings.Contains(detail, "\"code\":110") || strings.Contains(detail, "\"code\":112") || strings.Contains(detail, "credits") {
			return http.StatusTooManyRequests, detail, true
		}
		if strings.Contains(detail, "10605") || strings.Contains(detail, "isQueued") {
			return http.StatusServiceUnavailable, detail, true
		}
		if code < 400 {
			code = http.StatusBadGateway
		}
		return code, detail, true
	}
	return 0, "", false
}

// --- dario ---
// Local @askalf/dario proxy (Claude Pro/Max via Claude Code OAuth), default
// http://127.0.0.1:3456, env DARIO_HOST/DARIO_PORT, or a base URL pasted as
// the secret. Minimal OpenAI-shape passthrough, like OmniRoute.

func suspectBDarioBase(secret string) string {
	if value := strings.TrimSpace(secret); strings.HasPrefix(value, "http://") || strings.HasPrefix(value, "https://") {
		return strings.TrimSuffix(value, "/")
	}
	if url := suspectBSecretField(secret, "dario_url", "baseUrl", "base_url"); url != "" {
		return strings.TrimSuffix(url, "/")
	}
	host := os.Getenv("DARIO_HOST")
	if host == "" {
		host = "127.0.0.1"
	}
	port := os.Getenv("DARIO_PORT")
	if port == "" {
		port = "3456"
	}
	return "http://" + host + ":" + port
}

func darioChat(ctx context.Context, model, secret string, body []byte) (int, string, error) {
	base := suspectBDarioBase(secret)
	payload := suspectBBodyMap(body)
	if strings.TrimSpace(model) != "" {
		payload["model"] = model
	}
	headers := map[string]string{"Content-Type": "application/json"}
	if token := accessToken(secret); token != "" && !strings.HasPrefix(token, "http") {
		headers["Authorization"] = "Bearer " + token
	}
	status, data, err := suspectBDo(ctx, http.MethodPost, base+"/v1/chat/completions", headers, payload)
	if err != nil {
		return http.StatusBadGateway, "", fmt.Errorf("dario is not reachable at %s: install and start @askalf/dario locally (default port 3456) or set DARIO_HOST/DARIO_PORT: %w", base, err)
	}
	if status < 200 || status >= 300 {
		return suspectBError("dario", status, data)
	}
	text := suspectBOpenAIText(data)
	if text == "" {
		return http.StatusBadGateway, "", fmt.Errorf("dario returned an empty response: %s", clip(data))
	}
	return http.StatusOK, text, nil
}
