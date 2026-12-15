package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"

	"airoute/server/internal/safety"
	"airoute/server/internal/store"
)

// MCP parity tools (OmniRoute medium slice): memory, skills execute, CCR
// store, pool/session, web search/fetch, X search, Perplexity research,
// route simulation/explanation, combo testing/recommendation, fastest
// model, tool search, budget guard, resilience profile, pricing sync, and
// the radar catalog. Mutating tools are gated in mcpToolCall like the rest.

var mcpParityMutating = map[string]bool{
	"memory_add": true, "memory_clear": true,
	"create_skill": true, "delete_skill": true,
	"ccr_store": true, "ccr_delete": true,
	"set_budget_guard": true, "set_resilience_profile": true,
	"sync_pricing": true,
}

func mcpParityTools() []map[string]any {
	str := mcpStringProp
	num := map[string]string{"type": "number"}
	integer := map[string]string{"type": "integer"}
	boolean := map[string]string{"type": "boolean"}
	tool := func(name, description string, properties map[string]any) map[string]any {
		return map[string]any{"name": name, "description": description, "inputSchema": mcpToolSchema(properties)}
	}
	return []map[string]any{
		tool("memory_search", "Search saved memories by text.", map[string]any{"query": str(), "limit": integer}),
		tool("memory_list", "List saved memories.", nil),
		tool("memory_add", "Save a memory note prepended to chat when the memory toggle is on.", map[string]any{"body": str()}),
		tool("memory_clear", "Delete saved memories, optionally only ones matching query.", map[string]any{"query": str()}),
		tool("get_skill", "Show one saved skill by id or name.", map[string]any{"id": str(), "name": str()}),
		tool("create_skill", "Save an instruction skill.", map[string]any{"name": str(), "instruction": str()}),
		tool("delete_skill", "Delete a skill by id.", map[string]any{"id": str()}),
		tool("skills_execute", "Execute a saved skill: its instruction runs as the system prompt for the given input through the router.", map[string]any{"id": str(), "name": str(), "input": str(), "model": str()}),
		tool("ccr_store", "Store caller-owned content in the CCR store; returns a ccr:// reference.", map[string]any{"content": str(), "ttlSeconds": integer}),
		tool("ccr_retrieve", "Retrieve CCR content (mode: full, head, tail, lines, grep, stats).", map[string]any{"ref": str(), "mode": str(), "query": str(), "limit": integer}),
		tool("ccr_inspect", "Inspect CCR block metadata without content.", map[string]any{"ref": str()}),
		tool("ccr_list", "List caller-owned CCR blocks.", map[string]any{"limit": integer, "offset": integer}),
		tool("ccr_delete", "Delete a caller-owned CCR block.", map[string]any{"ref": str()}),
		tool("ccr_stats", "CCR store usage and limits for this caller.", nil),
		tool("pool_stats", "Account-pool stats: accounts per enabled provider.", nil),
		tool("session_snapshot", "Session snapshot: today's cost/tokens, top models, budget guard state.", nil),
		tool("web_search", "Web search through an enabled search provider (serper/brave/exa/tavily/searxng/...).", map[string]any{"query": str(), "provider": str()}),
		tool("web_fetch", "Fetch a public http(s) URL and return its text (private addresses are refused).", map[string]any{"url": str()}),
		tool("x_search", "Search X through an enabled xAI/Grok model. Requires that provider.", map[string]any{"query": str(), "model": str()}),
		tool("perplexity_research", "Deep research through an enabled Perplexity model.", map[string]any{"query": str(), "model": str()}),
		tool("simulate_route", "Dry-run routing for a model/combo: ordered try-list, no upstream call.", map[string]any{"model": str()}),
		tool("explain_route", "Explain a route: strategy, candidates, prices, latency, fallbacks.", map[string]any{"model": str()}),
		tool("test_combo", "Live-test each model in a combo with a short prompt (real upstream calls, max 10).", map[string]any{"name": str(), "id": str(), "prompt": str()}),
		tool("best_combo_for_task", "Recommend a combo for a task type with optional budget/latency limits.", map[string]any{"task": str(), "maxCostPerMillion": num, "maxLatencyMs": integer}),
		tool("pick_fastest_model", "Pick the fastest ready chat model by measured latency.", map[string]any{"query": str()}),
		tool("tool_search", "Search the MCP tool catalog by name or description.", map[string]any{"query": str()}),
		tool("get_budget_guard", "Show the session budget guard and today's spend.", nil),
		tool("set_budget_guard", "Set the session budget guard (limitUsd, action alert|degrade|block).", map[string]any{"limitUsd": num, "action": str()}),
		tool("get_resilience_profile", "Show the resilience profile.", nil),
		tool("set_resilience_profile", "Apply a resilience preset: conservative, balanced, or aggressive.", map[string]any{"profile": str()}),
		tool("sync_pricing", "Sync model pricing from the LiteLLM price file (dryRun counts matches only).", map[string]any{"dryRun": boolean, "url": str()}),
		tool("radar_catalog", "Local radar leaderboard plus priced model catalog summary.", map[string]any{"limit": integer}),
	}
}

