package httpapi

import (
	"bytes"
	"encoding/json"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"strings"
	"time"

	"airoute/server/internal/catalog"
	"airoute/server/internal/provider/openai"
	"airoute/server/internal/store"
)

// Media routes slice B: image edits/upscale, audio translations, OCR, music.
//
// Honesty rules: a request is only forwarded to a provider whose stored
// credential and wire protocol can actually serve it. Providers that speak a
// private session-cookie API (Suno, Udio) or a generation-only native media
// protocol get a clear 400 instead of a fake success or a doomed forward.

// gatewayAudioTranslations mirrors gatewayAudio (transcriptions) but forwards
// to the upstream translations endpoint, which returns English text.
func (s *Server) gatewayAudioTranslations(w http.ResponseWriter, r *http.Request) {
	s.proxyUpstreamPath(w, r, "/audio/translations")
}

func (s *Server) gatewayImageEdits(w http.ResponseWriter, r *http.Request) {
	s.gatewayForward(w, r, forwardSpec{
		path:  "/images/edits",
		check: imageEditCheck,
		validate: func(in mediaInput) string {
			if !in.hasImage {
				return "An image is required: send an `image` file part (multipart) or an `image`/`image_url` field (JSON)."
			}
			if strings.TrimSpace(in.fields["prompt"]) == "" {
				return "The prompt field is required for image edits."
			}
			return ""
		},
	})
}

func (s *Server) gatewayImageUpscale(w http.ResponseWriter, r *http.Request) {
	s.gatewayForward(w, r, forwardSpec{
		path:  "/images/upscale",
		check: imageEditCheck,
		validate: func(in mediaInput) string {
			if !in.hasImage {
				return "An image is required: send an `image` file part (multipart) or an `image`/`image_url` field (JSON)."
			}
			return ""
		},
	})
}

func (s *Server) gatewayMusicGenerations(w http.ResponseWriter, r *http.Request) {
	s.gatewayForward(w, r, forwardSpec{
		path:          "/music/generations",
		accept:        "audio/*, application/json",
		allowProvider: map[string]bool{"elevenlabs": true},
		check:         musicCheck,
		validate: func(in mediaInput) string {
			if strings.TrimSpace(in.fields["prompt"]) == "" {
				return "The prompt field is required for music generation."
			}
			return ""
		},
		// ElevenLabs music lives at POST /v1/music with an xi-api-key header
		// and returns audio bytes; there is no model field to rewrite.
		adapt: func(route store.Route, body []byte, contentType string) (string, []byte, string, map[string]string) {
			if route.Model.ProviderSlug != "elevenlabs" {
				return "", body, contentType, nil
			}
			var payload map[string]any
			if json.Unmarshal(body, &payload) != nil {
				payload = map[string]any{}
			}
			delete(payload, "model")
			if _, ok := payload["music_length_ms"]; !ok {
				if seconds, ok := payload["duration_seconds"].(float64); ok && seconds > 0 {
					payload["music_length_ms"] = int(seconds * 1000)
				}
			}
			delete(payload, "duration_seconds")
			next, _ := json.Marshal(payload)
			return "/music", next, "application/json", map[string]string{"xi-api-key": route.APIKey}
		},
	})
}

