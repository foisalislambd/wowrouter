package exec

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type b4RoundTripFunc func(*http.Request) (*http.Response, error)

func (fn b4RoundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return fn(req)
}

func b4Response(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func b4Body(req *http.Request) string {
	raw, _ := io.ReadAll(req.Body)
	return string(raw)
}

func TestB4TencentAIStudioWeb(t *testing.T) {
	var gotPath, gotCookie, gotBody string
	SetRoundTripper(b4RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		gotPath = req.URL.Path
		gotCookie = req.Header.Get("Cookie")
		gotBody = b4Body(req)
		if req.URL.Host != "aistudio.tencent.ai" {
			t.Errorf("host %s", req.URL.Host)
		}
		return b4Response(200, "data: {\"choices\":[{\"delta\":{\"content\":\"hun\"}}]}\n\ndata: {\"choices\":[{\"delta\":{\"content\":\"yuan-ok\"}}]}\n\ndata: [DONE]\n\n"), nil
	}))
	defer SetRoundTripper(nil)

	status, text, err := tencentAIStudioWeb(context.Background(), "hunyuan-3d",
		"Cookie: session=abc; other=def",
		[]byte(`{"model":"hunyuan-3d","messages":[{"role":"user","content":"hi"}]}`))
	if err != nil || status != 200 || text != "hunyuan-ok" {
		t.Fatalf("status %d text %q err %v", status, text, err)
	}
	if gotPath != "/api/chat/Hunyuan3D" {
		t.Fatalf("path %s", gotPath)
	}
	if gotCookie != "session=abc; other=def" {
		t.Fatalf("cookie %q", gotCookie)
	}
	var sent map[string]any
	if json.Unmarshal([]byte(gotBody), &sent) != nil || sent["model"] != "Hunyuan3D" {
		t.Fatalf("body %s", gotBody)
	}

	if status, _, err := tencentAIStudioWeb(context.Background(), "hy3-g", "",
		[]byte(`{"messages":[{"role":"user","content":"hi"}]}`)); status != 401 || err == nil {
		t.Fatalf("missing cookie: status %d err %v", status, err)
	}
}

func TestB4TinyCmsSignerVector(t *testing.T) {
	// Vector produced by the upstream WASM signer for these inputs.
	signed, err := b4TinyCmsSign("Rtest-device", "1700000000000", "nonce-1",
		"test", "127.0.0.1", "fp_error", 0, 2147483647)
	if err != nil {
		t.Fatal(err)
	}
	if signed.difficulty != 3 || signed.powNonce != 9862 ||
		signed.powHash != "000f0a64563f2876dd1f5797d87a291d34d66ae7f4edac87319e65c60ac31e7c" ||
		signed.signature != "c2a634d1957bd4f7b49169c08a9f45ebe06fc0e50da6cdd7406dd4b95b60fecb" {
		t.Fatalf("signed %+v", signed)
	}
}

func TestB4TinyCmsWeb(t *testing.T) {
	var chatHeaders http.Header
	var chatBody string
	SetRoundTripper(b4RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Host {
		case "api64.ipify.org":
			return b4Response(200, `{"ip":"203.0.113.7"}`), nil
		case "gov.freegpt.win":
			if req.URL.Path == "/api/challenge" {
				if req.Header.Get("uuid") != "Rtest-device-uuid-123456" {
					t.Errorf("challenge uuid %q", req.Header.Get("uuid"))
				}
				return b4Response(200, `{"challenge":"chal-1","challengeId":"cid-1","expiresAt":1700000060000,"version":"1","difficulty":3}`), nil
			}
			chatHeaders = req.Header.Clone()
			chatBody = b4Body(req)
			return b4Response(200, `{"choices":[{"message":{"role":"assistant","content":"tinycms-ok"}}]}`), nil
		default:
			return b4Response(404, `{}`), nil
		}
	}))
	defer SetRoundTripper(nil)

	status, text, err := tinycmsWeb(context.Background(), "gpt-5.5", "Rtest-device-uuid-123456",
		[]byte(`{"messages":[{"role":"user","content":"hi"}],"stream":true}`))
	if err != nil || status != 200 || text != "tinycms-ok" {
		t.Fatalf("status %d text %q err %v", status, text, err)
	}
	for _, header := range []string{
		"uuid", "userid", "x-origin", "x-secure-challenge-id",
		"x-secure-challenge-expires-at", "x-secure-challenge-version",
		"x-secure-signature", "x-secure-fingerprint", "x-secure-client-ip",
		"x-secure-pow-seed-nonce", "x-secure-pow-nonce", "x-secure-pow-hash",
		"x-secure-pow-difficulty", "x-secure-timestamp", "x-secure-nonce",
		"x-secure-version", "x-session-id",
	} {
		if chatHeaders.Get(header) == "" {
			t.Errorf("missing header %s", header)
		}
	}
	if chatHeaders.Get("x-secure-challenge-id") != "cid-1" ||
		chatHeaders.Get("x-secure-version") != "3.0" ||
		chatHeaders.Get("x-secure-pow-difficulty") != "3" ||
		!strings.HasPrefix(chatHeaders.Get("x-secure-pow-hash"), "000") ||
		chatHeaders.Get("x-session-id") != chatHeaders.Get("x-secure-nonce") ||
		chatHeaders.Get("userid") != "Rtest-device-uuid-12" {
		t.Fatalf("headers %v", chatHeaders)
	}
	var sent map[string]any
	if json.Unmarshal([]byte(chatBody), &sent) != nil || sent["model"] != "gpt-5.5" || sent["stream"] != false {
		t.Fatalf("body %s", chatBody)
	}

	if status, _, err := tinycmsWeb(context.Background(), "gpt-5.5", "not-a-uuid",
		[]byte(`{"messages":[{"role":"user","content":"hi"}]}`)); status != 401 || err == nil {
		t.Fatalf("bad uuid: status %d err %v", status, err)
	}
}

