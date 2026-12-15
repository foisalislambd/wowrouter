package cachex

import (
	"strings"
	"testing"
	"time"
)

func TestCacheSettingsDefaultsAndValidation(t *testing.T) {
	d := DefaultSettings()
	if d.SemanticCache.Enabled {
		t.Fatal("semantic cache must be off by default")
	}
	if d.SemanticCache.Threshold != 0.92 || !d.PromptCache.Enabled ||
		!d.Idempotency.Enabled || d.Idempotency.TTLSec != 86400 {
		t.Fatalf("defaults = %+v", d)
	}
	zero, err := Settings{}.Normalize()
	if err != nil || zero.SemanticCache.Threshold != 0.92 || zero.SemanticCache.MaxEntries != 1000 {
		t.Fatalf("zero normalize = %+v err=%v", zero, err)
	}
	for _, bad := range []Settings{
		{SemanticCache: SemanticSettings{Threshold: 0.2}},
		{SemanticCache: SemanticSettings{Threshold: 1.5}},
		{SemanticCache: SemanticSettings{TTLSec: 10}},
		{SemanticCache: SemanticSettings{MaxEntries: 100001}},
		{Idempotency: IdempotencySettings{TTLSec: 30}},
	} {
		if _, err := bad.Normalize(); err == nil {
			t.Errorf("Normalize(%+v) should fail", bad)
		}
	}
}

func TestSemanticSimilarityThresholdBehaviour(t *testing.T) {
	base := "user: please explain how photosynthesis works in green plants step by step"
	near := "user: please explain how photosynthesis works in green plants step by step please"
	far := "user: write a haiku about autumn rain falling on a quiet mountain village"
	if score := Similarity(base, base); score < 0.999 {
		t.Fatalf("identical similarity = %v", score)
	}
	if score := Similarity(base, near); score < 0.92 {
		t.Fatalf("near-duplicate similarity = %v, want >= 0.92", score)
	}
	if score := Similarity(base, far); score >= 0.5 {
		t.Fatalf("unrelated similarity = %v, want < 0.5", score)
	}
}

func TestSemanticMatchScopeIsolationTTLAndGuards(t *testing.T) {
	now := time.Now()
	text := "user: please explain how photosynthesis works in green plants step by step"
	scope := ScopeKey("model-a", "sys1", "caller1")
	entry := Entry{
		ID: EntryID(scope, text), Scope: scope, Model: "model-a",
		PromptText: text, Response: `{"ok":true}`,
		CreatedAt: now, ExpiresAt: now.Add(time.Hour),
	}
	query := "user: please explain how photosynthesis works in green plants step by step please"

	if _, score, hit := Match([]Entry{entry}, scope, query, 0.92, now); !hit || score < 0.92 {
		t.Fatalf("expected hit, score=%v hit=%v", score, hit)
	}
	// Different model, system prompt, or caller: different scope, no hit.
	for _, other := range []string{
		ScopeKey("model-b", "sys1", "caller1"),
		ScopeKey("model-a", "sys2", "caller1"),
		ScopeKey("model-a", "sys1", "caller2"),
	} {
		if _, _, hit := Match([]Entry{entry}, other, query, 0.92, now); hit {
			t.Fatalf("cross-scope hit for %s", other)
		}
	}
	// Expired entry never matches.
	expired := entry
	expired.ExpiresAt = now.Add(-time.Minute)
	if _, _, hit := Match([]Entry{expired}, scope, query, 0.92, now); hit {
		t.Fatal("expired entry matched")
	}
	// Threshold above the score misses.
	if _, _, hit := Match([]Entry{entry}, scope, query, 0.999, now); hit {
		t.Fatal("matched above threshold")
	}
	// Numeric guard: same words, different number.
	numEntry := entry
	numEntry.PromptText = "user: translate the number 42 into french words please now"
	numEntry.ID = EntryID(scope, numEntry.PromptText)
	if _, _, hit := Match([]Entry{numEntry}, scope,
		"user: translate the number 43 into french words please now", 0.5, now); hit {
		t.Fatal("numeric-difference prompt matched")
	}
	// Negation guard.
	negEntry := entry
	negEntry.PromptText = "user: should i delete the production database backup files today"
	negEntry.ID = EntryID(scope, negEntry.PromptText)
	if _, _, hit := Match([]Entry{negEntry}, scope,
		"user: should i not delete the production database backup files today", 0.5, now); hit {
		t.Fatal("negated prompt matched")
	}
}

