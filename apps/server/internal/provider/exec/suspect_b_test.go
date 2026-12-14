package exec

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func suspectBReadBody(t *testing.T, r *http.Request) map[string]any {
	t.Helper()
	data, _ := io.ReadAll(r.Body)
	doc := map[string]any{}
	_ = json.Unmarshal(data, &doc)
	return doc
}

func TestFreebuffSessionRunAndChat(t *testing.T) {
	var paths []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		if r.Header.Get("Authorization") != "Bearer fb-token" {
			t.Errorf("auth = %q", r.Header.Get("Authorization"))
		}
		switch r.URL.Path {
		case "/api/v1/freebuff/session":
			if r.Header.Get("x-freebuff-model") != "deepseek/deepseek-v4-flash" {
				t.Errorf("x-freebuff-model = %q", r.Header.Get("x-freebuff-model"))
			}
			_, _ = w.Write([]byte(`{"instanceId":"inst-1"}`))
		case "/api/v1/agent-runs":
			_, _ = w.Write([]byte(`{"runId":"run-1"}`))
		case "/api/v1/chat/completions":
			if r.Header.Get("x-freebuff-instance-id") != "inst-1" || r.Header.Get("x-codebuff-agent-id") != "base2-free-deepseek-flash" {
				t.Errorf("headers = %v", r.Header)
			}
			doc := suspectBReadBody(t, r)
			meta, _ := doc["codebuff_metadata"].(map[string]any)
			if meta["cost_mode"] != "free" || meta["freebuff_instance_id"] != "inst-1" {
				t.Errorf("metadata = %v", meta)
			}
			messages, _ := doc["messages"].([]any)
			first, _ := messages[0].(map[string]any)
			if first["content"] != "You are Buffy, the strategic coding assistant." {
				t.Errorf("first message = %v", first)
			}
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"hel\"}}]}\n\ndata: {\"choices\":[{\"delta\":{\"content\":\"lo\"}}]}\n\ndata: [DONE]\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	SetRoundTripper(rewriteHost(server.URL))
	defer SetRoundTripper(nil)
	status, text, err := freebuffChat(context.Background(), "deepseek/deepseek-v4-flash", "fb-token", []byte(`{"messages":[{"role":"user","content":"hi"}]}`))
	if err != nil || status != 200 || text != "hello" {
		t.Fatalf("status=%d text=%q err=%v paths=%v", status, text, err, paths)
	}
	if status, _, err := freebuffChat(context.Background(), "", "", []byte(`{}`)); status != 401 || err == nil {
		t.Fatalf("missing token: status=%d err=%v", status, err)
	}
}

func TestKieChat(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer kie-key" {
			t.Errorf("path=%s auth=%q", r.URL.Path, r.Header.Get("Authorization"))
		}
		doc := suspectBReadBody(t, r)
		if doc["model"] != "claude-sonnet-5" {
			t.Errorf("model = %v", doc["model"])
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"kie ok"}}]}`))
	}))
	defer server.Close()
	SetRoundTripper(rewriteHost(server.URL))
	defer SetRoundTripper(nil)
	status, text, err := kieChat(context.Background(), "claude-sonnet-5", "kie-key", []byte(`{"messages":[{"role":"user","content":"hi"}]}`))
	if err != nil || status != 200 || text != "kie ok" {
		t.Fatalf("status=%d text=%q err=%v", status, text, err)
	}
	if status, _, _ := kieChat(context.Background(), "", "", []byte(`{}`)); status != 401 {
		t.Fatalf("missing key status=%d", status)
	}
}

func TestQoderDashScopeAndEnvelope(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/compatible-mode/v1/chat/completions") {
			t.Errorf("path = %s", r.URL.Path)
		}
		doc := suspectBReadBody(t, r)
		if doc["model"] != "coder-model" {
			t.Errorf("mapped model = %v", doc["model"])
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"qoder ok\"}}]}\n\ndata: [DONE]\n"))
	}))
	defer server.Close()
	SetRoundTripper(rewriteHost(server.URL))
	defer SetRoundTripper(nil)
	status, text, err := qoderChat(context.Background(), "qwen3.6-plus", "sk-dashscope", []byte(`{"messages":[{"role":"user","content":"hi"}]}`))
	if err != nil || status != 200 || text != "qoder ok" {
		t.Fatalf("status=%d text=%q err=%v", status, text, err)
	}

	envelope := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"statusCodeValue\":403,\"body\":\"{\\\"code\\\":110,\\\"msg\\\":\\\"credits spent\\\"}\"}\n"))
	}))
	defer envelope.Close()
	SetRoundTripper(rewriteHost(envelope.URL))
	status, _, err = qoderChat(context.Background(), "glm-5.2", "sk-dashscope", []byte(`{"messages":[{"role":"user","content":"hi"}]}`))
	if status != 429 || err == nil {
		t.Fatalf("envelope billing: status=%d err=%v", status, err)
	}
}

func TestQoderPATUsesCLI(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "qodercli")
	script := "#!/bin/sh\n" +
		"echo \"args:$@\" >> " + filepath.Join(dir, "log") + "\n" +
		"echo \"token:$QODER_PERSONAL_ACCESS_TOKEN\" >> " + filepath.Join(dir, "log") + "\n" +
		"cat >> " + filepath.Join(dir, "log") + "\n" +
		"echo '{\"result\":\"cli ok\"}'\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLI_QODER_BIN", bin)
	t.Setenv("QODER_CLI_CONFIG_DIR", filepath.Join(dir, "config"))
	// Local CLI executors require the owner's opt-in + allow-list.
	ctx := WithLocalCLI(context.Background(), LocalCLIPolicy{Enabled: true, Allow: []string{bin}})
	status, text, err := qoderChat(ctx, "glm-5.2", "pt-secret", []byte(`{"messages":[{"role":"user","content":"hi qoder"}]}`))
	if err != nil || status != 200 || text != "cli ok" {
		t.Fatalf("status=%d text=%q err=%v", status, text, err)
	}
	log, _ := os.ReadFile(filepath.Join(dir, "log"))
	for _, want := range []string{"--print", "--model gm51model", "token:pt-secret", "hi qoder"} {
		if !strings.Contains(string(log), want) {
			t.Errorf("cli log missing %q:\n%s", want, log)
		}
	}
	t.Setenv("CLI_QODER_BIN", filepath.Join(dir, "missing"))
	if status, _, err := qoderChat(ctx, "glm-5.2", "pt-secret", []byte(`{"messages":[{"role":"user","content":"hi"}]}`)); status != 502 || err == nil {
		t.Fatalf("missing cli: status=%d err=%v", status, err)
	}
}

func TestDarioLocalProxy(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			t.Errorf("path = %s", r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"dario ok"}}]}`))
	}))
	defer server.Close()
	status, text, err := darioChat(context.Background(), "claude-sonnet-5", server.URL, []byte(`{"messages":[{"role":"user","content":"hi"}]}`))
	if err != nil || status != 200 || text != "dario ok" {
		t.Fatalf("status=%d text=%q err=%v", status, text, err)
	}
	t.Setenv("DARIO_HOST", "127.0.0.1")
	t.Setenv("DARIO_PORT", "1")
	if status, _, err := darioChat(context.Background(), "", "", []byte(`{"messages":[]}`)); status != 502 || err == nil || !strings.Contains(err.Error(), "not reachable") {
		t.Fatalf("unreachable: status=%d err=%v", status, err)
	}
}