func (s *Server) runMCPParityTool(r *http.Request, keyID, name string, args map[string]any) (string, bool, error) {
	switch name {
	case "memory_search", "memory_list":
		items, err := s.Store.ListMemories()
		if err != nil {
			return "", true, err
		}
		query := strings.ToLower(mcpArgString(args, "query"))
		out := []store.Memory{}
		for _, item := range items {
			if query == "" || strings.Contains(strings.ToLower(item.Body), query) {
				out = append(out, item)
			}
		}
		if limit := mcpArgInt(args, "limit", 0); limit > 0 && len(out) > limit {
			out = out[:limit]
		}
		return mcpJSONText(map[string]any{"memories": out}), true, nil
	case "memory_add":
		item, err := s.Store.AddMemory(mcpArgString(args, "body"))
		return mcpJSONText(item), true, err
	case "memory_clear":
		items, err := s.Store.ListMemories()
		if err != nil {
			return "", true, err
		}
		query := strings.ToLower(mcpArgString(args, "query"))
		deleted := 0
		for _, item := range items {
			if query != "" && !strings.Contains(strings.ToLower(item.Body), query) {
				continue
			}
			if err := s.Store.DeleteMemory(item.ID); err != nil {
				return "", true, err
			}
			deleted++
		}
		return mcpJSONText(map[string]any{"deleted": deleted}), true, nil
	case "get_skill", "skills_execute":
		skill, err := s.findSkill(args)
		if err != nil {
			return "", true, err
		}
		if name == "get_skill" {
			return mcpJSONText(skill), true, nil
		}
		model := mcpArgString(args, "model")
		if model == "" {
			model = "auto"
		}
		started := time.Now()
		text, status, err := s.mcpChat(r, keyID, model, skill.Instruction, mcpArgString(args, "input"))
		if err != nil {
			return "", true, err
		}
		return mcpJSONText(map[string]any{
			"skill": skill.Name, "model": model, "status": status,
			"latencyMs": time.Since(started).Milliseconds(), "output": text,
		}), true, nil
	case "create_skill":
		item, err := s.Store.AddSkill(mcpArgString(args, "name"), mcpArgString(args, "instruction"))
		return mcpJSONText(item), true, err
	case "delete_skill":
		if err := s.Store.DeleteSkill(mcpArgString(args, "id")); err != nil {
			return "", true, err
		}
		return "deleted", true, nil
	case "ccr_store":
		var ttl time.Duration
		if secs := mcpArgInt(args, "ttlSeconds", 0); secs > 0 {
			ttl = time.Duration(secs) * time.Second
		}
		content, _ := args["content"].(string)
		block, err := s.Store.CCRPut(keyID, content, ttl)
		if err != nil {
			return "", true, err
		}
		return mcpJSONText(map[string]any{
			"ref": block.Ref, "marker": "[ccr:" + block.ID + "]",
			"bytes": block.Bytes, "expiresAt": block.ExpiresAt,
		}), true, nil
	case "ccr_retrieve":
		block, err := s.Store.CCRGet(keyID, mcpArgString(args, "ref"))
		if err != nil {
			return "", true, err
		}
		return ccrRetrieveText(block, args), true, nil
	case "ccr_inspect":
		block, err := s.Store.CCRGet(keyID, mcpArgString(args, "ref"))
		if err != nil {
			return "", true, err
		}
		block.Content = ""
		return mcpJSONText(block), true, nil
	case "ccr_list":
		blocks, total, err := s.Store.CCRList(keyID, mcpArgInt(args, "limit", 50), mcpArgInt(args, "offset", 0))
		return mcpJSONText(map[string]any{"blocks": blocks, "total": total}), true, err
	case "ccr_delete":
		if err := s.Store.CCRDelete(keyID, mcpArgString(args, "ref")); err != nil {
			return "", true, err
		}
		return "deleted", true, nil
	case "ccr_stats":
		stats, err := s.Store.CCRBlockStats(keyID)
		return mcpJSONText(stats), true, err
	case "pool_stats":
		return s.mcpPoolStats()
	case "session_snapshot":
		return s.mcpSessionSnapshot()
	case "web_search":
		text, err := s.mcpWebSearch(r, keyID, args)
		return text, true, err
	case "web_fetch":
		text, err := mcpWebFetch(r.Context(), mcpArgString(args, "url"))
		return text, true, err
	case "x_search":
		text, err := s.mcpProviderChat(r, keyID, args, []string{"xai", "grok"}, "Search X (Twitter) for the following and summarize the most relevant recent posts with links:\n\n")
		return text, true, err
	case "perplexity_research":
		text, err := s.mcpProviderChat(r, keyID, args, []string{"perplexity"}, "Research the following thoroughly with sources:\n\n")
		return text, true, err
	case "simulate_route", "explain_route":
		text, err := s.mcpRouteView(args, name == "explain_route")
		return text, true, err
	case "test_combo":
		text, err := s.mcpTestCombo(r, keyID, args)
		return text, true, err
	case "best_combo_for_task":
		text, err := s.mcpBestCombo(args)
		return text, true, err
	case "pick_fastest_model":
		items, err := s.Store.RankedChatModels("fast", mcpArgString(args, "query"), 0, nil, 5)
		if err != nil {
			return "", true, err
		}
		if len(items) == 0 {
			return "", true, fmt.Errorf("no ready chat model; turn one on in the panel")
		}
		return mcpJSONText(map[string]any{"fastest": items[0], "candidates": items}), true, nil
	case "tool_search":
		query := strings.ToLower(mcpArgString(args, "query"))
		out := []map[string]any{}
		for _, tool := range mcpTools() {
			name, _ := tool["name"].(string)
			desc, _ := tool["description"].(string)
			if query == "" || strings.Contains(strings.ToLower(name+" "+desc), query) {
				out = append(out, map[string]any{"name": name, "description": desc})
			}
		}
		return mcpJSONText(map[string]any{"tools": out, "total": len(out)}), true, nil
	case "get_budget_guard", "set_budget_guard":
		if name == "set_budget_guard" {
			limit, _ := args["limitUsd"].(float64)
			if _, err := s.Store.SaveBudgetGuard(store.BudgetGuard{LimitUSD: limit, Action: mcpArgString(args, "action")}); err != nil {
				return "", true, err
			}
		}
		guard, err := s.Store.BudgetGuard()
		if err != nil {
			return "", true, err
		}
		today, _ := s.Store.Today()
		return mcpJSONText(map[string]any{
			"guard": guard, "todayCostUsd": today.CostUSD,
			"overLimit": guard.LimitUSD > 0 && today.CostUSD >= guard.LimitUSD,
		}), true, nil
	case "get_resilience_profile":
		profile, err := s.Store.ResilienceProfile()
		return mcpJSONText(profile), true, err
	case "set_resilience_profile":
		profile, err := s.Store.SaveResilienceProfile(mcpArgString(args, "profile"))
		return mcpJSONText(profile), true, err
	case "sync_pricing":
		text, err := s.mcpSyncPricing(r, args)
		return text, true, err
	case "radar_catalog":
		text, err := s.mcpRadarCatalog(args)
		return text, true, err
	}
	return "", false, nil
}

