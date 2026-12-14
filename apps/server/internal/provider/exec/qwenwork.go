package exec

import (
	"bufio"
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/md5"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"
)

// QwenWork (and its enterprise edition) chat through a signed COSY envelope,
// the way OmniRoute does: the account catalog is fetched from
// /algo/api/v2/model/list, then the chat payload is POSTed to
// /algo/api/v2/service/pro/sse/agent_chat_generation and the SSE answer is
// OpenAI-shaped chunks. Signing wraps an ephemeral AES key with COSY's
// public key; the Authorization header is Bearer COSY.<payload>.<md5 sig>.

const (
	qwenworkGateway  = "https://gateway.qwenwork.cn"
	qwenworkChatPath = "/algo/api/v2/service/pro/sse/agent_chat_generation"
	cosyVersion      = "1.1.59"
)

// COSY's public key wraps the ephemeral key for the account envelope.
const cosyPublicKeyPEM = `-----BEGIN PUBLIC KEY-----
MIGfMA0GCSqGSIb3DQEBAQUAA4GNADCBiQKBgQDA8iMH5c02LilrsERw9t6Pv5Nc
4k6Pz1EaDicBMpdpxKduSZu5OANqUq8er4GM95omAGIOPOh+Nx0spthYA2BqGz+l
6HRkPJ7S236FZz73In/KVuLnwI8JJ2CbuJap8kvheCCZpmAWpb/cPx/3Vr/J6I17
XcW+ML9FoCI6AOvOzwIDAQAB
-----END PUBLIC KEY-----`

var qwenworkStaticModels = []struct {
	Key, Name string
}{
	{"flash", "Flash"},
	{"pro", "Pro"},
	{"qwen3.8-max-preview", "Qwen3.8-Max Preview"},
}

type qwenworkCreds struct {
	token      string
	userID     string
	machineID  string
	email      string
	origin     string
	enterprise bool
}

var enterpriseDomainPattern = regexp.MustCompile(`^(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$`)

func qwenworkOrigin(slug, secret string) (string, error) {
	if slug == "qwenwork" {
		return qwenworkGateway, nil
	}
	host := secretField(secret, "enterpriseHost", "enterprise_host", "host")
	if host == "" {
		host = os.Getenv("QWENWORK_ENTERPRISE_HOST")
	}
	host = strings.ToLower(strings.TrimSpace(host))
	host = strings.TrimPrefix(host, "https://")
	host = strings.TrimSuffix(host, "/")
	if host == "" || len(host) > 253 || !enterpriseDomainPattern.MatchString(host) ||
		strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") ||
		strings.HasSuffix(host, ".internal") {
		return "", fmt.Errorf(
			"qwenwork-enterprise needs its enterprise host: save it as enterpriseHost in the credential or set QWENWORK_ENTERPRISE_HOST (a public domain like qwenwork.example.com)")
	}
	return "https://" + host, nil
}