// gatewayMusicModels lists catalog models that look music-capable, marking
// ones this router cannot actually call (Suno/Udio session-cookie APIs).
func (s *Server) gatewayMusicModels(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.authorizeScope(w, r, "media"); !ok {
		return
	}
	data := []map[string]any{}
	if _, apiKey, _, enabled, err := s.Store.ProviderSecret("elevenlabs"); err == nil && enabled && apiKey != "" {
		data = append(data, map[string]any{
			"id": "elevenlabs/music_v1", "object": "model", "owned_by": "elevenlabs", "supported": true,
		})
	}
	if items, err := s.Store.ListActiveModels(); err == nil {
		for _, item := range items {
			switch {
			case item.ProviderSlug == "suno" || item.ProviderSlug == "udio":
				data = append(data, map[string]any{
					"id": item.ID, "object": "model", "owned_by": item.ProviderSlug, "supported": false,
					"note": "Session-cookie web API; this router cannot call it. Use an ElevenLabs key or an OpenAI-compatible music model.",
				})
			case strings.Contains(strings.ToLower(item.UpstreamID), "music"):
				data = append(data, map[string]any{
					"id": item.ID, "object": "model", "owned_by": item.ProviderSlug, "supported": true,
				})
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"object": "list", "data": data})
}

// gatewayOCR accepts {model, image|image_url|document, ...} and forwards to
// the provider OCR endpoint. Mistral's POST /v1/ocr is the known shape:
// {model, document:{type:"image_url",image_url} | {type:"document_url",document_url}}.
// Other providers are only used when the model id itself says OCR, and the
// same body is forwarded to their /ocr path; the upstream decides.
func (s *Server) gatewayOCR(w http.ResponseWriter, r *http.Request) {
	keyID, ok := s.authorizeScope(w, r, "media")
	if !ok {
		return
	}
	started := time.Now()
	body, err := readBody(r, 32<<20)
	if err != nil {
		s.failChat(w, "gateway", keyID, "", http.StatusBadRequest, "invalid_request_error", "invalid_body", err.Error(), started)
		return
	}
	var payload map[string]any
	if json.Unmarshal(body, &payload) != nil {
		s.failChat(w, "gateway", keyID, "", http.StatusBadRequest, "invalid_request_error", "invalid_body", "OCR expects a JSON body with model and image/image_url/document.", started)
		return
	}
	model, _ := payload["model"].(string)
	model = strings.TrimSpace(model)
	if model == "" {
		model = s.defaultOCRModel()
	}
	if model == "" {
		s.failChat(w, "gateway", keyID, "", http.StatusBadRequest, "invalid_request_error", "model_required",
			"The model field is required. No active OCR model is configured; save a Mistral API key and call model `mistral/mistral-ocr-latest`, or activate an OCR model from a provider.", started)
		return
	}
	source := ""
	for _, field := range []string{"image_url", "image", "url", "document_url"} {
		if value, ok := payload[field].(string); ok && strings.TrimSpace(value) != "" {
			source = strings.TrimSpace(value)
			break
		}
	}
	_, hasDocument := payload["document"]
	if source == "" && !hasDocument {
		s.failChat(w, "gateway", keyID, model, http.StatusBadRequest, "invalid_request_error", "image_required",
			"An image is required: send `image_url` (URL or data: URI), `image` (URL or base64), or a Mistral-style `document` object.", started)
		return
	}
	route, err := s.resolveMediaRoute(model, map[string]bool{"mistral": true})
	if err != nil {
		s.failChat(w, "gateway", keyID, model, http.StatusNotFound, "invalid_request_error", "model_not_found", "The model `"+model+"` does not exist.", started)
		return
	}
	if err := s.checkKeyAllowList(keyID, model, route.Model.ProviderSlug); err != nil {
		writeKeyPolicyError(w, err)
		return
	}
	if message := ocrCheck(route); message != "" {
		s.failChat(w, "gateway", keyID, route.Model.ID, http.StatusBadRequest, "invalid_request_error", "wrong_endpoint", message, started)
		return
	}
	if err := s.checkKeyModelProvider(keyID, route.Model.ID, route.Model.ProviderSlug); err != nil {
		status, code := keyPolicyStatus(err)
		s.failChat(w, "gateway", keyID, route.Model.ID, status, "permission_error", code, err.Error(), started)
		return
	}
	// Build the upstream body: pass through optional OCR fields, replace the
	// router-facing image fields with a document object.
	upstream := map[string]any{}
	for key, value := range payload {
		switch key {
		case "model", "image", "image_url", "url", "document_url":
		default:
			upstream[key] = value
		}
	}
	upstream["model"] = route.Model.UpstreamID
	if !hasDocument {
		upstream["document"] = ocrDocument(source)
	}
	next, _ := json.Marshal(upstream)
	s.forwardToRoute(w, r, keyID, route, "/ocr", next, "application/json", "application/json", nil, started)
}

func ocrDocument(source string) map[string]any {
	if strings.HasPrefix(source, "data:") || strings.HasPrefix(source, "http://") || strings.HasPrefix(source, "https://") {
		if parsed, err := url.Parse(source); err == nil && strings.HasSuffix(strings.ToLower(parsed.Path), ".pdf") {
			return map[string]any{"type": "document_url", "document_url": source}
		}
		return map[string]any{"type": "image_url", "image_url": source}
	}
	// Bare base64 payload.
	return map[string]any{"type": "image_url", "image_url": "data:image/png;base64," + source}
}

func (s *Server) defaultOCRModel() string {
	items, err := s.Store.ListActiveModels()
	if err != nil {
		return ""
	}
	for _, item := range items {
		if strings.Contains(strings.ToLower(item.UpstreamID), "ocr") {
			return item.ID
		}
	}
	return ""
}

// resolveMediaRoute resolves a catalog model, and additionally allows
// "<provider>/<upstream-id>" for providers in allowProvider even when that
// upstream id is not a catalog row (e.g. mistral/mistral-ocr-latest,
// elevenlabs/music_v1), using the stored provider credential and base URL.
func (s *Server) resolveMediaRoute(model string, allowProvider map[string]bool) (store.Route, error) {
	route, err := s.Store.ResolveRoute(model)
	if err == nil {
		return route, nil
	}
	slug, upstreamID, found := strings.Cut(model, "/")
	if !found || !allowProvider[slug] || strings.TrimSpace(upstreamID) == "" {
		return store.Route{}, err
	}
	baseURL, apiKey, protocol, enabled, secretErr := s.Store.ProviderSecret(slug)
	if secretErr != nil {
		return store.Route{}, err
	}
	return store.Route{
		Model: store.Model{
			ID: model, ProviderSlug: slug, UpstreamID: upstreamID,
			DisplayName: upstreamID, Active: true,
		},
		Protocol:   protocol,
		BaseURL:    baseURL,
		APIKey:     apiKey,
		ProviderOn: enabled,
	}, nil
}

func imageEditCheck(route store.Route) string {
	if route.Model.Kind != catalog.KindImage {
		return "This model is not an image model. Image edits/upscale need an image model, e.g. one listed for POST /v1/images/generations."
	}
	if route.Protocol != catalog.ProtocolOpenAIChat {
		return "Provider " + route.Model.ProviderSlug + " uses the " + route.Protocol +
			" protocol, which has no OpenAI-style /images/edits or /images/upscale endpoint this router can call. Use an OpenAI-compatible image provider."
	}
	return ""
}

func musicCheck(route store.Route) string {
	switch route.Model.ProviderSlug {
	case "elevenlabs":
		return ""
	case "suno", "udio":
		return "Provider " + route.Model.ProviderSlug +
			" is a session-cookie web API with no endpoint this router can call for music generation. Use an ElevenLabs key (model elevenlabs/music_v1) or an OpenAI-compatible music model."
	}
	if strings.Contains(strings.ToLower(route.Model.UpstreamID), "music") && route.Protocol == catalog.ProtocolOpenAIChat {
		return ""
	}
	return "This model is not a music model. Music generation needs an ElevenLabs key (model elevenlabs/music_v1) or an OpenAI-compatible model whose id contains `music`; see GET /v1/music/models."
}

func ocrCheck(route store.Route) string {
	if route.Model.ProviderSlug == "mistral" && strings.Contains(strings.ToLower(route.Model.UpstreamID), "ocr") {
		return ""
	}
	if strings.Contains(strings.ToLower(route.Model.UpstreamID), "ocr") && route.Protocol == catalog.ProtocolOpenAIChat {
		return ""
	}
	return "This model is not an OCR model. OCR needs a Mistral key (model mistral/mistral-ocr-latest) or an OpenAI-compatible model whose id contains `ocr`."
}

type mediaInput struct {
	fields   map[string]string
	hasImage bool
}

type forwardSpec struct {
	path          string
	accept        string
	allowProvider map[string]bool
	check         func(route store.Route) string
	validate      func(in mediaInput) string
	// adapt may rewrite path/body/content-type and add headers per provider.
	adapt func(route store.Route, body []byte, contentType string) (path string, next []byte, nextContentType string, extraHeaders map[string]string)
}

// gatewayForward is the shared OpenAI-style forward for edits/upscale/music:
// authorize (media scope: image edits/upscale and music), resolve the model, capability-check it, rewrite the model field
// to the upstream id (JSON or multipart), forward with the stored credential,
// and fail over across the provider's accounts like proxyMedia does.
func (s *Server) gatewayForward(w http.ResponseWriter, r *http.Request, spec forwardSpec) {
	keyID, ok := s.authorizeScope(w, r, "media")
	if !ok {
		return
	}
	started := time.Now()
	body, err := readBody(r, 32<<20)
	if err != nil {
		s.failChat(w, "gateway", keyID, "", http.StatusBadRequest, "invalid_request_error", "invalid_body", err.Error(), started)
		return
	}
	contentType := r.Header.Get("Content-Type")
	model := modelField(contentType, body)
	if model == "" {
		s.failChat(w, "gateway", keyID, "", http.StatusBadRequest, "invalid_request_error", "model_required", "The model field is required.", started)
		return
	}
	if spec.validate != nil {
		if message := spec.validate(parseMediaInput(contentType, body)); message != "" {
			s.failChat(w, "gateway", keyID, model, http.StatusBadRequest, "invalid_request_error", "invalid_request", message, started)
			return
		}
	}
	route, err := s.resolveMediaRoute(model, spec.allowProvider)
	if err != nil {
		s.failChat(w, "gateway", keyID, model, http.StatusNotFound, "invalid_request_error", "model_not_found", "The model `"+model+"` does not exist.", started)
		return
	}
	if err := s.checkKeyAllowList(keyID, model, route.Model.ProviderSlug); err != nil {
		writeKeyPolicyError(w, err)
		return
	}
	if spec.check != nil {
		if message := spec.check(route); message != "" {
			s.failChat(w, "gateway", keyID, route.Model.ID, http.StatusBadRequest, "invalid_request_error", "wrong_endpoint", message, started)
			return
		}
	}
	if err := s.checkKeyModelProvider(keyID, route.Model.ID, route.Model.ProviderSlug); err != nil {
		status, code := keyPolicyStatus(err)
		s.failChat(w, "gateway", keyID, route.Model.ID, status, "permission_error", code, err.Error(), started)
		return
	}
	parts, err := s.Store.ExpandAccounts(route)
	if err != nil {
		s.failChat(w, "gateway", keyID, route.Model.ID, http.StatusInternalServerError, "server_error", "internal_error", err.Error(), started)
		return
	}
	accept := spec.accept
	if accept == "" {
		accept = "application/json"
	}
	for i, part := range parts {
		part.APIKey = providerCredential(part.Model.ProviderSlug, part.APIKey)
		last := i == len(parts)-1
		if !routeReady(part) {
			if last {
				s.failChat(w, "gateway", keyID, part.Model.ID, http.StatusNotFound, "invalid_request_error", "model_not_found", routeBlockedMessage(model, part), started)
				return
			}
			continue
		}
		upstreamBody, upstreamContentType := rewriteModelField(contentType, body, part.Model.UpstreamID)
		path := spec.path
		var extra map[string]string
		if spec.adapt != nil {
			var adaptedPath string
			adaptedPath, upstreamBody, upstreamContentType, extra = spec.adapt(part, upstreamBody, upstreamContentType)
			if adaptedPath != "" {
				path = adaptedPath
			}
		}
		status, payload, respContentType, sendErr := s.sendToRoute(r, part, path, upstreamBody, upstreamContentType, accept, extra)
		if sendErr != nil {
			_ = s.addRouteLog(r, store.LogInput{
				Source: "gateway", RouterKeyID: keyID, ModelID: part.Model.ID,
				StatusCode: http.StatusBadGateway, LatencyMS: int(time.Since(started).Milliseconds()), ErrorMessage: sendErr.Error(),
			})
			if !last {
				continue
			}
			s.failChat(w, "gateway", keyID, part.Model.ID, http.StatusBadGateway, "server_error", "upstream_error", sendErr.Error(), started)
			return
		}
		message := ""
		if status >= 400 {
			message = upstreamErrorMessage(payload)
		}
		_ = s.addRouteLog(r, store.LogInput{
			Source: "gateway", RouterKeyID: keyID, ModelID: part.Model.ID,
			StatusCode: status, LatencyMS: int(time.Since(started).Milliseconds()), ErrorMessage: message,
		})
		if status >= 400 && !last {
			continue
		}
		if status < 400 {
			s.noteAccount(part)
		}
		if respContentType != "" {
			w.Header().Set("Content-Type", respContentType)
		} else {
			w.Header().Set("Content-Type", "application/json")
		}
		w.WriteHeader(status)
		_, _ = w.Write(payload)
		return
	}
}

// forwardToRoute forwards one already-built body to a resolved route,
// expanding accounts and failing over like gatewayForward.
func (s *Server) forwardToRoute(w http.ResponseWriter, r *http.Request, keyID string, route store.Route, path string, body []byte, contentType, accept string, extra map[string]string, started time.Time) {
	parts, err := s.Store.ExpandAccounts(route)
	if err != nil {
		s.failChat(w, "gateway", keyID, route.Model.ID, http.StatusInternalServerError, "server_error", "internal_error", err.Error(), started)
		return
	}
	for i, part := range parts {
		part.APIKey = providerCredential(part.Model.ProviderSlug, part.APIKey)
		last := i == len(parts)-1
		if !routeReady(part) {
			if last {
				s.failChat(w, "gateway", keyID, part.Model.ID, http.StatusNotFound, "invalid_request_error", "model_not_found", routeBlockedMessage(route.Model.ID, part), started)
				return
			}
			continue
		}
		status, payload, respContentType, sendErr := s.sendToRoute(r, part, path, body, contentType, accept, extra)
		if sendErr != nil {
			_ = s.addRouteLog(r, store.LogInput{
				Source: "gateway", RouterKeyID: keyID, ModelID: part.Model.ID,
				StatusCode: http.StatusBadGateway, LatencyMS: int(time.Since(started).Milliseconds()), ErrorMessage: sendErr.Error(),
			})
			if !last {
				continue
			}
			s.failChat(w, "gateway", keyID, part.Model.ID, http.StatusBadGateway, "server_error", "upstream_error", sendErr.Error(), started)
			return
		}
		message := ""
		if status >= 400 {
			message = upstreamErrorMessage(payload)
		}
		_ = s.addRouteLog(r, store.LogInput{
			Source: "gateway", RouterKeyID: keyID, ModelID: part.Model.ID,
			StatusCode: status, LatencyMS: int(time.Since(started).Milliseconds()), ErrorMessage: message,
		})
		if status >= 400 && !last {
			continue
		}
		if status < 400 {
			s.noteAccount(part)
		}
		if respContentType != "" {
			w.Header().Set("Content-Type", respContentType)
		} else {
			w.Header().Set("Content-Type", "application/json")
		}
		w.WriteHeader(status)
		_, _ = w.Write(payload)
		return
	}
}

func (s *Server) sendToRoute(r *http.Request, route store.Route, path string, body []byte, contentType, accept string, extra map[string]string) (int, []byte, string, error) {
	header := http.Header{}
	wire := catalog.For(route.Model.ProviderSlug)
	switch wire.Auth {
	case "x-api-key":
		header.Set("x-api-key", route.APIKey)
	case "cookie":
		openai.ApplyCredential(header, route.APIKey, true)
	default:
		openai.ApplyCredential(header, route.APIKey, catalog.UsesSessionCookie(route.Model.ProviderSlug))
	}
	for key, value := range wire.Headers {
		header.Set(key, value)
	}
	for key, value := range route.CustomHeaders {
		header.Set(key, value)
	}
	for key, value := range extra {
		header.Set(key, value)
	}
	if contentType != "" {
		header.Set("Content-Type", contentType)
	} else {
		header.Set("Content-Type", "application/json")
	}
	header.Set("Accept", accept)
	endpoint := catalog.ChatURL(route.BaseURL, path)
	resp, err := s.OpenAI.Send(r.Context(), http.MethodPost, endpoint, body, header)
	if err != nil {
		return 0, nil, "", err
	}
	defer resp.Body.Close()
	s.noteQuota(route, resp.StatusCode, resp.Header)
	payload, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return 0, nil, "", err
	}
	return resp.StatusCode, payload, resp.Header.Get("Content-Type"), nil
}