func (s *Server) findSkill(args map[string]any) (store.Skill, error) {
	items, err := s.Store.ListSkills()
	if err != nil {
		return store.Skill{}, err
	}
	for _, item := range items {
		if item.ID == mcpArgString(args, "id") || strings.EqualFold(item.Name, mcpArgString(args, "name")) {
			return item, nil
		}
	}
	return store.Skill{}, fmt.Errorf("skill not found")
}

// mcpChat runs one completion through the router and returns assistant text.
func (s *Server) mcpChat(r *http.Request, keyID, model, system, prompt string) (string, int, error) {
	// Chat-executing MCP tools need the chat scope, not just mcp.
	if err := s.Store.CheckKeyScope(keyID, "chat"); err != nil {
		return "", http.StatusForbidden, err
	}
	messages := []any{}
	if system != "" {
		messages = append(messages, map[string]any{"role": "system", "content": system})
	}
	messages = append(messages, map[string]any{"role": "user", "content": prompt})
	raw, _ := json.Marshal(map[string]any{"model": model, "messages": messages})
	rec := newCapture()
	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, "/v1/chat/completions", bytes.NewReader(raw))
	if err != nil {
		return "", 0, err
	}
	s.proxyChat(rec, req, "mcp", keyID)
	body := rec.buf.Bytes()
	if text := assistantText(body); text != "" {
		return text, rec.Code, nil
	}
	return string(body), rec.Code, nil
}