// qwenworkSignedHeaders builds the COSY header set for one request.
func qwenworkSignedHeaders(rawURL string, body []byte, creds qwenworkCreds) (http.Header, error) {
	if creds.token == "" || creds.userID == "" || creds.machineID == "" {
		return nil, fmt.Errorf("qwenwork device credentials are missing (token, userId, machineId)")
	}
	key := []byte(newUUID()[:16])
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	infoPlain, _ := json.Marshal(map[string]any{
		"uid": creds.userID, "security_oauth_token": creds.token,
		"name": "", "aid": "", "email": creds.email,
	})
	padded := pkcs7Pad(infoPlain, block.BlockSize())
	infoCipher := make([]byte, len(padded))
	cipher.NewCBCEncrypter(block, key).CryptBlocks(infoCipher, padded)
	info := base64.StdEncoding.EncodeToString(infoCipher)

	pemBlock, _ := pem.Decode([]byte(cosyPublicKeyPEM))
	if pemBlock == nil {
		return nil, fmt.Errorf("cosy public key is unreadable")
	}
	parsed, err := x509.ParsePKIXPublicKey(pemBlock.Bytes)
	if err != nil {
		return nil, err
	}
	publicKey, ok := parsed.(*rsa.PublicKey)
	if !ok {
		return nil, fmt.Errorf("cosy public key is not RSA")
	}
	wrapped, err := rsa.EncryptPKCS1v15(rand.Reader, publicKey, key)
	if err != nil {
		return nil, err
	}
	wrappedKey := base64.StdEncoding.EncodeToString(wrapped)
	payloadJSON, _ := json.Marshal(map[string]any{
		"version": "v1", "requestId": newUUID(), "info": info,
		"cosyVersion": cosyVersion, "ideVersion": "",
	})
	payload := base64.StdEncoding.EncodeToString(payloadJSON)
	timestamp := fmt.Sprint(time.Now().Unix())
	parsedURL, err := url.Parse(rawURL)
	if err != nil {
		return nil, err
	}
	path := parsedURL.Path
	if strings.HasPrefix(path, "/algo/") {
		path = strings.TrimPrefix(path, "/algo")
	}
	signatureInput := append([]byte(payload+"\n"+wrappedKey+"\n"+timestamp+"\n"), body...)
	signatureInput = append(signatureInput, []byte("\n"+path)...)
	signature := md5Hex(signatureInput)

	header := http.Header{}
	header.Set("Authorization", "Bearer COSY."+payload+"."+signature)
	header.Set("Cosy-Key", wrappedKey)
	header.Set("Cosy-User", creds.userID)
	header.Set("Cosy-Date", timestamp)
	header.Set("Cosy-Version", cosyVersion)
	header.Set("Cosy-Machineid", creds.machineID)
	header.Set("Cosy-Machinetoken", creds.machineID)
	header.Set("Cosy-Machinetype", "5")
	header.Set("Cosy-Machineos", "x86_64_windows")
	header.Set("Cosy-Clienttype", "6")
	header.Set("Cosy-Clientip", "127.0.0.1")
	header.Set("Cosy-Bodyhash", md5Hex(body))
	header.Set("Cosy-Bodylength", fmt.Sprint(len(body)))
	header.Set("Cosy-Sigpath", path)
	header.Set("Cosy-Data-Policy", "disagree")
	header.Set("Cosy-Scene", "qwork")
	header.Set("Cosy-Business-Product", "qoder_work")
	header.Set("Cosy-Business-Type", "agent")
	header.Set("Cosy-Organization-Id", "")
	header.Set("Cosy-Organization-Tags", "")
	header.Set("Login-Version", "v2")
	header.Set("X-Request-Id", newUUID())
	return header, nil
}

func pkcs7Pad(data []byte, blockSize int) []byte {
	padding := blockSize - len(data)%blockSize
	out := append([]byte(nil), data...)
	for i := 0; i < padding; i++ {
		out = append(out, byte(padding))
	}
	return out
}

func md5Hex(data []byte) string {
	sum := md5.Sum(data)
	return hex.EncodeToString(sum[:])
}

type qwenworkModelConfig struct {
	Key             string `json:"key"`
	DisplayName     string `json:"display_name"`
	MaxOutputTokens int    `json:"max_output_tokens"`
	IsReasoning     bool   `json:"is_reasoning"`
	Source          string `json:"source"`
}

// qwenworkCatalog fetches the account model list; the enterprise edition
// falls back to the static list when its gateway answers 503.
func qwenworkCatalog(ctx context.Context, creds qwenworkCreds) ([]qwenworkModelConfig, error) {
	endpoint := creds.origin + "/algo/api/v2/model/list"
	header, err := qwenworkSignedHeaders(endpoint, nil, creds)
	if err != nil {
		return nil, err
	}
	header.Set("Accept", "application/json")
	header.Set("Accept-Encoding", "identity")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header = header
	resp, err := httpClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	payload, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, fmt.Errorf("qwenwork rejected the device token (HTTP %d); sign in again", resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		if creds.enterprise && resp.StatusCode == http.StatusServiceUnavailable {
			var configs []qwenworkModelConfig
			for _, model := range qwenworkStaticModels {
				configs = append(configs, qwenworkModelConfig{Key: model.Key, DisplayName: model.Name})
			}
			return configs, nil
		}
		return nil, fmt.Errorf("qwenwork model discovery failed (HTTP %d)", resp.StatusCode)
	}
	var doc struct {
		Qwork []qwenworkModelConfig `json:"qwork"`
	}
	if json.Unmarshal(payload, &doc) != nil {
		return nil, fmt.Errorf("qwenwork model discovery returned an invalid catalog")
	}
	var configs []qwenworkModelConfig
	seen := map[string]bool{}
	for _, config := range doc.Qwork {
		config.Key = strings.TrimSpace(config.Key)
		if config.Key == "" || config.Key == "auto" || config.Key == "default" || seen[config.Key] {
			continue
		}
		seen[config.Key] = true
		configs = append(configs, config)
	}
	return configs, nil
}