func TestSemanticExtractPromptAndEligibility(t *testing.T) {
	body := []byte(`{"model":"m","temperature":0,"messages":[
		{"role":"system","content":"be terse"},
		{"role":"user","content":"explain gravity to a child please"}]}`)
	prompt, ok := ExtractPrompt(body)
	if !ok || !strings.Contains(prompt.Text, "explain gravity") ||
		strings.Contains(prompt.Text, "be terse") {
		t.Fatalf("prompt = %+v ok=%v", prompt, ok)
	}
	if eligible, reason := prompt.Eligible(false); !eligible {
		t.Fatalf("should be eligible: %s", reason)
	}
	other, _ := ExtractPrompt([]byte(`{"messages":[
		{"role":"system","content":"be verbose"},
		{"role":"user","content":"explain gravity to a child please"}]}`))
	if other.SystemHash == prompt.SystemHash {
		t.Fatal("different system prompts must hash differently")
	}

	cases := map[string]string{
		"streaming":     `{"stream":true,"messages":[{"role":"user","content":"explain gravity to a child please"}]}`,
		"hot":           `{"temperature":0.9,"messages":[{"role":"user","content":"explain gravity to a child please"}]}`,
		"tools":         `{"tools":[{"type":"function"}],"messages":[{"role":"user","content":"explain gravity to a child please"}]}`,
		"cache_control": `{"messages":[{"role":"user","content":[{"type":"text","text":"explain gravity to a child please","cache_control":{"type":"ephemeral"}}]}]}`,
		"image":         `{"messages":[{"role":"user","content":[{"type":"image_url","image_url":{"url":"x"}},{"type":"text","text":"explain gravity to a child please"}]}]}`,
		"short":         `{"messages":[{"role":"user","content":"hi there"}]}`,
	}
	for name, raw := range cases {
		p, ok := ExtractPrompt([]byte(raw))
		if !ok {
			t.Errorf("%s: extract failed", name)
			continue
		}
		if eligible, _ := p.Eligible(false); eligible {
			t.Errorf("%s: should be ineligible", name)
		}
	}
	// cache_control is allowed in explicit prompt-cache mode.
	p, _ := ExtractPrompt([]byte(cases["cache_control"]))
	if eligible, reason := p.Eligible(true); !eligible {
		t.Fatalf("prompt-cache mode should allow cache_control: %s", reason)
	}
	// Anthropic shape: top-level system blocks.
	anthropic, ok := ExtractPrompt([]byte(`{"system":[{"type":"text","text":"be terse"}],
		"messages":[{"role":"user","content":"explain gravity to a child please"}]}`))
	if !ok || anthropic.SystemHash != prompt.SystemHash {
		t.Fatalf("anthropic prompt = %+v ok=%v", anthropic, ok)
	}
	// Generation parameters isolate entries: same prompt, different
	// max_tokens or response_format must not share a cached answer.
	limited, _ := ExtractPrompt([]byte(`{"temperature":0,"max_tokens":10,"messages":[
		{"role":"system","content":"be terse"},
		{"role":"user","content":"explain gravity to a child please"}]}`))
	if limited.ParamsHash == prompt.ParamsHash {
		t.Fatal("max_tokens must change the params hash")
	}
	same, _ := ExtractPrompt(body)
	if same.ParamsHash != prompt.ParamsHash {
		t.Fatal("identical params must hash equally")
	}
}