func ccrRetrieveText(block store.CCRBlock, args map[string]any) string {
	mode := mcpArgString(args, "mode")
	limit := mcpArgInt(args, "limit", 2000)
	if limit <= 0 {
		limit = 2000
	}
	lines := strings.Split(block.Content, "\n")
	switch mode {
	case "head":
		return clip(block.Content, limit)
	case "tail":
		if len(block.Content) > limit {
			return block.Content[len(block.Content)-limit:]
		}
		return block.Content
	case "lines":
		if len(lines) > limit {
			lines = lines[:limit]
		}
		return strings.Join(lines, "\n")
	case "grep":
		query := strings.ToLower(mcpArgString(args, "query"))
		out := []string{}
		for _, line := range lines {
			if strings.Contains(strings.ToLower(line), query) {
				out = append(out, line)
			}
		}
		return strings.Join(out, "\n")
	case "stats":
		return mcpJSONText(map[string]any{
			"ref": block.Ref, "bytes": block.Bytes, "lines": len(lines),
			"words": len(strings.Fields(block.Content)),
		})
	default:
		return block.Content
	}
}

func (s *Server) mcpPoolStats() (string, bool, error) {
	providers, err := s.Store.ListProviders()
	if err != nil {
		return "", true, err
	}
	type pool struct {
		Provider string `json:"provider"`
		Accounts int    `json:"accounts"`
		Enabled  int    `json:"enabledAccounts"`
	}
	pools := []pool{}
	total := 0
	for _, provider := range providers {
		if !provider.Enabled {
			continue
		}
		accounts, err := s.Store.ListAccounts(provider.Slug)
		if err != nil || len(accounts) == 0 {
			continue
		}
		entry := pool{Provider: provider.Slug, Accounts: len(accounts)}
		for _, account := range accounts {
			if account.Enabled {
				entry.Enabled++
			}
		}
		total += len(accounts)
		pools = append(pools, entry)
	}
	sessions, _ := s.Store.PanelSessionCount()
	return mcpJSONText(map[string]any{
		"pools": pools, "totalAccounts": total, "panelSessions": sessions,
	}), true, nil
}