// qwenworkAccountUserID resolves the user id for a pasted token that did not
// carry one from the device sign-in.
func qwenworkAccountUserID(ctx context.Context, origin, token string) string {
	endpoint := origin + "/api/v1/adapter/user/account-context?include=user,plan,quota"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return ""
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	resp, err := httpClient().Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	payload, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var doc struct {
		Data struct {
			User struct {
				ID    any    `json:"id"`
				Email string `json:"email"`
			} `json:"user"`
		} `json:"data"`
	}
	if json.Unmarshal(payload, &doc) != nil || doc.Data.User.ID == nil {
		return ""
	}
	return fmt.Sprint(doc.Data.User.ID)
}

func qwenworkChat(ctx context.Context, slug, model, secret string, body []byte) (int, string, error) {
	token := accessToken(secret)
	if token == "" {
		return http.StatusUnauthorized, "", fmt.Errorf("qwenwork sign-in is required")
	}
	origin, err := qwenworkOrigin(slug, secret)
	if err != nil {
		return http.StatusBadRequest, "", err
	}
	creds := qwenworkCreds{
		token:      token,
		userID:     secretField(secret, "userId", "user_id", "uid"),
		machineID:  secretField(secret, "machineId", "machine_id"),
		email:      secretField(secret, "email"),
		origin:     origin,
		enterprise: slug == "qwenwork-enterprise",
	}
	if creds.userID == "" {
		creds.userID = qwenworkAccountUserID(ctx, origin, token)
	}
	if creds.userID == "" {
		return http.StatusUnauthorized, "", fmt.Errorf(
			"qwenwork credential has no userId and the account lookup failed; sign in again or paste a fresh token")
	}
	if creds.machineID == "" {
		creds.machineID = os.Getenv("QWENWORK_MACHINE_ID")
	}
	if creds.machineID == "" {
		host, _ := os.Hostname()
		sum := sha256.Sum256([]byte("wowrouter-qwenwork|" + host + "|" + creds.userID))
		creds.machineID = hex.EncodeToString(sum[:16])
	}

	configs, err := qwenworkCatalog(ctx, creds)
	if err != nil {
		if strings.Contains(err.Error(), "rejected the device token") {
			return http.StatusUnauthorized, "", err
		}
		return http.StatusBadGateway, "", err
	}
	var config *qwenworkModelConfig
	for i := range configs {
		if configs[i].Key == model {
			config = &configs[i]
			break
		}
	}
	if config == nil {
		// A static model the catalog did not list still gets a try with a
		// bare config, matching the enterprise local-catalog fallback.
		for _, static := range qwenworkStaticModels {
			if static.Key == model {
				config = &qwenworkModelConfig{Key: static.Key, DisplayName: static.Name}
				break
			}
		}
	}
	if config == nil {
		return http.StatusNotFound, "", fmt.Errorf("model %q is unavailable on this QwenWork account", model)
	}

	payload := buildQwenworkPayload(body, *config, creds.userID)
	wire, _ := json.Marshal(payload)
	endpoint := origin + qwenworkChatPath + "?FetchKeys=llm_model_result&AgentId=agent_common"
	header, err := qwenworkSignedHeaders(endpoint, wire, creds)
	if err != nil {
		return http.StatusBadGateway, "", err
	}
	header.Set("Content-Type", "application/json")
	header.Set("Accept-Encoding", "identity")
	header.Set("Accept", "text/event-stream")
	header.Set("X-Model-Key", config.Key)
	source := config.Source
	if source == "" {
		source = "system"
	}
	header.Set("X-Model-Source", source)

	reqCtx, cancel := context.WithTimeout(ctx, 120*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, endpoint, bytes.NewReader(wire))
	if err != nil {
		return http.StatusBadGateway, "", err
	}
	req.Header = header
	resp, err := httpClient().Do(req)
	if err != nil {
		return http.StatusBadGateway, "", fmt.Errorf("qwenwork upstream request failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		payload, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		status := resp.StatusCode
		if status < 400 {
			status = http.StatusBadGateway
		}
		return status, "", fmt.Errorf("qwenwork chat failed with status %d: %s", resp.StatusCode, clip(payload))
	}
	text, err := parseQwenworkStream(ctx, resp.Body)
	if err != nil {
		return http.StatusBadGateway, "", err
	}
	if strings.TrimSpace(text) == "" {
		return http.StatusBadGateway, "", fmt.Errorf("qwenwork returned no model output")
	}
	return http.StatusOK, strings.TrimSpace(text), nil
}

func buildQwenworkPayload(body []byte, config qwenworkModelConfig, userID string) map[string]any {
	var doc struct {
		Messages []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
		Tools             []json.RawMessage `json:"tools"`
		MaxTokens         int               `json:"max_tokens"`
		MaxCompletionToks int               `json:"max_completion_tokens"`
	}
	_ = json.Unmarshal(body, &doc)
	var systems []string
	var messages []any
	lastUser := ""
	for _, message := range doc.Messages {
		text := messageText(message.Content)
		if message.Role == "system" || message.Role == "developer" {
			systems = append(systems, text)
			continue
		}
		messages = append(messages, map[string]any{"role": message.Role, "content": text})
		if message.Role == "user" {
			lastUser = text
		}
	}
	requestID := newUUID()
	sessionSum := sha256.Sum256([]byte(fmt.Sprintf("[%q,%q]", userID, config.Key)))
	maxTokens := doc.MaxCompletionToks
	if maxTokens == 0 {
		maxTokens = doc.MaxTokens
	}
	limit := config.MaxOutputTokens
	if limit <= 0 {
		limit = 32768
	}
	if maxTokens <= 0 || maxTokens > limit {
		maxTokens = limit
	}
	tools := doc.Tools
	if tools == nil {
		tools = []json.RawMessage{}
	}
	name := lastUser
	if len(name) > 30 {
		name = name[:30]
	}
	return map[string]any{
		"request_id": requestID, "request_set_id": requestID, "chat_record_id": requestID,
		"session_id": hex.EncodeToString(sessionSum[:])[:32],
		"stream":     true, "chat_task": "FREE_INPUT", "is_reply": true, "is_retry": false,
		"source": 1, "version": "3", "session_type": "qodercli",
		"agent_id": "agent_common", "task_id": "common",
		"system":     strings.Join(systems, "\n\n"),
		"messages":   messages,
		"tools":      tools,
		"parameters": map[string]any{"max_tokens": maxTokens},
		"chat_context": map[string]any{
			"chatPrompt": "", "imageUrls": nil,
			"extra": map[string]any{
				"context": []any{},
				"modelConfig": map[string]any{
					"key": config.Key, "is_reasoning": config.IsReasoning,
				},
				"originalContent": lastUser,
			},
			"features": []any{}, "text": lastUser,
		},
		"model_config": config,
		"business": map[string]any{
			"product": "cli", "version": "1.0.0", "type": "agent", "stage": "start",
			"id": requestID, "name": name, "begin_at": time.Now().UnixMilli(),
		},
	}
}

// parseQwenworkStream reads SSE data lines. Each event may be a bare OpenAI
// chunk or a wrapper {statusCodeValue, body} whose body is the chunk JSON.
func parseQwenworkStream(ctx context.Context, reader io.Reader) (string, error) {
	var out strings.Builder
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 64*1024), 4<<20)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "[DONE]" {
			break
		}
		text, done, err := qwenworkEventText(data)
		if err != nil {
			return out.String(), err
		}
		out.WriteString(text)
		emitDelta(ctx, text)
		if done {
			break
		}
	}
	return out.String(), scanner.Err()
}

