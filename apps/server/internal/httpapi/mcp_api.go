package httpapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"airoute/server/internal/assist"
	"airoute/server/internal/routeplan"
)

func (s *Server) mcp(w http.ResponseWriter, r *http.Request) {
	keyID, ok := s.authorizeScope(w, r, "mcp")
	if !ok {
		return
	}
	var body struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      any             `json:"id"`
		Method  string          `json:"method"`
		Params  json.RawMessage `json:"params"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, mcpError(nil, -32700, "parse error"))
		return
	}
	switch body.Method {
	case "initialize":
		writeJSON(w, http.StatusOK, mcpResult(body.ID, map[string]any{
			"protocolVersion": "2024-11-05",
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]string{"name": "wowrouter", "version": "1"},
		}))
	case "tools/list":
		writeJSON(w, http.StatusOK, mcpResult(body.ID, map[string]any{"tools": mcpTools()}))
	case "tools/call":
		s.mcpCall(w, r, keyID, body.ID, body.Params)
	case "notifications/initialized", "ping":
		writeJSON(w, http.StatusOK, mcpResult(body.ID, map[string]any{}))
	default:
		writeJSON(w, http.StatusOK, mcpError(body.ID, -32601, "method not found"))
	}
}

func (s *Server) mcpCall(w http.ResponseWriter, r *http.Request, keyID string, id any, params json.RawMessage) {
	var call struct {
		Name      string         `json:"name"`
		Arguments map[string]any `json:"arguments"`
	}
	_ = json.Unmarshal(params, &call)
	switch call.Name {
	case "list_models":
		items, err := s.Store.ListActiveModels()
		if err != nil {
			writeJSON(w, http.StatusOK, mcpError(id, -32000, err.Error()))
			return
		}
		names := make([]string, 0, len(items))
		for _, item := range items {
			names = append(names, item.ID)
		}
		writeJSON(w, http.StatusOK, mcpResult(id, mcpText(strings.Join(names, "\n"))))
	case "list_providers", "provider_status", "search_models", "usage_today", "list_combos", "quota", "health", "compression_preview", "list_skills", "estimate_cost", "list_endpoints", "routing_strategies":
		s.mcpLocal(w, r, id, call.Name, call.Arguments)
	case "complete_chat":
		if err := s.Store.CheckKeyScope(keyID, "chat"); err != nil {
			writeJSON(w, http.StatusOK, mcpError(id, -32001, err.Error()))
			return
		}
		model, _ := call.Arguments["model"].(string)
		if model == "" {
			model = "auto"
		}
		prompt, _ := call.Arguments["prompt"].(string)
		payload := map[string]any{"model": model, "messages": []any{map[string]any{"role": "user", "content": prompt}}}
		if messages, ok := call.Arguments["messages"]; ok {
			payload["messages"] = messages
		}
		raw, _ := json.Marshal(payload)
		rec := newCapture()
		req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, "/v1/chat/completions", bytes.NewReader(raw))
		if err != nil {
			writeJSON(w, http.StatusOK, mcpError(id, -32000, err.Error()))
			return
		}
		s.proxyChat(rec, req, "mcp", keyID)
		writeJSON(w, http.StatusOK, mcpResult(id, mcpText(rec.buf.String())))
	default:
		if s.mcpToolCall(w, r, keyID, id, call.Name, call.Arguments) {
			return
		}
		writeJSON(w, http.StatusOK, mcpError(id, -32602, "unknown tool"))
	}
}

func (s *Server) mcpLocal(w http.ResponseWriter, r *http.Request, id any, name string, args map[string]any) {
	text := ""
	var err error
	switch name {
	case "list_providers":
		items, e := s.Store.ListProviders()
		err = e
		lines := make([]string, 0, len(items))
		for _, item := range items {
			state := "off"
			if item.Enabled {
				state = "on"
			}
			lines = append(lines, item.Slug+" "+state+" "+item.Protocol)
		}
		text = strings.Join(lines, "\n")
	case "provider_status":
		slug, _ := args["slug"].(string)
		item, e := s.Store.GetProvider(slug)
		err = e
		if e == nil {
			text = fmt.Sprintf("%s %s enabled=%v %s", item.Slug, item.Protocol, item.Enabled, item.BaseURL)
		}
	case "search_models":
		query, _ := args["query"].(string)
		items, e := s.Store.RankedChatModels("balanced", query, 0, nil, 8)
		err = e
		names := make([]string, 0, len(items))
		for _, item := range items {
			names = append(names, item.ID)
		}
		text = strings.Join(names, "\n")
	case "usage_today":
		stats, e := s.Store.Today()
		err = e
		if e == nil {
			text = fmt.Sprintf("requests=%d errors=%d cost=%.4f", stats.Requests, stats.Errors, stats.CostUSD)
		}
	case "list_combos":
		items, e := s.Store.ListFallbacks()
		err = e
		lines := make([]string, 0, len(items))
		for _, item := range items {
			lines = append(lines, item.Name+" "+item.Strategy)
		}
		text = strings.Join(lines, "\n")
	case "quota":
		items, e := s.Store.ListQuotaSlots()
		err = e
		lines := make([]string, 0, len(items))
		for _, item := range items {
			lines = append(lines, item.Slot)
		}
		text = strings.Join(lines, "\n")
	case "health":
		text = "wowrouter ok"
	case "compression_preview":
		mode, _ := args["mode"].(string)
		if mode == "" {
			mode = "headroom"
		}
		body, _ := args["text"].(string)
		out, status, e := s.compressor().RewriteE(r.Context(), body, mode, 0)
		err = e
		if e == nil {
			text = out + "\n[backend: " + status.Backend + "] " + status.Detail
		}
	case "list_skills":
		items, e := s.Store.ListSkills()
		err = e
		lines := make([]string, 0, len(items))
		for _, item := range items {
			lines = append(lines, item.Name)
		}
		text = strings.Join(lines, "\n")
	case "estimate_cost":
		body, _ := args["text"].(string)
		text = fmt.Sprintf("about %d tokens", len([]rune(body))/4)
	case "list_endpoints":
		text = "POST /v1/chat/completions\nPOST /v1/embeddings\nPOST /v1/audio/transcriptions\nPOST /v1/audio/speech\nPOST /v1/rerank\nPOST /v1/messages\nPOST /mcp\nPOST /a2a"
	case "routing_strategies":
		text = strings.Join([]string{
			routeplan.StrategyPriority, routeplan.StrategyRoundRobin, routeplan.StrategyWeighted,
			routeplan.StrategyCost, routeplan.StrategyCostOptimized, routeplan.StrategyLeastUsed,
			routeplan.StrategyFillFirst, routeplan.StrategyHeadroom, routeplan.StrategyResetWindow,
			routeplan.StrategyResetAware, routeplan.StrategyExpiryFirst, routeplan.StrategyQuotaWeighted,
			routeplan.StrategyQuotaShare, routeplan.StrategyP2C, routeplan.StrategyRandom,
			routeplan.StrategyStrictRandom, routeplan.StrategyContext, routeplan.StrategyContextRelay,
			routeplan.StrategyCache, routeplan.StrategyLKGP, routeplan.StrategyLatency,
			routeplan.StrategyFusion, routeplan.StrategyPipeline, routeplan.StrategyJev, routeplan.StrategyJudge,
		}, "\n")
	}
	if err != nil {
		writeJSON(w, http.StatusOK, mcpError(id, -32000, err.Error()))
		return
	}
	writeJSON(w, http.StatusOK, mcpResult(id, mcpText(text)))
}

func (s *Server) agentCard(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"name":               "WowRouter",
		"description":        "Local router for chat models already turned on in the panel.",
		"url":                "http://" + s.Addr + "/a2a",
		"version":            "1",
		"capabilities":       map[string]any{"streaming": false},
		"defaultInputModes":  []string{"text"},
		"defaultOutputModes": []string{"text"},
		"skills":             a2aSkills(),
	})
}

func (s *Server) a2a(w http.ResponseWriter, r *http.Request) {
	keyID, ok := s.authorizeScope(w, r, "mcp")
	if !ok {
		return
	}
	var body struct {
		Method string `json:"method"`
		Params struct {
			Message struct {
				Parts []struct {
					Text string `json:"text"`
				} `json:"parts"`
			} `json:"message"`
		} `json:"params"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeOpenAIError(w, http.StatusBadRequest, "invalid JSON body", "invalid_request_error", "invalid_body")
		return
	}
	switch body.Method {
	case "list_models", "health", "compress", "estimate_cost", "search_models":
		text := ""
		if len(body.Params.Message.Parts) > 0 {
			text = body.Params.Message.Parts[0].Text
		}
		writeJSON(w, http.StatusOK, map[string]any{"message": map[string]any{"role": "agent", "parts": []any{map[string]string{"text": s.a2aSkill(body.Method, text)}}}})
		return
	}
	if err := s.Store.CheckKeyScope(keyID, "chat"); err != nil {
		writeOpenAIError(w, http.StatusForbidden, err.Error(), "permission_error", "scope_not_allowed")
		return
	}
	var text strings.Builder
	for _, part := range body.Params.Message.Parts {
		text.WriteString(part.Text)
	}
	raw, _ := json.Marshal(map[string]any{
		"model":    "auto",
		"messages": []any{map[string]any{"role": "user", "content": text.String()}},
	})
	rec := newCapture()
	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, "/v1/chat/completions", bytes.NewReader(raw))
	if err != nil {
		writeOpenAIError(w, http.StatusInternalServerError, err.Error(), "server_error", "internal_error")
		return
	}
	s.proxyChat(rec, req, "a2a", keyID)
	writeJSON(w, http.StatusOK, map[string]any{
		"message": map[string]any{
			"role":  "agent",
			"parts": []any{map[string]string{"text": assistantText(rec.buf.Bytes())}},
		},
	})
}

