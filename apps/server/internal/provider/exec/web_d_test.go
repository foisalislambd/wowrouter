package exec

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWebCHuggingChatFlow(t *testing.T) {
	var createBody, sendData map[string]any
	var createCookie, lookupCookie, sendCookie string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/chat/conversation":
			createCookie = r.Header.Get("Cookie")
			_ = json.Unmarshal(body, &createBody)
			w.Header().Set("Set-Cookie", "hf-chat=rotated-value; Path=/; HttpOnly")
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{"conversationId":"conv-1"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/chat/api/v2/conversations/conv-1":
			lookupCookie = r.Header.Get("Cookie")
			w.Write([]byte(`{"json":{"rootMessageId":"root-1","messages":[{"id":"root-1"}]}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/chat/conversation/conv-1":
			sendCookie = r.Header.Get("Cookie")
			mediaType, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
			if err != nil || !strings.HasPrefix(mediaType, "multipart/form-data") {
				t.Errorf("content type %q err %v", r.Header.Get("Content-Type"), err)
			}
			reader := multipart.NewReader(strings.NewReader(string(body)), params["boundary"])
			part, err := reader.NextPart()
			if err != nil {
				t.Errorf("multipart part: %v", err)
				return
			}
			data, _ := io.ReadAll(part)
			if part.FormName() != "data" {
				t.Errorf("form field %q", part.FormName())
			}
			_ = json.Unmarshal(data, &sendData)
			w.Write([]byte("{\"type\":\"status\",\"status\":\"started\"}\n" +
				"{\"type\":\"reasoning\",\"subtype\":\"stream\",\"token\":\"thinking\"}\n" +
				"{\"type\":\"stream\",\"token\":\"hello \\u0000\\u0000\"}\n" +
				"{\"type\":\"stream\",\"token\":\"hugging\"}\n" +
				"{\"type\":\"finalAnswer\",\"text\":\"hello hugging\"}\n"))
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	SetRoundTripper(rewriteHost(server.URL))
	defer SetRoundTripper(nil)

	body := []byte(`{"messages":[{"role":"system","content":"be brief"},{"role":"user","content":"hi there"}]}`)
	status, text, err := huggingchatWeb(context.Background(), "Qwen/Qwen3.6-27B", "bare-cookie-value", body)
	if err != nil || status != http.StatusOK || text != "hello hugging" {
		t.Fatalf("status %d text %q err %v", status, text, err)
	}
	if createCookie != "hf-chat=bare-cookie-value" {
		t.Errorf("create cookie %q", createCookie)
	}
	if createBody["model"] != "Qwen/Qwen3.6-27B" || createBody["preprompt"] != "be brief" {
		t.Errorf("create body %v", createBody)
	}
	if lookupCookie != "hf-chat=rotated-value" || sendCookie != "hf-chat=rotated-value" {
		t.Errorf("merged cookie lookup %q send %q", lookupCookie, sendCookie)
	}
	if sendData["inputs"] != "hi there" || sendData["id"] != "root-1" || sendData["is_retry"] != false {
		t.Errorf("send data %v", sendData)
	}
}

func TestWebCHuggingChatExpiredCookie(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		w.Write([]byte(`{"message":"not logged in"}`))
	}))
	defer server.Close()
	SetRoundTripper(rewriteHost(server.URL))
	defer SetRoundTripper(nil)

	status, _, err := huggingchatWeb(context.Background(), "", "hf-chat=stale; other=1", []byte(`{"messages":[{"role":"user","content":"hi"}]}`))
	if status != http.StatusUnauthorized || err == nil || !strings.Contains(err.Error(), "re-paste") {
		t.Fatalf("status %d err %v", status, err)
	}
	if status, _, err := huggingchatWeb(context.Background(), "", "", []byte(`{"messages":[{"role":"user","content":"hi"}]}`)); status != http.StatusUnauthorized || err == nil {
		t.Fatalf("missing secret status %d err %v", status, err)
	}
}

func TestWebCHyperAgentFlow(t *testing.T) {
	var patchBody, chatBody map[string]any
	var chatCookie, patchCookie string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/threads":
			if string(body) != "{}" {
				t.Errorf("create body %s", body)
			}
			w.Write([]byte(`{"id":"cm1234567890abcdefghijkl"}`))
		case r.Method == http.MethodPatch && r.URL.Path == "/api/threads/cm1234567890abcdefghijkl":
			patchCookie = r.Header.Get("Cookie")
			_ = json.Unmarshal(body, &patchBody)
			w.Write([]byte(`{"ok":true}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/threads/cm1234567890abcdefghijkl/chat":
			chatCookie = r.Header.Get("Cookie")
			_ = json.Unmarshal(body, &chatBody)
			w.Header().Set("Content-Type", "text/event-stream")
			w.Write([]byte("data: {\"type\":\"session_start\",\"sessionId\":\"sess-1\"}\n\n" +
				"data: {\"type\":\"thinking\",\"content\":\"secret thoughts\"}\n\n" +
				"data: {\"type\":\"text\",\"content\":\"hello \"}\n\n" +
				"data: {\"type\":\"text\",\"content\":\"hyper\"}\n\n" +
				"data: {\"type\":\"done\"}\n\ndata: [DONE]\n\n"))
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	SetRoundTripper(rewriteHost(server.URL))
	defer SetRoundTripper(nil)

	body := []byte(`{"messages":[{"role":"user","content":"unique hyper prompt"}]}`)
	status, text, err := hyperagentWeb(context.Background(), "opus", "Cookie: session=abc; other=2", body)
	if err != nil || status != http.StatusOK || text != "hello hyper" {
		t.Fatalf("status %d text %q err %v", status, text, err)
	}
	if patchCookie != "session=abc; other=2" || chatCookie != "session=abc; other=2" {
		t.Errorf("cookies patch %q chat %q", patchCookie, chatCookie)
	}
	if patchBody["modelId"] != "opus-latest" || patchBody["defaultSubagentModel"] != "opus" ||
		patchBody["runtimeId"] != "claude-agents-sdk" || patchBody["executionMode"] != "auto" {
		t.Errorf("patch body %v", patchBody)
	}
	if chatBody["content"] != "unique hyper prompt" || chatBody["sessionId"] != nil || chatBody["unifiedStream"] != true {
		t.Errorf("chat body %v", chatBody)
	}
	if _, hasModel := chatBody["modelId"]; hasModel {
		t.Errorf("chat body must not carry modelId: %v", chatBody)
	}
}

func TestWebCHyperAgentMissingCookieAndAuthError(t *testing.T) {
	if status, _, err := hyperagentWeb(context.Background(), "", "", []byte(`{"messages":[{"role":"user","content":"hi"}]}`)); status != http.StatusUnauthorized || err == nil {
		t.Fatalf("missing cookie status %d err %v", status, err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		w.Write([]byte(`{"error":"unauthorized"}`))
	}))
	defer server.Close()
	SetRoundTripper(rewriteHost(server.URL))
	defer SetRoundTripper(nil)
	status, _, err := hyperagentWeb(context.Background(), "", "session=stale", []byte(`{"messages":[{"role":"user","content":"another unique prompt"}]}`))
	if status != http.StatusUnauthorized || err == nil || !strings.Contains(err.Error(), "Cookie header") {
		t.Fatalf("status %d err %v", status, err)
	}
}

func innerAITestJWT() string {
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none"}`))
	payload := base64.RawURLEncoding.EncodeToString([]byte(`{"device_id":"dev-1","sub":"jwt@example.com","plan":"pro"}`))
	return header + "." + payload + ".sig"
}

func TestWebCInnerAIFlow(t *testing.T) {
	token := innerAITestJWT() + "-flow"
	var chatBody map[string]any
	var chatCookie, chatUserToken, chatEmail, chatDevice string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		switch r.URL.Path {
		case "/api/v1/users/profile":
			if r.Header.Get("USER-TOKEN") != token {
				t.Errorf("profile USER-TOKEN mismatch")
			}
			w.Write([]byte(`{"data":{"email":"profile@example.com"}}`))
		case "/api/v1/ai_models":
			w.Write([]byte(`{"data":[
				{"id":"uuid-img","llm_model":"flux-image","enable":true},
				{"id":"uuid-sonnet","llm_model":"claude-sonnet-4-5","enable":true,"ai_model_categories":[{"unique_identifier":"text"}]}
			]}`))
		case "/chat":
			chatCookie = r.Header.Get("Cookie")
			chatUserToken = r.Header.Get("USER-TOKEN")
			chatEmail = r.Header.Get("USER-EMAIL")
			chatDevice = r.Header.Get("DEVICE-ID")
			_ = json.Unmarshal(body, &chatBody)
			w.Header().Set("Content-Type", "text/event-stream")
			w.Write([]byte("data: {\"type\":\"status\",\"code\":\"provider_timeout_retry\"}\n\n" +
				"data: {\"type\":\"text\",\"item\":\"hello \"}\n\n" +
				"data: {\"type\":\"text\",\"item\":\"inner\"}\n\n" +
				"data: {\"type\":\"end_stream\",\"item\":\"end\"}\n\n"))
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	SetRoundTripper(rewriteHost(server.URL))
	defer SetRoundTripper(nil)

	body := []byte(`{"messages":[{"role":"system","content":"be brief"},{"role":"user","content":"hi inner"}]}`)
	status, text, err := innerAIWeb(context.Background(), "claude-sonnet-4-5", "token="+token, body)
	if err != nil || status != http.StatusOK || text != "hello inner" {
		t.Fatalf("status %d text %q err %v", status, text, err)
	}
	if chatCookie != "token="+token || chatUserToken != token || chatEmail != "profile@example.com" || chatDevice != "dev-1" {
		t.Errorf("headers cookie-ok=%v token-ok=%v email %q device %q", chatCookie == "token="+token, chatUserToken == token, chatEmail, chatDevice)
	}
	aiModel, _ := chatBody["ai_model"].(map[string]any)
	if aiModel["id"] != "uuid-sonnet" || aiModel["llm_model"] != "claude-sonnet-4-5" {
		t.Errorf("ai_model %v", aiModel)
	}
	if chatBody["message"] != "[Instructions]\nbe brief\n\nhi inner" || chatBody["context_type"] != "no_context" || chatBody["session_id"] == "" {
		t.Errorf("chat body %v", chatBody)
	}
}

func TestWebCInnerAIModelsAuthError(t *testing.T) {
	token := innerAITestJWT() + "-expired"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/users/profile":
			w.WriteHeader(http.StatusUnauthorized)
		case "/api/v1/ai_models":
			w.WriteHeader(http.StatusUnauthorized)
			w.Write([]byte(`{"error":"expired"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	SetRoundTripper(rewriteHost(server.URL))
	defer SetRoundTripper(nil)
	status, _, err := innerAIWeb(context.Background(), "gpt-4o", token, []byte(`{"messages":[{"role":"user","content":"hi"}]}`))
	if status != http.StatusUnauthorized || err == nil || !strings.Contains(err.Error(), "re-paste") {
		t.Fatalf("status %d err %v", status, err)
	}
	if status, _, err := innerAIWeb(context.Background(), "", "", []byte(`{"messages":[{"role":"user","content":"hi"}]}`)); status != http.StatusUnauthorized || err == nil {
		t.Fatalf("missing token status %d err %v", status, err)
	}
}

func kimiTestFrame(flags byte, payload string) []byte {
	framed := make([]byte, 5+len(payload))
	framed[0] = flags
	binary.BigEndian.PutUint32(framed[1:5], uint32(len(payload)))
	copy(framed[5:], payload)
	return framed
}

func TestWebCKimiFlow(t *testing.T) {
	var requestDoc map[string]any
	var auth, contentType, protocol string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if r.URL.Path != "/apiv2/kimi.gateway.chat.v1.ChatService/Chat" {
			t.Errorf("unexpected path %s", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		auth = r.Header.Get("Authorization")
		contentType = r.Header.Get("Content-Type")
		protocol = r.Header.Get("Connect-Protocol-Version")
		if len(body) < 5 || body[0] != 0 || int(binary.BigEndian.Uint32(body[1:5])) != len(body)-5 {
			t.Errorf("bad connect framing: %d bytes", len(body))
			return
		}
		_ = json.Unmarshal(body[5:], &requestDoc)
		w.Header().Set("Content-Type", "application/connect+json")
		w.Write(kimiTestFrame(0, `{"op":"set","mask":"block.think","block":{"think":{"content":"thinking"}}}`))
		w.Write(kimiTestFrame(0, `{"op":"set","mask":"block.text","block":{"text":{"content":"hello "}}}`))
		w.Write(kimiTestFrame(0, `{"op":"append","mask":"block.text.content","block":{"text":{"content":"kimi"}}}`))
		w.Write(kimiTestFrame(2, `{}`))
	}))
	defer server.Close()
	SetRoundTripper(rewriteHost(server.URL))
	defer SetRoundTripper(nil)

	secret := `{"access_token":"kimi-access","refresh_token":"kimi-refresh"}`
	body := []byte(`{"messages":[{"role":"system","content":"be brief"},{"role":"user","content":"first"},{"role":"assistant","content":"answer"},{"role":"user","content":"second"}],"reasoning_effort":"low"}`)
	status, text, err := kimiWeb(context.Background(), "k3", secret, body)
	if err != nil || status != http.StatusOK || text != "hello kimi" {
		t.Fatalf("status %d text %q err %v", status, text, err)
	}
	if auth != "Bearer kimi-access" || contentType != "application/connect+json" || protocol != "1" {
		t.Errorf("headers auth %q content-type %q protocol %q", auth, contentType, protocol)
	}
	if requestDoc["scenario"] != "SCENARIO_K2D5" || requestDoc["chat_id"] != "" {
		t.Errorf("request doc %v", requestDoc)
	}
	message, _ := requestDoc["message"].(map[string]any)
	blocks, _ := message["blocks"].([]any)
	block, _ := blocks[0].(map[string]any)
	textDoc, _ := block["text"].(map[string]any)
	if textDoc["content"] != "first\n\nAssistant: answer\n\nUser: second" {
		t.Errorf("prompt %q", textDoc["content"])
	}
	options, _ := requestDoc["options"].(map[string]any)
	if options["system_prompt"] != "be brief" || options["reasoning_effort"] != "REASONING_EFFORT_LOW" || options["thinking"] != true {
		t.Errorf("options %v", options)
	}
}

func TestWebCKimiRefreshAndErrors(t *testing.T) {
	var chatAuths []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/auth/token/refresh":
			if r.Header.Get("Authorization") != "Bearer old-refresh" {
				t.Errorf("refresh auth %q", r.Header.Get("Authorization"))
			}
			w.Write([]byte(`{"access_token":"fresh-access","refresh_token":"fresh-refresh"}`))
		case "/apiv2/kimi.gateway.chat.v1.ChatService/Chat":
			chatAuths = append(chatAuths, r.Header.Get("Authorization"))
			if r.Header.Get("Authorization") == "Bearer stale-access" {
				w.WriteHeader(http.StatusUnauthorized)
				w.Write([]byte(`{"error":"expired"}`))
				return
			}
			w.Write(kimiTestFrame(0, `{"op":"append","mask":"block.text.content","block":{"text":{"content":"refreshed"}}}`))
			w.Write(kimiTestFrame(2, `{}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	SetRoundTripper(rewriteHost(server.URL))
	defer SetRoundTripper(nil)

	secret := "kimi-auth=stale-access; refresh_token=old-refresh"
	status, text, err := kimiWeb(context.Background(), "k2d6", secret, []byte(`{"messages":[{"role":"user","content":"hi"}]}`))
	if err != nil || status != http.StatusOK || text != "refreshed" {
		t.Fatalf("status %d text %q err %v", status, text, err)
	}
	if len(chatAuths) != 2 || chatAuths[1] != "Bearer fresh-access" {
		t.Errorf("chat auths %v", chatAuths)
	}
	if status, _, err := kimiWeb(context.Background(), "k2d6", "", []byte(`{"messages":[{"role":"user","content":"hi"}]}`)); status != http.StatusUnauthorized || err == nil {
		t.Fatalf("missing token status %d err %v", status, err)
	}
	if status, _, err := kimiWeb(context.Background(), "kimi-k2", "bare-token", []byte(`{"messages":[{"role":"user","content":"hi"}]}`)); status != http.StatusBadRequest || err == nil {
		t.Fatalf("bad model status %d err %v", status, err)
	}
}