func parseMediaInput(contentType string, body []byte) mediaInput {
	in := mediaInput{fields: map[string]string{}}
	if strings.Contains(contentType, "multipart/") {
		_, params, err := mime.ParseMediaType(contentType)
		if err != nil {
			return in
		}
		reader := multipart.NewReader(bytes.NewReader(body), params["boundary"])
		for {
			part, err := reader.NextPart()
			if err != nil {
				return in
			}
			name := part.FormName()
			if name == "image" || name == "image[]" || name == "mask" {
				if name != "mask" {
					in.hasImage = true
				}
				_, _ = io.Copy(io.Discard, io.LimitReader(part, 32<<20))
				continue
			}
			raw, _ := io.ReadAll(io.LimitReader(part, 64<<10))
			in.fields[name] = string(raw)
			if (name == "image_url" || name == "image") && strings.TrimSpace(string(raw)) != "" {
				in.hasImage = true
			}
		}
	}
	var payload map[string]any
	if json.Unmarshal(body, &payload) == nil {
		for key, value := range payload {
			if text, ok := value.(string); ok {
				in.fields[key] = text
			}
		}
		for _, key := range []string{"image", "image_url"} {
			if text, ok := payload[key].(string); ok && strings.TrimSpace(text) != "" {
				in.hasImage = true
			}
			if list, ok := payload[key].([]any); ok && len(list) > 0 {
				in.hasImage = true
			}
		}
	}
	return in
}

