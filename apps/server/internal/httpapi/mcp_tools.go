package httpapi

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"airoute/server/internal/assist"
	"airoute/server/internal/store"
)

// Expanded MCP tools mirroring OmniRoute's MCP breadth: provider CRUD, key
// management, combo/strategy management, activity search/export, webhooks,
// cache, quota, settings, compression, and health. Read tools need the same
// router key as every MCP call. Mutating tools also need a panel password,
// a signed-in session, and a localhost Host/Origin, same as the panel API.

var mcpMutatingTools = map[string]bool{
	"update_provider": true, "enable_provider": true, "disable_provider": true,
	"set_model_active": true, "create_key": true, "delete_key": true,
	"create_combo": true, "update_combo": true, "delete_combo": true,
	"set_combo_strategy": true, "clear_activity": true,
	"create_webhook": true, "delete_webhook": true, "test_webhook": true,
	"clear_cache": true, "update_settings": true, "update_guards": true,
	"compression_configure": true, "set_compression_engine": true,
	"download_compression_model": true,
	// test_provider spends saved provider credential quota upstream.
	"test_provider": true,
}

func mcpToolSchema(properties map[string]any) map[string]any {
	if properties == nil {
		properties = map[string]any{}
	}
	return map[string]any{"type": "object", "properties": properties}
}

func mcpStringProp() map[string]string { return map[string]string{"type": "string"} }

func extraMCPTools() []map[string]any {
	str := mcpStringProp
	tool := func(name, description string, properties map[string]any) map[string]any {
		return map[string]any{"name": name, "description": description, "inputSchema": mcpToolSchema(properties)}
	}
	tools := []map[string]any{
		tool("get_provider", "Show one provider in full (no secrets).", map[string]any{"slug": str()}),
		tool("update_provider", "Update a provider's baseUrl, apiKey, enabled flag, or account strategy.", map[string]any{"slug": str(), "baseUrl": str(), "apiKey": str(), "enabled": map[string]string{"type": "boolean"}, "accountStrategy": str()}),
		tool("enable_provider", "Turn a provider on.", map[string]any{"slug": str()}),
		tool("disable_provider", "Turn a provider off.", map[string]any{"slug": str()}),
		tool("test_provider", "Send the provider test request with its saved key.", map[string]any{"slug": str()}),
		tool("list_provider_models", "List one provider's models.", map[string]any{"slug": str()}),
		tool("set_model_active", "Turn one provider model on or off.", map[string]any{"slug": str(), "model": str(), "active": map[string]string{"type": "boolean"}}),
		tool("list_keys", "List router keys (prefixes only, never secrets).", nil),
		tool("create_key", "Create a router key with optional scopes, model/provider allow-lists, RPM/TPM limits, expiry, or a templateId. The secret is returned once.", map[string]any{"name": str(), "monthlyBudgetUsd": map[string]string{"type": "number"}, "scopes": map[string]any{"type": "array", "items": str()}, "allowedModels": map[string]any{"type": "array", "items": str()}, "allowedProviders": map[string]any{"type": "array", "items": str()}, "rpmLimit": map[string]string{"type": "integer"}, "tpmLimit": map[string]string{"type": "integer"}, "expiresAt": str(), "templateId": str()}),
		tool("delete_key", "Delete a router key by id.", map[string]any{"id": str()}),
		tool("get_combo", "Show one saved combo by id or name.", map[string]any{"id": str(), "name": str()}),
		tool("create_combo", "Create a routing combo from model ids and a strategy (incl. fusion, pipeline, jev).", map[string]any{"name": str(), "models": map[string]any{"type": "array", "items": str()}, "strategy": str(), "weights": map[string]any{"type": "array", "items": map[string]string{"type": "integer"}}}),
		tool("update_combo", "Replace a combo's models, strategy, or weights.", map[string]any{"name": str(), "models": map[string]any{"type": "array", "items": str()}, "strategy": str(), "weights": map[string]any{"type": "array", "items": map[string]string{"type": "integer"}}}),
		tool("delete_combo", "Delete a combo by id.", map[string]any{"id": str()}),
		tool("set_combo_strategy", "Set a combo's routing strategy (priority, fusion, pipeline, jev, ...).", map[string]any{"name": str(), "strategy": str()}),
		tool("search_activity", "Search request activity by text and status.", map[string]any{"query": str(), "status": str(), "limit": map[string]string{"type": "integer"}, "offset": map[string]string{"type": "integer"}}),
		tool("get_activity", "Show one activity entry by id.", map[string]any{"id": map[string]string{"type": "integer"}}),
		tool("export_activity", "Export recent activity as CSV text.", map[string]any{"limit": map[string]string{"type": "integer"}}),
		tool("clear_activity", "Delete all activity entries.", nil),
		tool("list_webhooks", "List webhooks (secret hints only).", nil),
		tool("create_webhook", "Add a webhook URL with an optional signing secret.", map[string]any{"url": str(), "secret": str()}),
		tool("delete_webhook", "Delete a webhook by id.", map[string]any{"id": str()}),
		tool("test_webhook", "Send a test payload to one webhook.", map[string]any{"id": str()}),
		tool("cache_stats", "Response-cache entry count, enabled flag, and TTL.", nil),
		tool("clear_cache", "Flush the response cache.", nil),
		tool("check_quota", "Quota slots with remaining, limit, and reset times.", nil),
		tool("cost_report", "Usage and cost by model, plus today's totals.", nil),
		tool("get_settings", "Panel settings: features, guards, log count, address.", nil),
		tool("update_settings", "Save helper features: compression mode, cache, cacheTtl, memory.", map[string]any{"compression": str(), "cache": map[string]string{"type": "boolean"}, "cacheTtl": map[string]string{"type": "integer"}, "memory": map[string]string{"type": "boolean"}}),
		tool("get_guards", "Guard settings (chaos, rpm, upstream proxy).", nil),
		tool("update_guards", "Save guard settings.", map[string]any{"chaos": map[string]string{"type": "boolean"}, "chaosFailPercent": map[string]string{"type": "integer"}, "chaosDelayMs": map[string]string{"type": "integer"}, "rpm": map[string]string{"type": "integer"}, "upstreamProxy": str()}),
		tool("compression_status", "Every compression mode with readiness, backend, and download progress.", nil),
		tool("compression_configure", "Set the active compression mode.", map[string]any{"mode": str()}),
		tool("set_compression_engine", "Alias of compression_configure.", map[string]any{"mode": str()}),
		tool("download_compression_model", "Start the on-demand LLMLingua weight download; poll compression_status for progress.", map[string]any{"mode": str()}),
		tool("health_detail", "Process health: uptime, providers, models, keys, logs.", nil),
		tool("db_health", "Database health: log count and overview counts.", nil),
	}
	return append(tools, mcpParityTools()...)
}