func a2aSkills() []map[string]string {
	return []map[string]string{
		{"id": "complete_chat", "name": "Complete chat", "description": "Send a prompt through a WowRouter model such as auto."},
		{"id": "list_models", "name": "List models", "description": "List model ids that are turned on."},
		{"id": "health", "name": "Health", "description": "Report that the local router is up."},
		{"id": "compress", "name": "Compress", "description": "Preview local headroom compression. Nothing is uploaded."},
		{"id": "estimate_cost", "name": "Estimate cost", "description": "Estimate catalog cost from text length. This is not a bill."},
		{"id": "search_models", "name": "Search models", "description": "Search ready chat models."},
	}
}

func (s *Server) a2aSkill(method, text string) string {
	switch method {
	case "list_models":
		items, err := s.Store.ListActiveModels()
		if err != nil {
			return err.Error()
		}
		names := make([]string, 0, len(items))
		for _, item := range items {
			names = append(names, item.ID)
		}
		return strings.Join(names, "\n")
	case "health":
		return "wowrouter ok"
	case "compress":
		return assist.Rewrite(text, "headroom")
	case "estimate_cost":
		return fmt.Sprintf("about %d tokens at catalog rates; cost depends on the model you call", len([]rune(text))/4)
	case "search_models":
		items, err := s.Store.RankedChatModels("balanced", text, 0, nil, 8)
		if err != nil {
			return err.Error()
		}
		names := make([]string, 0, len(items))
		for _, item := range items {
			names = append(names, item.ID)
		}
		return strings.Join(names, "\n")
	default:
		return ""
	}
}