func (s *Server) mcpSessionSnapshot() (string, bool, error) {
	today, err := s.Store.Today()
	if err != nil {
		return "", true, err
	}
	usage, _ := s.Store.Usage()
	sort.Slice(usage, func(i, j int) bool { return usage[i].Requests > usage[j].Requests })
	if len(usage) > 5 {
		usage = usage[:5]
	}
	guard, _ := s.Store.BudgetGuard()
	providers, active, keys, _ := s.Store.Overview()
	return mcpJSONText(map[string]any{
		"today": today, "topModels": usage, "budgetGuard": guard,
		"overLimit": guard.LimitUSD > 0 && today.CostUSD >= guard.LimitUSD,
		"providers": providers, "activeModels": active, "keys": keys,
		"uptimeSec": int(time.Since(s.started).Seconds()),
	}), true, nil
}

// mcpWebSearch routes the query to an enabled search-protocol provider
// model, which the chat pipeline already knows how to call.
func (s *Server) mcpWebSearch(r *http.Request, keyID string, args map[string]any) (string, error) {
	query := mcpArgString(args, "query")
	if query == "" {
		return "", fmt.Errorf("query is required")
	}
	providers, err := s.Store.ListProviders()
	if err != nil {
		return "", err
	}
	want := mcpArgString(args, "provider")
	for _, provider := range providers {
		if !provider.Enabled || provider.Protocol != "search" {
			continue
		}
		if want != "" && provider.Slug != want {
			continue
		}
		models, err := s.Store.ListModels(provider.Slug)
		if err != nil || len(models) == 0 {
			continue
		}
		text, status, err := s.mcpChat(r, keyID, models[0].ID, "", query)
		if err != nil {
			return "", err
		}
		if status >= 400 {
			return "", fmt.Errorf("search provider %s failed (HTTP %d): %s", provider.Slug, status, clip(text, 300))
		}
		return text, nil
	}
	return "", fmt.Errorf("no enabled search provider; turn on a search provider (serper-search, brave-search, exa-search, tavily-search, searxng-search) in the panel")
}

// mcpProviderChat runs a prompt on the first ready model whose provider
// slug contains one of the hints (xai/grok for X search, perplexity for
// research), or on the explicit model argument.
func (s *Server) mcpProviderChat(r *http.Request, keyID string, args map[string]any, hints []string, prefix string) (string, error) {
	query := mcpArgString(args, "query")
	if query == "" {
		return "", fmt.Errorf("query is required")
	}
	model := mcpArgString(args, "model")
	if model == "" {
		items, err := s.Store.ListActiveModels()
		if err != nil {
			return "", err
		}
		for _, item := range items {
			for _, hint := range hints {
				if strings.Contains(strings.ToLower(item.ID), hint) {
					model = item.ID
					break
				}
			}
			if model != "" {
				break
			}
		}
	}
	if model == "" {
		return "", fmt.Errorf("no ready %s model; enable that provider and turn a model on in the panel", strings.Join(hints, "/"))
	}
	text, status, err := s.mcpChat(r, keyID, model, "", prefix+query)
	if err != nil {
		return "", err
	}
	if status >= 400 {
		return "", fmt.Errorf("%s failed (HTTP %d): %s", model, status, clip(text, 300))
	}
	return text, nil
}

var htmlTagPattern = regexp.MustCompile(`(?s)<[^>]+>`)

// mcpWebFetch fetches a public URL as text. Private, loopback, and
// link-local targets are refused (including via redirect or DNS
// rebinding) so the tool cannot reach the LAN. See ssrf.go.
func mcpWebFetch(ctx context.Context, rawURL string) (string, error) {
	parsed, err := validatePublicURL(rawURL)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, parsed.String(), nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "wowrouter-mcp/1")
	resp, err := publicFetchClient(15 * time.Second).Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode >= 400 {
		return "", fmt.Errorf("fetch failed (HTTP %d)", resp.StatusCode)
	}
	text := string(body)
	if strings.Contains(resp.Header.Get("Content-Type"), "html") {
		text = htmlTagPattern.ReplaceAllString(text, " ")
		text = strings.Join(strings.Fields(text), " ")
	}
	return clip(text, 20000), nil
}

