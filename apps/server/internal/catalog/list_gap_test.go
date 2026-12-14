package catalog

import (
	"net/url"
	"strings"
	"testing"
)

func TestCatalogSlugsAreUniqueAndURLsAreAbsolute(t *testing.T) {
	seen := map[string]struct{}{}
	for _, provider := range All() {
		slug := provider.Slug
		if slug == "" || strings.ContainsAny(slug, " /\t") {
			t.Fatalf("bad slug %q", slug)
		}
		if _, ok := seen[slug]; ok {
			t.Fatalf("duplicate slug %s", slug)
		}
		seen[slug] = struct{}{}
		if err := catalogBaseURL(slug, provider.DefaultBaseURL); err != nil {
			t.Fatalf("%s: %v", slug, err)
		}
		if provider.Protocol == "" {
			t.Fatalf("%s has no protocol", slug)
		}
	}
	glama, ok := BySlug("glama")
	if !ok || glama.Protocol != ProtocolOpenAIChat || glama.DefaultBaseURL != "https://glama.ai/api/gateway/openai/v1" {
		t.Fatalf("glama %+v", glama)
	}
	if glama.DocsURL == "" || !strings.Contains(glama.Summary, "bearer") {
		t.Fatalf("glama docs or key instructions missing: %s", glama.Summary)
	}
	rayline, ok := BySlug("rayline")
	if !ok || rayline.Protocol != ProtocolAnthropic {
		t.Fatalf("rayline %+v", rayline)
	}
	infinity, ok := BySlug("infinity")
	if !ok || infinity.DefaultBaseURL != "http://localhost:7997/v1" || infinity.Protocol != ProtocolEmbedding || !infinity.KeyOptional {
		t.Fatalf("infinity %+v", infinity)
	}
	if _, ok := BySlug("infinity-emb"); ok {
		t.Fatal("infinity-emb duplicates the Infinity embeddings server")
	}
	if For("wayscloud").Auth != "x-api-key" || For("gcore").Auth != "x-api-key" {
		t.Fatal("wayscloud and gcore keys are x-api-key")
	}
	gcore, ok := BySlug("gcore")
	if !ok || gcore.DefaultBaseURL != "" || !strings.Contains(gcore.Summary, "Gcore console") {
		t.Fatalf("gcore should require a pasted host: %+v", gcore)
	}
	coding, ok := BySlug("tencent-coding-plan")
	token, tokenOK := BySlug("tencent-token-plan")
	if !ok || !tokenOK || coding.DefaultBaseURL != "https://api.lkeap.cloud.tencent.com/coding/v3" || coding.DefaultBaseURL == token.DefaultBaseURL {
		t.Fatalf("coding plan %+v token %+v", coding, token)
	}
	if For("glama").Auth != "bearer" {
		t.Fatal(For("glama").Auth)
	}
}

// catalogBaseURL mirrors the router's base URL rule for catalog defaults.
// Gcore's value is a per-deployment template the console fills in.
func catalogBaseURL(slug, raw string) error {
	if raw == "" {
		return nil
	}
	switch strings.TrimRight(raw, "/") {
	case "auggie://cli/stdio", "devin://acp/stdio", "devin://cli/stdio", "zcode://app-server/stdio", "codex-app-server://cli/websocket",
		"minimax-code://gateway":
		return nil
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" || parsed.Scheme == "" {
		return errString("base URL must be absolute")
	}
	if parsed.Scheme == "https" {
		return nil
	}
	host := parsed.Hostname()
	if parsed.Scheme == "http" && (host == "127.0.0.1" || host == "localhost") {
		return nil
	}
	return errString("base URL must use https, or http on localhost")
}

type errString string

func (e errString) Error() string { return string(e) }