func mcpTools() []map[string]any {
	tools := []map[string]any{
		{"name": "list_models", "description": "List model ids that are turned on.", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{}}},
		{"name": "list_providers", "description": "List catalog providers and whether each one is enabled.", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{}}},
		{"name": "provider_status", "description": "Show one provider's base URL, protocol, and enabled flag.", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"slug": map[string]string{"type": "string"}}}},
		{"name": "search_models", "description": "Search ready chat models.", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"query": map[string]string{"type": "string"}}}},
		{"name": "usage_today", "description": "Today's local request count and cost.", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{}}},
		{"name": "list_combos", "description": "List saved routing combos.", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{}}},
		{"name": "quota", "description": "List saved rate-limit slots.", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{}}},
		{"name": "health", "description": "Local process check.", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{}}},
		{"name": "compression_preview", "description": "Preview a local compression mode.", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"text": map[string]string{"type": "string"}, "mode": map[string]string{"type": "string"}}}},
		{"name": "list_skills", "description": "List saved instruction skills.", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{}}},
		{"name": "estimate_cost", "description": "Rough token estimate. Not a bill.", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"text": map[string]string{"type": "string"}}}},
		{"name": "list_endpoints", "description": "List local API routes.", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{}}},
		{"name": "routing_strategies", "description": "List combo strategies the router can run.", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{}}},
		{"name": "complete_chat", "description": "Run one chat completion through the router.", "inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"model":  map[string]string{"type": "string"},
				"prompt": map[string]string{"type": "string"},
			},
		}},
	}
	return append(tools, extraMCPTools()...)
}

func mcpResult(id, result any) map[string]any {
	return map[string]any{"jsonrpc": "2.0", "id": id, "result": result}
}

func mcpError(id any, code int, message string) map[string]any {
	return map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": code, "message": message}}
}

func mcpText(text string) map[string]any {
	return map[string]any{"content": []any{map[string]any{"type": "text", "text": text}}}
}