func (s *Server) mcpRouteView(args map[string]any, explain bool) (string, error) {
	model := mcpArgString(args, "model")
	if model == "" {
		model = "auto"
	}
	plan, err := s.Store.ResolvePlan(model)
	if err != nil {
		return "", err
	}
	candidates, _ := s.Store.RankedChatModels("balanced", "", 0, nil, 20)
	byID := map[string]any{}
	for _, candidate := range candidates {
		byID[candidate.ID] = candidate
	}
	routes := []map[string]any{}
	for i, route := range plan.Routes {
		entry := map[string]any{
			"order": i + 1, "model": route.Model.ID, "provider": route.Model.ProviderSlug,
			"protocol": route.Protocol, "providerOn": route.ProviderOn,
		}
		if explain {
			if candidate, ok := byID[route.Model.ID]; ok {
				entry["candidate"] = candidate
			}
			entry["inputUsdPerMillion"] = route.Model.InputUSDPerMillion
			entry["outputUsdPerMillion"] = route.Model.OutputUSDPerMillion
			entry["contextWindow"] = route.Model.ContextWindow
		}
		routes = append(routes, entry)
	}
	out := map[string]any{"asked": plan.Asked, "strategy": plan.Strategy, "routes": routes}
	if explain {
		out["note"] = "routes are tried in order; multi-model strategies fan out per their config"
		if plan.Synthesizer != nil {
			out["synthesizer"] = plan.Synthesizer.Model.ID
		}
		if plan.Judge != nil {
			out["judge"] = plan.Judge.Model.ID
		}
	}
	return mcpJSONText(out), nil
}

func (s *Server) mcpTestCombo(r *http.Request, keyID string, args map[string]any) (string, error) {
	combos, err := s.Store.ListFallbacks()
	if err != nil {
		return "", err
	}
	var combo *store.Fallback
	for i := range combos {
		if combos[i].ID == mcpArgString(args, "id") || combos[i].Name == mcpArgString(args, "name") {
			combo = &combos[i]
			break
		}
	}
	if combo == nil {
		return "", fmt.Errorf("combo not found")
	}
	prompt := mcpArgString(args, "prompt")
	if prompt == "" {
		prompt = "Reply with the single word: ok"
	}
	models := combo.Models
	if len(models) > 10 {
		models = models[:10]
	}
	results := []map[string]any{}
	for _, model := range models {
		started := time.Now()
		text, status, err := s.mcpChat(r, keyID, model, "", prompt)
		entry := map[string]any{
			"model": model, "status": status,
			"latencyMs": time.Since(started).Milliseconds(), "reply": clip(text, 200),
		}
		if err != nil {
			entry["error"] = err.Error()
		}
		results = append(results, entry)
	}
	return mcpJSONText(map[string]any{"combo": combo.Name, "strategy": combo.Strategy, "results": results}), nil
}

