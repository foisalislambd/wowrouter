package store

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"airoute/server/internal/catalog"
	"airoute/server/internal/secret"
)

func openNodeStore(t *testing.T) (*Store, string, []byte) {
	t.Helper()
	dir := t.TempDir()
	key, err := secret.LoadKey(dir)
	if err != nil {
		t.Fatal(err)
	}
	s, err := Open(filepath.Join(dir, "airoute.db"), key)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s, dir, key
}

func strPtr(value string) *string { return &value }
func boolPtr(value bool) *bool    { return &value }

func TestProviderNodeCreateRoutesAndLists(t *testing.T) {
	s, _, _ := openNodeStore(t)
	models := []string{"llama-3.1-8b", "qwen/qwen3-32b"}
	node, err := s.CreateProviderNode(ProviderNodeInput{
		Name:     strPtr("My LAN Box"),
		Protocol: strPtr("openai"),
		BaseURL:  strPtr("http://192.168.1.50:11434/v1/"),
		APIKey:   strPtr("sk-lan-secret-1234"),
		Models:   &models,
	})
	if err != nil {
		t.Fatal(err)
	}
	if node.Slug != "my-lan-box" || !node.Enabled || !node.HasAPIKey || node.APIKeyHint != "••••1234" {
		t.Fatalf("node = %+v", node)
	}
	if node.BaseURL != "http://192.168.1.50:11434/v1" {
		t.Fatalf("baseUrl = %q", node.BaseURL)
	}
	raw, _ := json.Marshal(node)
	if strings.Contains(string(raw), "sk-lan-secret") {
		t.Fatalf("key leaked in node JSON: %s", raw)
	}

	// The node is a real provider row: listed, custom, key-optional.
	provider, err := s.GetProvider("my-lan-box")
	if err != nil {
		t.Fatal(err)
	}
	if !provider.Custom || provider.Category != "Custom" || !provider.Enabled ||
		provider.Protocol != catalog.ProtocolOpenAIChat || provider.TotalModels != 2 ||
		provider.ActiveModels != 2 || provider.AccountCount != 1 {
		t.Fatalf("provider = %+v", provider)
	}
	page, err := s.ListProvidersPage("lan box", "", 24, 0, "")
	if err != nil || page.Total != 1 || page.Providers[0].Slug != "my-lan-box" {
		t.Fatalf("search page = %+v err=%v", page, err)
	}
	page, err = s.ListProvidersPage("", "Custom", 24, 0, "")
	if err != nil || page.Total != 1 {
		t.Fatalf("custom category page = %+v err=%v", page, err)
	}
	foundCustomStat := false
	for _, stat := range page.Categories {
		if stat.ID == "Custom" && stat.Total == 1 && stat.Ready == 1 {
			foundCustomStat = true
		}
	}
	if !foundCustomStat {
		t.Fatalf("categories = %+v", page.Categories)
	}

	// Routing: slug/model resolves with the node base URL and key, and a
	// combo step referencing it resolves through ResolvePlan.
	route, err := s.ResolveRoute("my-lan-box/qwen/qwen3-32b")
	if err != nil {
		t.Fatal(err)
	}
	if route.BaseURL != "http://192.168.1.50:11434/v1" || route.APIKey != "sk-lan-secret-1234" ||
		route.Model.UpstreamID != "qwen/qwen3-32b" || !route.ProviderOn || !route.Model.Active {
		t.Fatalf("route = %+v", route)
	}
	expanded, err := s.ExpandAccounts(route)
	if err != nil || len(expanded) != 1 || expanded[0].APIKey != "sk-lan-secret-1234" {
		t.Fatalf("expanded = %+v err=%v", expanded, err)
	}
	combo, err := s.SaveFallback("lan-first", []string{"my-lan-box/llama-3.1-8b", "my-lan-box/qwen/qwen3-32b"})
	if err != nil {
		t.Fatal(err)
	}
	plan, err := s.ResolvePlan(combo.ModelID)
	if err != nil || len(plan.Routes) != 2 || plan.Routes[0].Model.ID != "my-lan-box/llama-3.1-8b" {
		t.Fatalf("plan = %+v err=%v", plan, err)
	}
	active, err := s.ListActiveModels()
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, model := range active {
		seen[model.ID] = true
	}
	if !seen["my-lan-box/llama-3.1-8b"] || !seen["my-lan-box/qwen/qwen3-32b"] {
		t.Fatalf("active models missing node models: %v", seen)
	}
}

