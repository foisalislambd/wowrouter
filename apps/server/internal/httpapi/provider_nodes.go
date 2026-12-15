package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"airoute/server/internal/catalog"
	"airoute/server/internal/provider/adapt"
	"airoute/server/internal/provider/openai"
	"airoute/server/internal/store"
)

// Custom provider nodes: user-added OpenAI- and Anthropic-compatible
// endpoints. These routes sit under /api/, so the panel model in
// panel_auth.go applies unchanged: state-changing requests only from a
// loopback Host/Origin, and a panel session when a panel password is set.
// The saved key is never returned; responses carry hasApiKey/apiKeyHint.

type providerNodeBody struct {
	Name     *string   `json:"name"`
	Slug     *string   `json:"slug"`
	Protocol *string   `json:"protocol"`
	BaseURL  *string   `json:"baseUrl"`
	APIKey   *string   `json:"apiKey"`
	Models   *[]string `json:"models"`
	Enabled  *bool     `json:"enabled"`
}

func (body providerNodeBody) input() store.ProviderNodeInput {
	return store.ProviderNodeInput{
		Name: body.Name, Slug: body.Slug, Protocol: body.Protocol,
		BaseURL: body.BaseURL, APIKey: body.APIKey, Models: body.Models,
		Enabled: body.Enabled,
	}
}

func writeNodeError(w http.ResponseWriter, err error) {
	if errors.Is(err, store.ErrNotFound) {
		writeAPIError(w, http.StatusNotFound, "custom provider not found")
		return
	}
	writeAPIError(w, http.StatusBadRequest, err.Error())
}

func (s *Server) listProviderNodes(w http.ResponseWriter, _ *http.Request) {
	nodes, err := s.Store.ListProviderNodes()
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"nodes": nodes})
}

func (s *Server) createProviderNode(w http.ResponseWriter, r *http.Request) {
	var body providerNodeBody
	if err := readJSON(r, &body); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	node, err := s.Store.CreateProviderNode(body.input())
	if err != nil {
		writeNodeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, node)
}

func (s *Server) getProviderNode(w http.ResponseWriter, r *http.Request) {
	node, err := s.Store.GetProviderNode(r.PathValue("id"))
	if err != nil {
		writeNodeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, node)
}

func (s *Server) updateProviderNode(w http.ResponseWriter, r *http.Request) {
	var body providerNodeBody
	if err := readJSON(r, &body); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	node, err := s.Store.UpdateProviderNode(r.PathValue("id"), body.input())
	if err != nil {
		writeNodeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, node)
}

