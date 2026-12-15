package exec

// agy / antigravity executor tests. The happy-path shape was not
// covered before: project discovery via loadCodeAssist, the
// streamGenerateContent envelope, SSE text assembly, and the
// expired-token error path.

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAgyFixtureChatAndProjectDiscovery(t *testing.T) {
	var streamCalls int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if r.Header.Get("Authorization") != "Bearer agy-token" {
			t.Errorf("agy auth %q", r.Header.Get("Authorization"))
		}
		switch {
		case strings.Contains(r.URL.Path, "loadCodeAssist"):
			var doc map[string]any
			if json.Unmarshal(body, &doc) != nil || doc["metadata"] == nil {
				t.Errorf("loadCodeAssist body %s", body)
			}
			w.Write([]byte(`{"clouedProjectId":"proj-discovered"}`))
		case strings.Contains(r.URL.Path, "streamGenerateContent"):
			streamCalls++
			if r.URL.Query().Get("alt") != "sse" {
				t.Errorf("stream query %q", r.URL.RawQuery)
			}
			var envelope struct {
				Project     string `json:"project"`
				RequestID   string `json:"requestId"`
				Model       string `json:"model"`
				UserAgent   string `json:"userAgent"`
				RequestType string `json:"requestType"`
				Request     struct {
					Contents []struct {
						Role  string `json:"role"`
						Parts []struct {
							Text string `json:"text"`
						} `json:"parts"`
					} `json:"contents"`
					SystemInstruction struct {
						Parts []struct {
							Text string `json:"text"`
						} `json:"parts"`
					} `json:"systemInstruction"`
				} `json:"request"`
			}
			if err := json.Unmarshal(body, &envelope); err != nil {
				t.Errorf("envelope: %v", err)
			}
			if envelope.Project != "proj-discovered" || envelope.Model != "gemini-2.5-pro" ||
				envelope.UserAgent != "antigravity" || envelope.RequestType != "agent" ||
				envelope.RequestID == "" {
				t.Errorf("envelope %+v", envelope)
			}
			if len(envelope.Request.Contents) != 1 ||
				envelope.Request.Contents[0].Parts[0].Text != "hi agy" {
				t.Errorf("contents %+v", envelope.Request.Contents)
			}
			if len(envelope.Request.SystemInstruction.Parts) != 1 ||
				envelope.Request.SystemInstruction.Parts[0].Text != "be brief" {
				t.Errorf("systemInstruction %+v", envelope.Request.SystemInstruction)
			}
			w.Header().Set("Content-Type", "text/event-stream")
			w.Write([]byte("data: {\"response\":{\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"agy-\"}]}}]}}\n\n" +
				"data: {\"response\":{\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"ok\"}]}}]}}\n\n"))
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	SetRoundTripper(rewriteHost(server.URL))
	defer SetRoundTripper(nil)

	// Bare token, no project id: discovery runs, model defaults.
	result, err := Chat(context.Background(), "agy", "", "agy-token",
		[]byte(`{"messages":[{"role":"system","content":"be brief"},{"role":"user","content":"hi agy"}]}`))
	if err != nil || result.Text != "agy-ok" || result.Status != http.StatusOK {
		t.Fatalf("agy text %q status %d err %v", result.Text, result.Status, err)
	}
	if streamCalls != 1 {
		t.Fatalf("stream calls %d", streamCalls)
	}
}

func TestAgyProjectFromSecretJSON(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if strings.Contains(r.URL.Path, "loadCodeAssist") {
			t.Error("loadCodeAssist must not run when the secret carries a project id")
		}
		if r.Header.Get("Authorization") != "Bearer json-token" {
			t.Errorf("agy auth %q", r.Header.Get("Authorization"))
		}
		if !strings.Contains(string(body), `"project":"proj-9"`) ||
			!strings.Contains(string(body), `"model":"claude-sonnet-4-5"`) {
			t.Errorf("envelope %s", body)
		}
		// Non-SSE JSON reply shape.
		w.Write([]byte(`{"response":{"candidates":[{"content":{"parts":[{"text":"json-ok"}]}}]}}`))
	}))
	defer server.Close()
	SetRoundTripper(rewriteHost(server.URL))
	defer SetRoundTripper(nil)

	secret := `{"access_token":"json-token","project_id":"proj-9"}`
	for _, slug := range []string{"agy", "antigravity"} {
		result, err := Chat(context.Background(), slug, "claude-sonnet-4-5", secret,
			[]byte(`{"messages":[{"role":"user","content":"hi"}]}`))
		if err != nil || result.Text != "json-ok" {
			t.Fatalf("%s text %q err %v", slug, result.Text, err)
		}
	}
}

func TestAgyExpiredTokenError(t *testing.T) {
	var streamCalls int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		streamCalls++
		w.WriteHeader(http.StatusUnauthorized)
		w.Write([]byte(`{"error":{"message":"token expired"}}`))
	}))
	defer server.Close()
	SetRoundTripper(rewriteHost(server.URL))
	defer SetRoundTripper(nil)

	result, err := Chat(context.Background(), "agy", "gemini-2.5-pro",
		`{"access_token":"stale","project_id":"proj-9"}`,
		[]byte(`{"messages":[{"role":"user","content":"hi"}]}`))
	if err == nil || !strings.Contains(err.Error(), "HTTP 401") ||
		!strings.Contains(err.Error(), "token expired") {
		t.Fatalf("agy expired err %v", err)
	}
	if result.Status != http.StatusUnauthorized {
		t.Fatalf("agy expired status %d", result.Status)
	}
	// 401 is terminal: the fallback host must not be retried.
	if streamCalls != 1 {
		t.Fatalf("stream calls %d, want 1", streamCalls)
	}
}

func TestAgyMissingTokenUserMessageAndProject(t *testing.T) {
	body := []byte(`{"messages":[{"role":"user","content":"hi"}]}`)
	if result, err := Chat(context.Background(), "agy", "", "", body); err == nil ||
		result.Status != http.StatusUnauthorized || !strings.Contains(err.Error(), "access token") {
		t.Fatalf("agy no token: status %d err %v", result.Status, err)
	}
	if result, err := Chat(context.Background(), "agy", "", "tok",
		[]byte(`{"messages":[{"role":"system","content":"only system"}]}`)); err == nil ||
		result.Status != http.StatusBadRequest || !strings.Contains(err.Error(), "user message") {
		t.Fatalf("agy no user message: status %d err %v", result.Status, err)
	}

	// Discovery fails on both hosts: a clear 422, not a fake success.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		w.Write([]byte(`{"error":{"message":"no project"}}`))
	}))
	defer server.Close()
	SetRoundTripper(rewriteHost(server.URL))
	defer SetRoundTripper(nil)
	result, err := Chat(context.Background(), "agy", "", "tok", body)
	if err == nil || result.Status != http.StatusUnprocessableEntity ||
		!strings.Contains(err.Error(), "project id") {
		t.Fatalf("agy no project: status %d err %v", result.Status, err)
	}
}