func TestProviderNodeValidation(t *testing.T) {
	s, _, _ := openNodeStore(t)
	base := ProviderNodeInput{
		Name: strPtr("Box"), Protocol: strPtr("openai"),
		BaseURL: strPtr("https://api.example.com/v1"),
	}
	cases := []struct {
		name   string
		mutate func(*ProviderNodeInput)
		want   string
	}{
		{"catalog slug", func(in *ProviderNodeInput) { in.Slug = strPtr("openai") }, "already used"},
		{"reserved slug", func(in *ProviderNodeInput) { in.Slug = strPtr("auto") }, "already used"},
		{"bad slug", func(in *ProviderNodeInput) { in.Slug = strPtr("Bad Slug!") }, "slug must be"},
		{"bad protocol", func(in *ProviderNodeInput) { in.Protocol = strPtr("grpc") }, "protocol must be"},
		{"embedded credentials", func(in *ProviderNodeInput) {
			in.BaseURL = strPtr("https://user:pass@api.example.com/v1")
		}, "must not contain a username"},
		{"ftp scheme", func(in *ProviderNodeInput) { in.BaseURL = strPtr("ftp://api.example.com") }, "must use https"},
		{"http public", func(in *ProviderNodeInput) { in.BaseURL = strPtr("http://api.example.com/v1") }, "http only for localhost"},
		{"metadata", func(in *ProviderNodeInput) { in.BaseURL = strPtr("http://169.254.169.254/latest") }, "metadata"},
		{"metadata https", func(in *ProviderNodeInput) {
			in.BaseURL = strPtr("https://metadata.google.internal/computeMetadata/v1")
		}, "metadata"},
		{"query string", func(in *ProviderNodeInput) {
			in.BaseURL = strPtr("https://api.example.com/v1?key=1")
		}, "query string"},
		{"missing name", func(in *ProviderNodeInput) { in.Name = strPtr("  ") }, "name is required"},
		{"model with space", func(in *ProviderNodeInput) {
			models := []string{"two words"}
			in.Models = &models
		}, "model ids must be"},
	}
	for _, tc := range cases {
		input := base
		tc.mutate(&input)
		if _, err := s.CreateProviderNode(input); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want containing %q", tc.name, err, tc.want)
		}
	}
	// Local and LAN http endpoints are the point of the feature.
	for _, raw := range []string{
		"http://127.0.0.1:11434/v1", "http://localhost:1234/v1",
		"http://10.0.0.5:8080/v1", "http://[::1]:8080/v1",
		"http://gpu-box.local:8080/v1", "http://ollama:11434/v1",
		"https://api.example.com/v1",
	} {
		if _, err := ValidateNodeBaseURL(raw, NodeProtocolOpenAI); err != nil {
			t.Errorf("ValidateNodeBaseURL(%q) = %v", raw, err)
		}
	}
	// A pasted endpoint is trimmed to the API root.
	got, err := ValidateNodeBaseURL("https://api.example.com/v1/chat/completions", NodeProtocolOpenAI)
	if err != nil || got != "https://api.example.com/v1" {
		t.Errorf("openai endpoint trim = %q %v", got, err)
	}
	got, err = ValidateNodeBaseURL("https://api.example.com/v1/messages", NodeProtocolAnthropic)
	if err != nil || got != "https://api.example.com/v1" {
		t.Errorf("anthropic endpoint trim = %q %v", got, err)
	}
}