func mcpArgString(args map[string]any, name string) string {
	value, _ := args[name].(string)
	return strings.TrimSpace(value)
}

func mcpArgInt(args map[string]any, name string, fallback int) int {
	if value, ok := args[name].(float64); ok {
		return int(value)
	}
	return fallback
}

func mcpArgStrings(args map[string]any, name string) []string {
	raw, _ := args[name].([]any)
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		if text, ok := item.(string); ok && strings.TrimSpace(text) != "" {
			out = append(out, strings.TrimSpace(text))
		}
	}
	if text := mcpArgString(args, name); text != "" && len(out) == 0 {
		for _, part := range strings.Split(text, ",") {
			if part = strings.TrimSpace(part); part != "" {
				out = append(out, part)
			}
		}
	}
	return out
}

func mcpJSONText(value any) string {
	raw, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return fmt.Sprint(value)
	}
	return string(raw)
}

// mcpToolCall runs one expanded tool. It reports handled=false for names the
// original dispatcher owns.
func (s *Server) mcpToolCall(w http.ResponseWriter, r *http.Request, keyID string, id any, name string, args map[string]any) bool {
	known := false
	for _, tool := range extraMCPTools() {
		if tool["name"] == name {
			known = true
			break
		}
	}
	if !known {
		return false
	}
	if args == nil {
		args = map[string]any{}
	}
	if mcpMutatingTools[name] || mcpParityMutating[name] {
		if !loopbackMutation(r) {
			writeJSON(w, http.StatusOK, mcpError(id, -32001, "mutating MCP tools are only accepted from localhost"))
			return true
		}
		locked, err := s.Store.PanelAuthEnabled()
		if err != nil {
			writeJSON(w, http.StatusOK, mcpError(id, -32000, err.Error()))
			return true
		}
		if !locked {
			writeJSON(w, http.StatusOK, mcpError(id, -32001, "set a panel password and sign in before using mutating MCP tools"))
			return true
		}
		// A valid session is not enough: viewer/operator sessions must
		// not drive admin-equivalent MCP mutations (create_key etc.).
		_, role, ok, err := s.currentIdentity(r)
		if err != nil || !ok || role != store.RoleAdmin {
			writeJSON(w, http.StatusOK, mcpError(id, -32001, "mutating MCP tools need an admin panel sign-in; send the admin session cookie"))
			return true
		}
	}
	text, handled, err := s.runMCPParityTool(r, keyID, name, args)
	if !handled {
		text, err = s.runMCPTool(r, name, args)
	}
	if err != nil {
		writeJSON(w, http.StatusOK, mcpError(id, -32000, err.Error()))
		return true
	}
	writeJSON(w, http.StatusOK, mcpResult(id, mcpText(text)))
	return true
}