func TestPromptCachePrefixHashStableUpToBreakpoint(t *testing.T) {
	a := []byte(`{"model":"m","system":[{"type":"text","text":"long shared instructions here","cache_control":{"type":"ephemeral"}}],
		"messages":[{"role":"user","content":"first question"}]}`)
	b := []byte(`{"model":"m","system":[{"type":"text","text":"long shared instructions here","cache_control":{"type":"ephemeral"}}],
		"messages":[{"role":"user","content":"a completely different follow-up question"}]}`)
	hashA, tokensA, freshA, okA := PrefixHash(a)
	hashB, _, _, okB := PrefixHash(b)
	if !okA || !okB || hashA != hashB {
		t.Fatalf("same prefix must hash equally: %q %q ok=%v/%v", hashA, hashB, okA, okB)
	}
	if tokensA <= 0 {
		t.Fatalf("prefix tokens = %d", tokensA)
	}
	if freshA != DefaultPromptCacheFreshFor {
		t.Fatalf("default freshFor = %v", freshA)
	}
	// Changing only the ttl keeps the prefix identity but extends
	// the assumed warm window.
	ttlBody := []byte(`{"model":"m","system":[{"type":"text","text":"long shared instructions here","cache_control":{"type":"ephemeral","ttl":"1h"}}],
		"messages":[{"role":"user","content":"first question"}]}`)
	hashTTL, _, freshTTL, okTTL := PrefixHash(ttlBody)
	if !okTTL || hashTTL != hashA || freshTTL != time.Hour {
		t.Fatalf("ttl prefix hash=%q fresh=%v ok=%v", hashTTL, freshTTL, okTTL)
	}
	if !HasCacheControl(a) || HasCacheControl([]byte(`{"messages":[{"role":"user","content":"cache_control is a word here"}]}`)) {
		t.Fatal("HasCacheControl misdetected")
	}
	changed := []byte(`{"model":"m","system":[{"type":"text","text":"different instructions entirely","cache_control":{"type":"ephemeral"}}],
		"messages":[{"role":"user","content":"first question"}]}`)
	hashC, _, _, _ := PrefixHash(changed)
	if hashC == hashA {
		t.Fatal("different prefix hashed equally")
	}
	if _, _, _, ok := PrefixHash([]byte(`{"messages":[{"role":"user","content":"hi"}]}`)); ok {
		t.Fatal("no cache_control must report ok=false")
	}
	// Breakpoint inside messages: later turns do not change the hash.
	m1 := []byte(`{"messages":[{"role":"user","content":[{"type":"text","text":"shared context","cache_control":{"type":"ephemeral"}}]},
		{"role":"user","content":"question one"}]}`)
	m2 := []byte(`{"messages":[{"role":"user","content":[{"type":"text","text":"shared context","cache_control":{"type":"ephemeral"}}]},
		{"role":"user","content":"question two is different"}]}`)
	h1, _, _, _ := PrefixHash(m1)
	h2, _, _, _ := PrefixHash(m2)
	if h1 == "" || h1 != h2 {
		t.Fatalf("message breakpoint hashes differ: %q %q", h1, h2)
	}
}

func TestIdempotencyRequestHashCanonical(t *testing.T) {
	a := RequestHash([]byte(`{"model":"m","messages":[{"role":"user","content":"hi"}]}`))
	b := RequestHash([]byte(`{"messages":[{"content":"hi","role":"user"}],"model":"m"}`))
	c := RequestHash([]byte(`{"model":"m","messages":[{"role":"user","content":"bye"}]}`))
	if a != b {
		t.Fatal("key order must not change the request hash")
	}
	if a == c {
		t.Fatal("different body hashed equally")
	}
	if IdempotencyScopeKey("caller1", "k") == IdempotencyScopeKey("caller2", "k") {
		t.Fatal("idempotency scope must isolate callers")
	}
	// Large integers must not collide through float64 decoding.
	big1 := RequestHash([]byte(`{"seed":9007199254740993}`))
	big2 := RequestHash([]byte(`{"seed":9007199254740992}`))
	if big1 == big2 {
		t.Fatal("large-integer bodies hashed equally")
	}
}