func b4JWT(exp time.Time) string {
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none"}`))
	payload := base64.RawURLEncoding.EncodeToString(
		[]byte(fmt.Sprintf(`{"exp":%d}`, exp.Unix())))
	return "eyJ" + header[3:] + "." + payload + ".sig"
}

func TestB4TwinmindWeb(t *testing.T) {
	token := b4JWT(time.Now().Add(time.Hour))
	var gotAuth, gotBody string
	SetRoundTripper(b4RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.String() != "https://api2.twinmind.com/api/v3/chat" {
			t.Errorf("url %s", req.URL)
		}
		gotAuth = req.Header.Get("Authorization")
		gotBody = b4Body(req)
		return b4Response(200, "data: {\"type\":\"text_start\",\"content\":\"twin\"}\n\ndata: {\"type\":\"text_delta\",\"content\":\"mind-ok\"}\n\ndata: [DONE]\n\n"), nil
	}))
	defer SetRoundTripper(nil)

	status, text, err := twinmindWeb(context.Background(), "auto", "Bearer "+token,
		[]byte(`{"messages":[{"role":"system","content":"be brief"},{"role":"user","content":"hi"}]}`))
	if err != nil || status != 200 || text != "twinmind-ok" {
		t.Fatalf("status %d text %q err %v", status, text, err)
	}
	if gotAuth != "Bearer "+token {
		t.Fatalf("auth %q", gotAuth)
	}
	var sent map[string]any
	if json.Unmarshal([]byte(gotBody), &sent) != nil {
		t.Fatalf("body %s", gotBody)
	}
	model, _ := sent["model"].(map[string]any)
	if sent["type"] != "app" || sent["mode"] != "private" ||
		sent["query"] != "be brief\n\nhi" || model["model_name"] != "gpt-5.6-sol-thinking" {
		t.Fatalf("body %s", gotBody)
	}

	if status, _, err := twinmindWeb(context.Background(), "auto", "",
		[]byte(`{"messages":[{"role":"user","content":"hi"}]}`)); status != 401 || err == nil {
		t.Fatalf("missing token: status %d err %v", status, err)
	}
}

func TestB4TwinmindRefresh(t *testing.T) {
	expired := b4JWT(time.Now().Add(-time.Hour))
	fresh := b4JWT(time.Now().Add(time.Hour))
	var refreshed, chatAuth string
	SetRoundTripper(b4RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Host {
		case "securetoken.googleapis.com":
			if req.URL.Query().Get("key") != "firebase-key" {
				t.Errorf("key %q", req.URL.Query().Get("key"))
			}
			refreshed = b4Body(req)
			return b4Response(200, `{"id_token":"`+fresh+`","refresh_token":"rotated"}`), nil
		case "api2.twinmind.com":
			chatAuth = req.Header.Get("Authorization")
			return b4Response(200, "data: {\"type\":\"text_delta\",\"content\":\"refreshed-ok\"}\n\n"), nil
		default:
			return b4Response(404, `{}`), nil
		}
	}))
	defer SetRoundTripper(nil)

	secret := `{"stsTokenManager":{"accessToken":"` + expired +
		`","refreshToken":"refresh-1"},"firebaseApiKey":"firebase-key"}`
	status, text, err := twinmindWeb(context.Background(), "tm/claude-sonnet-5", secret,
		[]byte(`{"messages":[{"role":"user","content":"hi"}]}`))
	if err != nil || status != 200 || text != "refreshed-ok" {
		t.Fatalf("status %d text %q err %v", status, text, err)
	}
	if !strings.Contains(refreshed, "grant_type=refresh_token") ||
		!strings.Contains(refreshed, "refresh_token=refresh-1") {
		t.Fatalf("refresh body %s", refreshed)
	}
	if chatAuth != "Bearer "+fresh {
		t.Fatalf("chat auth %q", chatAuth)
	}
}
