package exec

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// Cursor agent.v1.AgentService/Run. Field numbers match OmniRoute's
// cursorAgentProtobuf.ts (MIT): AgentClientMessage.run_request = 1,
// conversation_state = 1, action = 2, model_details = 3, mcp_tools = 4,
// conversation_id = 5, requested_model = 9, and the user-message fields
// the server requires even when empty.

const cursorAgentURL = "https://api2.cursor.sh/agent.v1.AgentService/Run"
const cursorClientVersion = "2026.07.08-0c04a8a"

func cursorChat(ctx context.Context, model, secret string, body []byte) (int, string, error) {
	token := accessToken(secret)
	if i := strings.Index(token, "::"); i >= 0 {
		token = token[i+2:]
	}
	if token == "" {
		return http.StatusUnauthorized, "", fmt.Errorf("cursor needs an access token")
	}
	user, system := chatText(body)
	if strings.TrimSpace(user) == "" {
		return http.StatusBadRequest, "", fmt.Errorf("cursor needs a user message")
	}
	if system != "" {
		user = system + "\n\n" + user
	}
	payload := wrapConnect(cursorRun(model, user))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cursorAgentURL, bytes.NewReader(payload))
	if err != nil {
		return 0, "", err
	}
	id := randomID()
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/connect+proto")
	req.Header.Set("Connect-Protocol-Version", "1")
	req.Header.Set("Connect-Accept-Encoding", "gzip")
	req.Header.Set("User-Agent", "connect-es/1.6.1")
	req.Header.Set("x-cursor-client-type", "cli")
	req.Header.Set("x-cursor-client-version", cursorClientVersion)
	req.Header.Set("x-ghost-mode", "true")
	req.Header.Set("x-request-id", id)
	req.Header.Set("x-original-request-id", id)
	resp, err := httpClient().Do(req)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	raw := streamChunks(ctx, resp.Body, resp.StatusCode, 8<<20, func(acc []byte) string {
		var t strings.Builder
		for _, f := range connectPayloads(acc) {
			t.WriteString(cursorText(f))
		}
		return t.String()
	})
	if resp.StatusCode >= 400 {
		return resp.StatusCode, "", fmt.Errorf("cursor returned HTTP %d: %s", resp.StatusCode, clip(raw))
	}
	var text strings.Builder
	for _, frame := range connectPayloads(raw) {
		text.WriteString(cursorText(frame))
	}
	if text.Len() == 0 && len(raw) > 0 && raw[0] == '{' {
		return resp.StatusCode, "", fmt.Errorf("cursor returned %s", clip(raw))
	}
	return resp.StatusCode, text.String(), nil
}

func cursorRun(model, user string) []byte {
	if model == "" {
		model = "auto"
	}
	id := randomID()
	userMessage := encodeMessage(1,
		encodeString(1, user),
		encodeString(2, id),
		encodeMessage(3),
		encodeVarintField(4, 1),
	)
	action := encodeMessage(2, encodeMessage(1, userMessage))
	state := encodeMessage(1)
	details := encodeMessage(3, encodeString(1, model), encodeString(3, model), encodeString(4, model))
	tools := encodeMessage(4)
	requested := encodeMessage(9, encodeString(1, model))
	return encodeMessage(1,
		state,
		action,
		details,
		tools,
		encodeString(5, id),
		requested,
		encodeVarintField(12, 0),
		encodeString(16, id),
	)
}

func cursorText(msg []byte) string {
	var out strings.Builder
	for _, top := range decodeFields(msg) {
		if top.num != 1 || top.wire != wtLen {
			continue
		}
		for _, update := range decodeFields(top.b) {
			if update.num != 1 || update.wire != wtLen {
				continue
			}
			for _, delta := range decodeFields(update.b) {
				if delta.num == 1 && delta.wire == wtLen {
					out.Write(delta.b)
				}
			}
		}
	}
	return out.String()
}

func gunzip(payload []byte) ([]byte, error) {
	reader, err := gzip.NewReader(bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	return io.ReadAll(io.LimitReader(reader, 8<<20))
}

func randomID() string {
	var buf [16]byte
	_, _ = rand.Read(buf[:])
	return hex.EncodeToString(buf[:])
}
