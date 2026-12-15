package httpapi

import (
	"bytes"
	"encoding/json"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"strings"

	"airoute/server/internal/catalog"
	"airoute/server/internal/provider/openai"
	"airoute/server/internal/store"
)

func (s *Server) gatewayEmbeddings(w http.ResponseWriter, r *http.Request) {
	s.proxyUpstreamPath(w, r, "/embeddings")
}

func (s *Server) gatewayAudio(w http.ResponseWriter, r *http.Request) {
	s.proxyUpstreamPath(w, r, "/audio/transcriptions")
}

func (s *Server) gatewaySpeech(w http.ResponseWriter, r *http.Request) {
	s.proxyUpstreamPath(w, r, "/audio/speech")
}

func (s *Server) gatewayRerank(w http.ResponseWriter, r *http.Request) {
	s.proxyUpstreamPath(w, r, "/rerank")
}

func (s *Server) proxyUpstreamPath(w http.ResponseWriter, r *http.Request, path string) {
	scope := "embeddings"
	if strings.HasPrefix(path, "/audio/") {
		scope = "audio"
	}
	keyID, ok := s.authorizeScope(w, r, scope)
	if !ok {
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 25<<20))
	if err != nil {
		writeOpenAIError(w, http.StatusBadRequest, "could not read the body", "invalid_request_error", "invalid_body")
		return
	}
	model := modelField(r.Header.Get("Content-Type"), body)
	if model == "" {
		writeOpenAIError(w, http.StatusBadRequest, "model is required", "invalid_request_error", "model_required")
		return
	}
	route, err := s.Store.ResolveRoute(model)
	if err != nil {
		writeOpenAIError(w, http.StatusNotFound, "model not found", "invalid_request_error", "model_not_found")
		return
	}
	if err := s.checkKeyModelProvider(keyID, model, route.Model.ProviderSlug); err != nil {
		writeKeyPolicyError(w, err)
		return
	}
	route.APIKey = providerCredential(route.Model.ProviderSlug, route.APIKey)
	if strings.Contains(r.Header.Get("Content-Type"), "application/json") || json.Valid(body) {
		rewritten, _, err := openai.RewriteChatModel(body, route.Model.UpstreamID)
		if err == nil {
			body = rewritten
		}
	}
	header := http.Header{}
	wire := catalog.For(route.Model.ProviderSlug)
	switch wire.Auth {
	case "x-api-key":
		header.Set("x-api-key", route.APIKey)
	case "cookie":
		openai.ApplyCredential(header, route.APIKey, true)
	default:
		openai.ApplyCredential(header, route.APIKey, false)
	}
	for key, value := range wire.Headers {
		header.Set(key, value)
	}
	for key, value := range route.CustomHeaders {
		header.Set(key, value)
	}
	if ct := r.Header.Get("Content-Type"); ct != "" {
		header.Set("Content-Type", ct)
	} else {
		header.Set("Content-Type", "application/json")
	}
	header.Set("Accept", "application/json")
	endpoint := catalog.ChatURL(route.BaseURL, path)
	resp, err := s.OpenAI.Send(r.Context(), http.MethodPost, endpoint, body, header)
	if err != nil {
		_ = s.addRouteLog(r, store.LogInput{Source: "gateway", RouterKeyID: keyID, ModelID: route.Model.ID, StatusCode: http.StatusBadGateway, ErrorMessage: err.Error()})
		writeOpenAIError(w, http.StatusBadGateway, err.Error(), "server_error", "upstream_error")
		return
	}
	defer resp.Body.Close()
	payload, _ := io.ReadAll(io.LimitReader(resp.Body, 25<<20))
	// Log every completed call: RPM/TPM and budget accounting count
	// request_logs, so an unlogged success would be unlimited.
	prompt, completion := openai.UsageFromCompletion(payload)
	_ = s.addRouteLog(r, store.LogInput{Source: "gateway", RouterKeyID: keyID, ModelID: route.Model.ID, StatusCode: resp.StatusCode, PromptTokens: prompt, CompletionTokens: completion, ErrorMessage: errorMessageFor(resp.StatusCode, payload)})
	if contentType := resp.Header.Get("Content-Type"); contentType != "" {
		w.Header().Set("Content-Type", contentType)
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(payload)
}

func modelField(contentType string, body []byte) string {
	if strings.Contains(contentType, "multipart/") {
		_, params, err := mime.ParseMediaType(contentType)
		if err != nil {
			return ""
		}
		reader := multipart.NewReader(bytes.NewReader(body), params["boundary"])
		for {
			part, err := reader.NextPart()
			if err != nil {
				return ""
			}
			if part.FormName() == "model" {
				raw, _ := io.ReadAll(io.LimitReader(part, 256))
				return strings.TrimSpace(string(raw))
			}
		}
	}
	var meta struct {
		Model string `json:"model"`
	}
	_ = json.Unmarshal(body, &meta)
	return strings.TrimSpace(meta.Model)
}
