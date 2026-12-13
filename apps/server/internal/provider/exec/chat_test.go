package exec

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestDeepSeekHashMatchesOmniRouteVector(t *testing.T) {
	got := deepSeekHashV1("s_0_0")
	want := "0f66809382e5ea47a4d50c86d94d70d5e15b0daa29ddb93548425c9b82f6247f"
	if got != want {
		t.Fatal(got)
	}
	answer, err := solveDeepSeekPow("s", 0, want, 1)
	if err != nil || answer != 0 {
		t.Fatalf("answer %d err %v", answer, err)
	}
}

func TestCursorFrameCarriesTheUserText(t *testing.T) {
	frame := cursorRun("gpt-5", "hello cursor")
	if !strings.Contains(string(frame), "hello cursor") || !strings.Contains(string(frame), "gpt-5") {
		t.Fatal("cursor request dropped the prompt or model")
	}
	delta := encodeMessage(1, encodeMessage(1, encodeString(1, "hi")))
	if cursorText(delta) != "hi" {
		t.Fatal(cursorText(delta))
	}
}

func TestKiroEventStreamContent(t *testing.T) {
	payload := []byte(`{"assistantResponseEvent":{"content":"from kiro"}}`)
	frame := eventFrame(payload)
	if kiroText(frame) != "from kiro" {
		t.Fatal(kiroText(frame))
	}
}

func TestExecutorsCallThePrivateEndpoints(t *testing.T) {
	var seen []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.URL.Path)
		body, _ := io.ReadAll(r.Body)
		switch {
		case strings.Contains(r.URL.Path, "AgentService"):
			w.Write(wrapConnect(encodeMessage(1, encodeMessage(1, encodeString(1, "cursor-ok")))))
		case strings.Contains(r.URL.Path, "generateAssistantResponse"):
			w.Write(eventFrame([]byte(`{"assistantResponseEvent":{"content":"kiro-ok"}}`)))
		case strings.Contains(r.URL.Path, "loadCodeAssist"):
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{"clouedProjectId":"proj-1"}`))
		case strings.Contains(r.URL.Path, "streamGenerateContent"):
			if !strings.Contains(string(body), "proj-1") && !strings.Contains(string(body), `"project"`) {
				t.Errorf("envelope %s", body)
			}
			w.Write([]byte("data: {\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"agy-ok\"}]}}]}\n\n"))
		case strings.Contains(r.URL.Path, "conversations/new"):
			if r.Header.Get("Cookie") == "" {
				t.Error("grok missing cookie")
			}
			w.Write([]byte(`{"token":"grok-ok"}`))
		case strings.Contains(r.URL.Path, "chat_session/create"):
			w.Write([]byte(`{"data":{"biz_data":{"chat_session":{"id":"sess"}}}}`))
		case strings.Contains(r.URL.Path, "create_pow_challenge"):
			w.Write([]byte(`{"data":{"biz_data":{"challenge":{"algorithm":"DeepSeekHashV1","challenge":"0f66809382e5ea47a4d50c86d94d70d5e15b0daa29ddb93548425c9b82f6247f","salt":"s","difficulty":1,"expire_at":0,"signature":"sig","target_path":"/api/v0/chat/completion"}}}}`))
		case strings.Contains(r.URL.Path, "chat/completion"):
			if r.Header.Get("X-Ds-Pow-Response") == "" {
				t.Error("missing proof")
			}
			w.Write([]byte(`{"content":"deepseek-ok"}`))
		case strings.Contains(r.URL.Path, "/completion"):
			w.Write([]byte("data: {\"completion\":\"claude-ok\"}\n\n"))
		case strings.Contains(r.URL.Path, "/organizations"):
			w.Write([]byte(`[{"uuid":"org-1"}]`))
		case strings.Contains(r.URL.Path, "/api/chat"):
			w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"t3-ok"}}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	SetRoundTripper(rewriteHost(server.URL))
	defer SetRoundTripper(nil)

	ctx := context.Background()
	body := []byte(`{"messages":[{"role":"user","content":"hi"}]}`)
	checks := []struct {
		slug string
		want string
	}{
		{"cursor", "cursor-ok"},
		{"kiro", "kiro-ok"},
		{"amazon-q", "kiro-ok"},
		{"antigravity", "agy-ok"},
		{"grok-web", "grok-ok"},
		{"deepseek-web", "deepseek-ok"},
		{"claude-web", "claude-ok"},
		{"t3-web", "t3-ok"},
	}
	for _, check := range checks {
		result, err := Chat(ctx, check.slug, "model", "token", body)
		if err != nil || result.Text != check.want {
			t.Fatalf("%s text %q err %v seen %v", check.slug, result.Text, err, seen)
		}
	}
}

func eventFrame(payload []byte) []byte {
	total := 12 + len(payload) + 4
	frame := make([]byte, total)
	put32(frame[0:4], total)
	copy(frame[12:], payload)
	return frame
}

func put32(dst []byte, value int) {
	dst[0] = byte(value >> 24)
	dst[1] = byte(value >> 16)
	dst[2] = byte(value >> 8)
	dst[3] = byte(value)
}

func rewriteHost(base string) http.RoundTripper {
	target, _ := url.Parse(base)
	return roundTripFunc(func(req *http.Request) (*http.Response, error) {
		next := req.Clone(req.Context())
		next.URL.Scheme = target.Scheme
		next.URL.Host = target.Host
		next.Host = target.Host
		return http.DefaultTransport.RoundTrip(next)
	})
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (fn roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return fn(req)
}

func TestChatTextKeepsSystemAndUser(t *testing.T) {
	raw, _ := json.Marshal(map[string]any{
		"messages": []any{
			map[string]string{"role": "system", "content": "be brief"},
			map[string]string{"role": "user", "content": "hello"},
		},
	})
	user, system := chatText(raw)
	if user != "hello" || system != "be brief" {
		t.Fatalf("%q %q", user, system)
	}
}