func qwenworkEventText(data string) (string, bool, error) {
	var wrapper struct {
		StatusCodeValue *int            `json:"statusCodeValue"`
		Body            json.RawMessage `json:"body"`
	}
	chunkRaw := []byte(data)
	if json.Unmarshal(chunkRaw, &wrapper) == nil && wrapper.Body != nil {
		if wrapper.StatusCodeValue != nil && *wrapper.StatusCodeValue != 200 {
			return "", true, fmt.Errorf("qwenwork chat failed with status %d", *wrapper.StatusCodeValue)
		}
		var bodyText string
		if json.Unmarshal(wrapper.Body, &bodyText) == nil {
			if bodyText == "[DONE]" {
				return "", true, nil
			}
			chunkRaw = []byte(bodyText)
		} else {
			chunkRaw = wrapper.Body
		}
	}
	var chunk struct {
		Choices []struct {
			Delta struct {
				Content json.RawMessage `json:"content"`
			} `json:"delta"`
			Message struct {
				Content json.RawMessage `json:"content"`
			} `json:"message"`
			Text string `json:"text"`
		} `json:"choices"`
	}
	if json.Unmarshal(chunkRaw, &chunk) != nil {
		return "", false, nil
	}
	var out strings.Builder
	for _, choice := range chunk.Choices {
		out.WriteString(messageText(choice.Delta.Content))
		if len(choice.Delta.Content) == 0 {
			out.WriteString(messageText(choice.Message.Content))
		}
		out.WriteString(choice.Text)
	}
	return out.String(), false, nil
}