func (s *Server) deleteProviderNode(w http.ResponseWriter, r *http.Request) {
	if err := s.Store.DeleteProviderNode(r.PathValue("id")); err != nil {
		writeNodeError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// providerKeyOptional reports whether a provider may be called with no
// key: a catalog key-optional provider, or a custom node (local servers
// often need no key).
func (s *Server) providerKeyOptional(slug string) bool {
	if def, ok := catalog.BySlug(slug); ok && def.KeyOptional {
		return true
	}
	provider, err := s.Store.GetProvider(slug)
	return err == nil && provider.KeyOptional
}

// nodeCatalogProtocol mirrors the store mapping for the model-list call.
func nodeCatalogProtocol(protocol string) string {
	if protocol == store.NodeProtocolAnthropic {
		return catalog.ProtocolAnthropic
	}
	return catalog.ProtocolOpenAIChat
}

// discoverProviderNodeModels reads the upstream model list (OpenAI
// GET {base}/models, Anthropic GET {base}/v1/models) and merges the ids
// into the node's saved list.
func (s *Server) discoverProviderNodeModels(w http.ResponseWriter, r *http.Request) {
	node, apiKey, err := s.Store.ProviderNodeSecret(r.PathValue("id"))
	if err != nil {
		writeNodeError(w, err)
		return
	}
	endpoint, header, err := modelListCall(nodeCatalogProtocol(node.Protocol), node.BaseURL, apiKey, false)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	started := time.Now()
	listed, err := s.collectModelIDs(ctx, endpoint, header)
	if err != nil {
		writeAPIError(w, http.StatusBadGateway, err.Error())
		return
	}
	if len(listed) == 0 {
		writeAPIError(w, http.StatusBadGateway, "the provider returned no models")
		return
	}
	discovered := make([]string, 0, len(listed))
	for _, item := range listed {
		discovered = append(discovered, item.ID)
	}
	saved, err := s.Store.MergeProviderNodeModels(node.ID, discovered)
	if err != nil {
		writeNodeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"node":       saved,
		"discovered": discovered,
		"models":     len(saved.Models),
		"latencyMs":  time.Since(started).Milliseconds(),
	})
}

// testProviderNode sends a short chat ping to the node's first (or the
// requested) model and shows the reply. A node with no models yet is
// tested by listing the upstream models instead.
func (s *Server) testProviderNode(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Model  *string `json:"model"`
		Prompt *string `json:"prompt"`
	}
	if err := readJSON(r, &body); err != nil && !errors.Is(err, io.EOF) {
		writeAPIError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	node, apiKey, err := s.Store.ProviderNodeSecret(r.PathValue("id"))
	if err != nil {
		writeNodeError(w, err)
		return
	}
	model := ""
	if body.Model != nil {
		model = strings.TrimSpace(*body.Model)
	}
	if model == "" && len(node.Models) > 0 {
		model = node.Models[0]
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	started := time.Now()
	if model == "" {
		endpoint, header, err := modelListCall(nodeCatalogProtocol(node.Protocol), node.BaseURL, apiKey, false)
		if err != nil {
			writeAPIError(w, http.StatusBadRequest, err.Error())
			return
		}
		listed, err := s.collectModelIDs(ctx, endpoint, header)
		if err != nil {
			writeAPIError(w, http.StatusBadGateway, err.Error())
			return
		}
		ids := make([]string, 0, len(listed))
		for _, item := range listed {
			ids = append(ids, item.ID)
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok": true, "latencyMs": time.Since(started).Milliseconds(),
			"upstreamModels": len(ids), "models": ids,
		})
		return
	}
	prompt := "Reply with ok"
	if body.Prompt != nil && strings.TrimSpace(*body.Prompt) != "" {
		prompt = strings.TrimSpace(*body.Prompt)
	}
	endpoint, payload, header := nodeChatCall(node, apiKey, model, prompt)
	resp, err := s.OpenAI.Send(ctx, http.MethodPost, endpoint, payload, header)
	if err != nil {
		writeAPIError(w, http.StatusBadGateway, err.Error())
		return
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		writeAPIError(w, http.StatusBadGateway, err.Error())
		return
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		message := upstreamErrorMessage(raw)
		if message == "" {
			message = resp.Status
		}
		writeAPIError(w, http.StatusBadGateway, "provider returned "+resp.Status+": "+message)
		return
	}
	reply := nodeReplyText(node.Protocol, raw)
	if len(reply) > 500 {
		reply = reply[:500]
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "latencyMs": time.Since(started).Milliseconds(),
		"model": model, "reply": reply,
	})
}

func nodeChatCall(node store.ProviderNode, apiKey, model, prompt string) (string, []byte, http.Header) {
	header := http.Header{}
	header.Set("Content-Type", "application/json")
	header.Set("Accept", "application/json")
	messages := []map[string]string{{"role": "user", "content": prompt}}
	if node.Protocol == store.NodeProtocolAnthropic {
		header.Set("anthropic-version", "2023-06-01")
		if apiKey != "" {
			header.Set("x-api-key", apiKey)
			header.Set("Authorization", "Bearer "+apiKey)
		}
		payload, _ := json.Marshal(map[string]any{
			"model": model, "max_tokens": 32, "messages": messages,
		})
		return adapt.AnthropicURL(node.BaseURL), payload, header
	}
	openai.ApplyCredential(header, apiKey, false)
	payload, _ := json.Marshal(map[string]any{
		"model": model, "max_tokens": 32, "stream": false, "messages": messages,
	})
	return catalog.ChatURL(node.BaseURL, "/chat/completions"), payload, header
}

func nodeReplyText(protocol string, payload []byte) string {
	if protocol == store.NodeProtocolAnthropic {
		text, _, _ := adapt.TextFromAnthropic(payload)
		return strings.TrimSpace(text)
	}
	var parsed struct {
		Choices []struct {
			Message struct {
				Content json.RawMessage `json:"content"`
			} `json:"message"`
			Text string `json:"text"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(payload, &parsed); err != nil || len(parsed.Choices) == 0 {
		return ""
	}
	choice := parsed.Choices[0]
	var text string
	if err := json.Unmarshal(choice.Message.Content, &text); err == nil && text != "" {
		return strings.TrimSpace(text)
	}
	var parts []struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(choice.Message.Content, &parts); err == nil {
		var b strings.Builder
		for _, part := range parts {
			b.WriteString(part.Text)
		}
		if b.Len() > 0 {
			return strings.TrimSpace(b.String())
		}
	}
	return strings.TrimSpace(choice.Text)
}