// rewriteModelField returns the body with its model field set to the upstream
// id, for both JSON and multipart bodies. Unparseable bodies pass through.
func rewriteModelField(contentType string, body []byte, upstreamID string) ([]byte, string) {
	if strings.Contains(contentType, "multipart/") {
		_, params, err := mime.ParseMediaType(contentType)
		if err != nil {
			return body, contentType
		}
		reader := multipart.NewReader(bytes.NewReader(body), params["boundary"])
		var buf bytes.Buffer
		writer := multipart.NewWriter(&buf)
		sawModel := false
		for {
			part, err := reader.NextPart()
			if err != nil {
				break
			}
			header := textproto.MIMEHeader{}
			for key, values := range part.Header {
				for _, value := range values {
					header.Add(key, value)
				}
			}
			out, err := writer.CreatePart(header)
			if err != nil {
				return body, contentType
			}
			if part.FormName() == "model" && part.FileName() == "" {
				sawModel = true
				_, _ = io.Copy(io.Discard, part)
				_, _ = io.WriteString(out, upstreamID)
				continue
			}
			if _, err := io.Copy(out, part); err != nil {
				return body, contentType
			}
		}
		if !sawModel {
			_ = writer.WriteField("model", upstreamID)
		}
		if writer.Close() != nil {
			return body, contentType
		}
		return buf.Bytes(), writer.FormDataContentType()
	}
	var payload map[string]any
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	if decoder.Decode(&payload) != nil {
		return body, contentType
	}
	payload["model"] = upstreamID
	next, err := json.Marshal(payload)
	if err != nil {
		return body, contentType
	}
	if contentType == "" {
		contentType = "application/json"
	}
	return next, contentType
}