func (s *Server) mcpBestCombo(args map[string]any) (string, error) {
	combos, err := s.Store.ListFallbacks()
	if err != nil {
		return "", err
	}
	if len(combos) == 0 {
		return "", fmt.Errorf("no combos saved yet")
	}
	task := strings.ToLower(mcpArgString(args, "task"))
	maxCost, _ := args["maxCostPerMillion"].(float64)
	maxLatency := mcpArgInt(args, "maxLatencyMs", 0)
	candidates, _ := s.Store.RankedChatModels("balanced", "", 0, nil, 20)
	byID := map[string]int{}
	price := map[string]float64{}
	latency := map[string]int{}
	for _, candidate := range candidates {
		byID[candidate.ID] = 1
		price[candidate.ID] = candidate.InputPrice*0.25 + candidate.OutputPrice*0.75
		latency[candidate.ID] = candidate.AvgLatencyMS
	}
	type scored struct {
		Name     string   `json:"name"`
		Strategy string   `json:"strategy"`
		Score    float64  `json:"score"`
		Models   []string `json:"models"`
		Reason   string   `json:"reason"`
	}
	out := []scored{}
	for _, combo := range combos {
		score := 0.0
		ready := 0
		for _, model := range combo.Models {
			if byID[model] == 1 {
				ready++
				score += 10
				if maxCost > 0 && price[model] > maxCost {
					score -= 5
				}
				if maxLatency > 0 && latency[model] > maxLatency {
					score -= 5
				}
			}
			if task != "" && strings.Contains(strings.ToLower(model+" "+combo.Name), task) {
				score += 3
			}
		}
		out = append(out, scored{
			Name: combo.Name, Strategy: combo.Strategy, Score: score, Models: combo.Models,
			Reason: fmt.Sprintf("%d of %d models ready", ready, len(combo.Models)),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Score > out[j].Score })
	return mcpJSONText(map[string]any{"task": task, "best": out[0], "ranked": out}), nil
}

func (s *Server) mcpSyncPricing(r *http.Request, args map[string]any) (string, error) {
	priceURL := mcpArgString(args, "url")
	if priceURL == "" {
		priceURL = os.Getenv("WOWROUTER_PRICING_URL")
	}
	if priceURL == "" {
		priceURL = "https://raw.githubusercontent.com/BerriAI/litellm/main/model_prices_and_context_window.json"
	}
	parsed, err := validatePublicURL(priceURL)
	if err != nil {
		return "", fmt.Errorf("pricing url: %w", err)
	}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, parsed.String(), nil)
	if err != nil {
		return "", err
	}
	resp, err := publicFetchClient(30 * time.Second).Do(req)
	if err != nil {
		return "", fmt.Errorf("pricing fetch failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return "", fmt.Errorf("pricing fetch failed (HTTP %d)", resp.StatusCode)
	}
	var raw map[string]struct {
		InputCostPerToken  *float64 `json:"input_cost_per_token"`
		OutputCostPerToken *float64 `json:"output_cost_per_token"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 32<<20)).Decode(&raw); err != nil {
		return "", fmt.Errorf("pricing file is not the expected JSON: %w", err)
	}
	prices := map[string][2]float64{}
	for name, entry := range raw {
		if entry.InputCostPerToken == nil || entry.OutputCostPerToken == nil {
			continue
		}
		prices[name] = [2]float64{*entry.InputCostPerToken * 1e6, *entry.OutputCostPerToken * 1e6}
		// LiteLLM keys are often provider/model; also index the bare model.
		if slash := strings.LastIndex(name, "/"); slash >= 0 {
			if _, exists := prices[name[slash+1:]]; !exists {
				prices[name[slash+1:]] = prices[name]
			}
		}
	}
	dryRun, _ := args["dryRun"].(bool)
	changed, err := s.Store.ApplyPricing(prices, dryRun)
	if err != nil {
		return "", err
	}
	return mcpJSONText(map[string]any{
		"source": scrubURLForDisplay(priceURL), "entries": len(raw), "dryRun": dryRun,
		"matchedRows": changed,
	}), nil
}

func (s *Server) mcpRadarCatalog(args map[string]any) (string, error) {
	usage, err := s.Store.Usage()
	if err != nil {
		return "", err
	}
	rows := make([]safety.UsageStat, 0, len(usage))
	for _, row := range usage {
		rows = append(rows, safety.UsageStat{
			ModelID: row.ModelID, Requests: row.Requests, Errors: row.Errors,
			PromptTokens: row.PromptTokens, CompletionTokens: row.CompletionTokens, CostUSD: row.CostUSD,
		})
	}
	radar := safety.ComputeRadar(rows)
	settings, _ := s.Store.SafetySettings()
	radar.Sharing = settings.RadarShareEnabled
	limit := mcpArgInt(args, "limit", 30)
	priced, total, _ := s.Store.SearchModels("", "", "price", limit, 0, true)
	return mcpJSONText(map[string]any{
		"radarEnabled": settings.RadarEnabled, "radar": radar,
		"catalogTotal": total, "cheapest": priced,
	}), nil
}