func (s *Server) runMCPTool(r *http.Request, name string, args map[string]any) (string, error) {
	switch name {
	case "get_provider":
		item, err := s.Store.GetProvider(mcpArgString(args, "slug"))
		if err == nil && len(item.CustomHeaders) > 0 {
			// Custom headers can carry credentials; MCP read tools are
			// available to any mcp-scope router key.
			masked := map[string]string{}
			for name := range item.CustomHeaders {
				masked[name] = "REDACTED"
			}
			item.CustomHeaders = masked
		}
		return mcpJSONText(item), err
	case "update_provider", "enable_provider", "disable_provider":
		slug := mcpArgString(args, "slug")
		update := store.ProviderUpdate{}
		if name == "enable_provider" || name == "disable_provider" {
			enabled := name == "enable_provider"
			update.Enabled = &enabled
		}
		if value, ok := args["enabled"].(bool); ok {
			update.Enabled = &value
		}
		if value := mcpArgString(args, "baseUrl"); value != "" {
			update.BaseURL = &value
		}
		if value, ok := args["apiKey"].(string); ok {
			update.APIKey = &value
		}
		if value := mcpArgString(args, "accountStrategy"); value != "" {
			update.AccountStrategy = &value
		}
		item, err := s.Store.UpdateProvider(slug, update)
		return mcpJSONText(item), err
	case "test_provider":
		slug := mcpArgString(args, "slug")
		req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, "/api/providers/"+slug+"/test", bytes.NewReader([]byte("{}")))
		if err != nil {
			return "", err
		}
		req.SetPathValue("slug", slug)
		rec := &captureWriter{header: http.Header{}}
		s.testProvider(rec, req)
		if rec.status >= 400 {
			return "", fmt.Errorf("provider test failed (HTTP %d): %s", rec.status, clip(rec.body.String(), 300))
		}
		return rec.body.String(), nil
	case "list_provider_models":
		items, err := s.Store.ListModels(mcpArgString(args, "slug"))
		return mcpJSONText(map[string]any{"models": items}), err
	case "set_model_active":
		active, _ := args["active"].(bool)
		item, err := s.Store.SetModelActive(mcpArgString(args, "slug"), mcpArgString(args, "model"), active)
		return mcpJSONText(item), err
	case "list_keys":
		items, err := s.Store.ListRouterKeys()
		return mcpJSONText(map[string]any{"keys": items}), err
	case "create_key":
		var budget *float64
		if value, ok := args["monthlyBudgetUsd"].(float64); ok {
			budget = &value
		}
		policy := store.KeyPolicy{MonthlyBudgetUSD: budget, Scopes: mcpArgStrings(args, "scopes"),
			AllowedModels: mcpArgStrings(args, "allowedModels"), AllowedProviders: mcpArgStrings(args, "allowedProviders")}
		if value, ok := args["rpmLimit"].(float64); ok {
			v := int(value)
			policy.RPMLimit = &v
		}
		if value, ok := args["tpmLimit"].(float64); ok {
			v := int(value)
			policy.TPMLimit = &v
		}
		if value := mcpArgString(args, "expiresAt"); value != "" {
			policy.ExpiresAt = &value
		}
		created, err := s.Store.CreateRouterKeyWithPolicy(mcpArgString(args, "name"), policy, mcpArgString(args, "templateId"))
		return mcpJSONText(created), err
	case "delete_key":
		if err := s.Store.DeleteRouterKey(mcpArgString(args, "id")); err != nil {
			return "", err
		}
		return "deleted", nil
	case "get_combo":
		items, err := s.Store.ListFallbacks()
		if err != nil {
			return "", err
		}
		for _, item := range items {
			if item.ID == mcpArgString(args, "id") || item.Name == mcpArgString(args, "name") {
				return mcpJSONText(item), nil
			}
		}
		return "", fmt.Errorf("combo not found")
	case "create_combo", "update_combo":
		var weights []int
		for _, item := range mcpArgStrings(args, "weights") {
			if n, err := strconv.Atoi(item); err == nil {
				weights = append(weights, n)
			}
		}
		if raw, ok := args["weights"].([]any); ok {
			weights = nil
			for _, item := range raw {
				if value, ok := item.(float64); ok {
					weights = append(weights, int(value))
				}
			}
		}
		item, err := s.Store.SaveFallbackPlan(mcpArgString(args, "name"), mcpArgStrings(args, "models"), mcpArgString(args, "strategy"), weights)
		return mcpJSONText(item), err
	case "delete_combo":
		if err := s.Store.DeleteFallback(mcpArgString(args, "id")); err != nil {
			return "", err
		}
		return "deleted", nil
	case "set_combo_strategy":
		items, err := s.Store.ListFallbacks()
		if err != nil {
			return "", err
		}
		for _, item := range items {
			if item.Name == mcpArgString(args, "name") || item.ID == mcpArgString(args, "id") {
				saved, err := s.Store.SaveFallbackPlan(item.Name, item.Models, mcpArgString(args, "strategy"), item.Weights)
				return mcpJSONText(saved), err
			}
		}
		return "", fmt.Errorf("combo not found")
	case "search_activity":
		items, total, err := s.Store.SearchLogs(mcpArgString(args, "query"), mcpArgString(args, "status"), mcpArgInt(args, "limit", 50), mcpArgInt(args, "offset", 0))
		for i := range items {
			items[i].RequestJSON = "" // prompts belong to their caller
			items[i].ErrorMessage = scrubSecrets(items[i].ErrorMessage)
		}
		return mcpJSONText(map[string]any{"logs": items, "total": total}), err
	case "get_activity":
		item, err := s.Store.GetLog(int64(mcpArgInt(args, "id", 0)))
		item.RequestJSON = ""
		item.ErrorMessage = scrubSecrets(item.ErrorMessage)
		item.RouteNote = scrubSecrets(item.RouteNote)
		return mcpJSONText(item), err
	case "export_activity":
		items, _, err := s.Store.SearchLogs("", "", mcpArgInt(args, "limit", 500), 0)
		if err != nil {
			return "", err
		}
		var buf bytes.Buffer
		writer := csv.NewWriter(&buf)
		_ = writer.Write([]string{"id", "createdAt", "source", "modelId", "status", "latencyMs", "promptTokens", "completionTokens", "error"})
		for _, item := range items {
			_ = writer.Write([]string{
				strconv.FormatInt(item.ID, 10), item.CreatedAt, item.Source, item.ModelID,
				strconv.Itoa(item.StatusCode), strconv.Itoa(item.LatencyMS),
				strconv.Itoa(item.PromptTokens), strconv.Itoa(item.CompletionTokens), item.ErrorMessage,
			})
		}
		writer.Flush()
		return buf.String(), nil
	case "clear_activity":
		if err := s.Store.ClearLogs(); err != nil {
			return "", err
		}
		return "cleared", nil
	case "list_webhooks":
		items, err := s.Store.ListWebhooks()
		return mcpJSONText(map[string]any{"webhooks": items}), err
	case "create_webhook":
		item, err := s.Store.AddWebhook(mcpArgString(args, "url"), mcpArgString(args, "secret"))
		return mcpJSONText(item), err
	case "delete_webhook":
		if err := s.Store.DeleteWebhook(mcpArgString(args, "id")); err != nil {
			return "", err
		}
		return "deleted", nil
	case "test_webhook":
		return s.testWebhook(mcpArgString(args, "id"))
	case "cache_stats":
		stats, err := s.Store.CacheStats(time.Now())
		if err != nil {
			return "", err
		}
		features, _ := s.Store.Features()
		return mcpJSONText(map[string]any{"entries": stats.Entries, "oldest": stats.Oldest, "enabled": features.Cache, "ttl": features.CacheTTL}), nil
	case "clear_cache":
		if err := s.Store.ClearCache(); err != nil {
			return "", err
		}
		s.noteConsole("response cache cleared")
		return "cleared", nil
	case "check_quota":
		items, err := s.Store.ListQuotaSlots()
		return mcpJSONText(map[string]any{"slots": items}), err
	case "cost_report":
		rows, err := s.Store.Usage()
		if err != nil {
			return "", err
		}
		today, _ := s.Store.Today()
		var total float64
		for _, row := range rows {
			total += row.CostUSD
		}
		return mcpJSONText(map[string]any{"totalUsd": total, "byModel": rows, "today": today}), nil
	case "get_settings":
		features, err := s.Store.Features()
		if err != nil {
			return "", err
		}
		guards, _ := s.Store.Guards()
		guards.UpstreamProxy = scrubURLForDisplay(guards.UpstreamProxy)
		logs, _ := s.Store.CountLogs()
		return mcpJSONText(map[string]any{"features": features, "guards": guards, "logCount": logs, "address": s.Addr}), nil
	case "update_settings":
		current, err := s.Store.Features()
		if err != nil {
			return "", err
		}
		if value := mcpArgString(args, "compression"); value != "" {
			current.Compression = value
		}
		if value, ok := args["cache"].(bool); ok {
			current.Cache = value
		}
		if value := mcpArgInt(args, "cacheTtl", 0); value > 0 {
			current.CacheTTL = value
		}
		if value, ok := args["memory"].(bool); ok {
			current.Memory = value
		}
		saved, err := s.Store.SaveFeatures(current)
		return mcpJSONText(saved), err
	case "get_guards":
		guards, err := s.Store.Guards()
		guards.UpstreamProxy = scrubURLForDisplay(guards.UpstreamProxy)
		return mcpJSONText(guards), err
	case "update_guards":
		current, err := s.Store.Guards()
		if err != nil {
			return "", err
		}
		if value, ok := args["chaos"].(bool); ok {
			current.Chaos = value
		}
		current.ChaosFail = mcpArgInt(args, "chaosFailPercent", current.ChaosFail)
		current.ChaosDelay = mcpArgInt(args, "chaosDelayMs", current.ChaosDelay)
		current.RPM = mcpArgInt(args, "rpm", current.RPM)
		if value, ok := args["upstreamProxy"].(string); ok {
			current.UpstreamProxy = value
		}
		saved, err := s.Store.SaveGuards(current)
		if err != nil {
			return "", err
		}
		if err := s.applyUpstreamProxy(saved.UpstreamProxy); err != nil {
			return "", err
		}
		saved.UpstreamProxy = scrubURLForDisplay(saved.UpstreamProxy)
		return mcpJSONText(saved), nil
	case "compression_status":
		features, _ := s.Store.Features()
		return mcpJSONText(map[string]any{"mode": features.Compression, "modes": s.compressor().Statuses()}), nil
	case "compression_configure", "set_compression_engine":
		mode := mcpArgString(args, "mode")
		if !assist.KnownMode(mode) {
			return "", fmt.Errorf("unknown compression mode %q; use %s", mode, strings.Join(assist.Modes, ", "))
		}
		current, err := s.Store.Features()
		if err != nil {
			return "", err
		}
		current.Compression = mode
		saved, err := s.Store.SaveFeatures(current)
		if err != nil {
			return "", err
		}
		return mcpJSONText(map[string]any{"features": saved, "status": s.compressor().Status(mode)}), nil
	case "download_compression_model":
		mode := mcpArgString(args, "mode")
		if mode == "" {
			mode = "llmlingua"
		}
		state, err := s.compressor().StartDownload(mode)
		return mcpJSONText(state), err
	case "health_detail", "db_health":
		providers, active, keys, err := s.Store.Overview()
		if err != nil {
			return "", err
		}
		logs, _ := s.Store.CountLogs()
		return mcpJSONText(map[string]any{
			"status": "ok", "uptimeSec": int(time.Since(s.started).Seconds()),
			"providers": providers, "activeModels": active, "keys": keys, "logs": logs, "addr": s.Addr,
		}), nil
	}
	return "", fmt.Errorf("unknown tool %q", name)
}

func (s *Server) testWebhook(id string) (string, error) {
	items, err := s.Store.ListWebhooks()
	if err != nil {
		return "", err
	}
	for _, item := range items {
		if item.ID != id {
			continue
		}
		if !item.Enabled {
			return "", fmt.Errorf("webhook %s is disabled", id)
		}
		// deliverWebhooks signs with each hook's secret; a test ping goes
		// through the same path as a real event.
		s.deliverWebhooks(store.LogInput{Source: "webhook-test", ModelID: "test", StatusCode: 200})
		return "test payload sent to enabled webhooks including " + item.URL, nil
	}
	return "", fmt.Errorf("webhook not found")
}