func TestProviderNodeUpdateRenameDisableDelete(t *testing.T) {
	s, dir, key := openNodeStore(t)
	models := []string{"m1"}
	node, err := s.CreateProviderNode(ProviderNodeInput{
		Name: strPtr("Anthropic-ish"), Slug: strPtr("anthropic-ish"),
		Protocol: strPtr("anthropic"), BaseURL: strPtr("https://gateway.example.com"),
		APIKey: strPtr("sk-ant-9999"), Models: &models,
	})
	if err != nil {
		t.Fatal(err)
	}
	provider, err := s.GetProvider("anthropic-ish")
	if err != nil || provider.Protocol != catalog.ProtocolAnthropic {
		t.Fatalf("provider = %+v err=%v", provider, err)
	}
	// Duplicate slug on a second node is refused; derived slug dedupes.
	if _, err := s.CreateProviderNode(ProviderNodeInput{
		Name: strPtr("Copy"), Slug: strPtr("anthropic-ish"),
		BaseURL: strPtr("https://other.example.com/v1"),
	}); err == nil {
		t.Fatal("duplicate slug accepted")
	}
	derived, err := s.CreateProviderNode(ProviderNodeInput{
		Name: strPtr("Anthropic-ish"), BaseURL: strPtr("https://other.example.com/v1"),
	})
	if err != nil || derived.Slug != "anthropic-ish-2" {
		t.Fatalf("derived = %+v err=%v", derived, err)
	}
	if err := s.DeleteProviderNode(derived.ID); err != nil {
		t.Fatal(err)
	}

	// Rename the slug and disable: provider/models/accounts follow, the
	// key is kept because apiKey was not sent.
	updated, err := s.UpdateProviderNode(node.ID, ProviderNodeInput{
		Slug: strPtr("my-gateway"), Enabled: boolPtr(false),
	})
	if err != nil {
		t.Fatal(err)
	}
	if updated.Slug != "my-gateway" || updated.Enabled || !updated.HasAPIKey {
		t.Fatalf("updated = %+v", updated)
	}
	if _, err := s.GetProvider("anthropic-ish"); err == nil {
		t.Fatal("old slug provider row still present")
	}
	route, err := s.ResolveRoute("my-gateway/m1")
	if err != nil || route.ProviderOn {
		t.Fatalf("disabled route = %+v err=%v", route, err)
	}
	active, err := s.ListActiveModels()
	if err != nil {
		t.Fatal(err)
	}
	for _, model := range active {
		if model.ID == "my-gateway/m1" {
			t.Fatal("disabled node model still active-listed")
		}
	}
	accounts, err := s.ListAccounts("my-gateway")
	if err != nil || len(accounts) != 1 || !accounts[0].HasAPIKey {
		t.Fatalf("accounts = %+v err=%v", accounts, err)
	}

	// Clearing the key and re-enabling is allowed (key-optional local
	// servers); the model comes back.
	updated, err = s.UpdateProviderNode(node.ID, ProviderNodeInput{
		APIKey: strPtr(""), Enabled: boolPtr(true),
	})
	if err != nil || updated.HasAPIKey || updated.APIKeyHint != "" {
		t.Fatalf("cleared = %+v err=%v", updated, err)
	}
	route, err = s.ResolveRoute("my-gateway/m1")
	if err != nil || route.APIKey != "" || !route.ProviderOn {
		t.Fatalf("keyless route = %+v err=%v", route, err)
	}

	// Merging discovered models keeps existing ones and dedupes.
	merged, err := s.MergeProviderNodeModels(node.ID, []string{"m1", "m2"})
	if err != nil || len(merged.Models) != 2 || merged.Models[1] != "m2" {
		t.Fatalf("merged = %+v err=%v", merged, err)
	}

	// The node survives a reopen (catalog sync must not wipe it).
	s.Close()
	reopened, err := Open(filepath.Join(dir, "airoute.db"), key)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	nodes, err := reopened.ListProviderNodes()
	if err != nil || len(nodes) != 1 || nodes[0].Slug != "my-gateway" || len(nodes[0].Models) != 2 {
		t.Fatalf("reopened nodes = %+v err=%v", nodes, err)
	}
	if _, err := reopened.ResolveRoute("my-gateway/m2"); err != nil {
		t.Fatalf("route after reopen: %v", err)
	}

	// Delete removes node, provider, models, and accounts.
	if err := reopened.DeleteProviderNode(node.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := reopened.GetProviderNode(node.ID); err == nil {
		t.Fatal("node still present after delete")
	}
	if _, err := reopened.GetProvider("my-gateway"); err == nil {
		t.Fatal("provider still present after delete")
	}
	if _, err := reopened.ResolveRoute("my-gateway/m1"); err == nil {
		t.Fatal("route still resolves after delete")
	}
	if err := reopened.DeleteProviderNode(node.ID); err == nil {
		t.Fatal("second delete should report not found")
	}
}
