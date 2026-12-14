package cachex

import (
	"math"
	"testing"
	"time"
)

// Audit expansion: tokenizer/similarity edges, settings boundaries, prompt
// extraction isolation, eligibility reasons, and match guards.

func TestAuditTokensAndSimilarity(t *testing.T) {
	got := Tokens("Hello, WORLD! foo-bar 42 café")
	want := []string{"hello", "world", "foo", "bar", "42", "café"}
	// Combining marks (Mn/Mc) stay in the token: Bengali vowel signs
	// and virama must not split a word into bare consonants.
	if got := Tokens("বাংলার মানুষ কেমন আছেন"); len(got) != 4 || got[0] != "বাংলার" || got[1] != "মানুষ" {
		t.Errorf("Bengali Tokens = %q, want [বাংলার মানুষ কেমন আছেন] as 4 tokens", got)
	}
	if got := Tokens("cafe\u0301 nai\u0308ve"); len(got) != 2 || got[0] != "cafe\u0301" {
		t.Errorf("decomposed-accent Tokens = %q, want 2 tokens keeping the marks", got)
	}
	if got := Tokens("\u09beabc"); len(got) != 1 || got[0] != "abc" {
		t.Errorf("leading-mark Tokens = %q, want [abc]", got)
	}
	if len(got) != len(want) {
		t.Fatalf("Tokens = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("Tokens[%d] = %q, want %q", i, got[i], want[i])
		}
	}
	if Tokens("  !!!  ") != nil {
		t.Error("punctuation-only text should tokenize to nothing")
	}

	if s := Similarity("the quick brown fox", "the quick brown fox"); math.Abs(s-1) > 1e-9 {
		t.Errorf("identical similarity = %v, want 1", s)
	}
	if s := Similarity("alpha beta", "gamma delta"); s != 0 {
		t.Errorf("disjoint similarity = %v, want 0", s)
	}
	if s := Similarity("", "alpha"); s != 0 {
		t.Errorf("empty similarity = %v, want 0", s)
	}
	near := Similarity("how do i reset my password today", "how do i reset my password")
	far := Similarity("how do i reset my password today", "best pizza toppings in town")
	if near <= far {
		t.Errorf("near %v should beat far %v", near, far)
	}
}

func TestAuditSettingsNormalizeBoundaries(t *testing.T) {
	// Zero numeric values fill defaults. The Enabled booleans are taken
	// as given (false is a real choice; the HTTP PUT merges over the
	// current settings before normalizing).
	got, err := Settings{}.Normalize()
	want := DefaultSettings()
	want.PromptCache.Enabled = false
	want.Idempotency.Enabled = false
	if err != nil || got != want {
		t.Errorf("zero settings = %+v, %v; want %+v", got, err, want)
	}
	bad := []Settings{
		{SemanticCache: SemanticSettings{Threshold: 0.49}},
		{SemanticCache: SemanticSettings{Threshold: 1.01}},
		{SemanticCache: SemanticSettings{TTLSec: 29}},
		{SemanticCache: SemanticSettings{TTLSec: 86401}},
		{SemanticCache: SemanticSettings{MaxEntries: -1}},
		{SemanticCache: SemanticSettings{MaxEntries: 100001}},
		{Idempotency: IdempotencySettings{TTLSec: 59}},
		{Idempotency: IdempotencySettings{TTLSec: 604801}},
	}
	for _, s := range bad {
		if _, err := s.Normalize(); err == nil {
			t.Errorf("Normalize(%+v) accepted, want error", s)
		}
	}
	edge := Settings{
		SemanticCache: SemanticSettings{Enabled: true, Threshold: 0.5, TTLSec: 30, MaxEntries: 1},
		Idempotency:   IdempotencySettings{Enabled: true, TTLSec: 60},
	}
	if _, err := edge.Normalize(); err != nil {
		t.Errorf("boundary settings rejected: %v", err)
	}
}

func TestAuditExtractPromptIsolation(t *testing.T) {
	a, ok := ExtractPrompt([]byte(`{"system":"be terse","temperature":0.1,"messages":[{"role":"user","content":"hello there friend"}]}`))
	if !ok {
		t.Fatal("anthropic-style body not extracted")
	}
	b, _ := ExtractPrompt([]byte(`{"system":"be verbose","temperature":0.1,"messages":[{"role":"user","content":"hello there friend"}]}`))
	if a.SystemHash == b.SystemHash {
		t.Error("different system prompts must not share a scope hash")
	}
	c, _ := ExtractPrompt([]byte(`{"system":"be terse","temperature":0.1,"max_tokens":50,"messages":[{"role":"user","content":"hello there friend"}]}`))
	if a.ParamsHash == c.ParamsHash {
		t.Error("different max_tokens must not share a params hash")
	}
	if _, ok := ExtractPrompt([]byte(`not json`)); ok {
		t.Error("invalid JSON extracted")
	}
	if _, ok := ExtractPrompt([]byte(`{"messages":[{"role":"system","content":"only system"}]}`)); ok {
		t.Error("system-only body extracted as a prompt")
	}
	tool, ok := ExtractPrompt([]byte(`{"messages":[{"role":"user","content":"hi there you"},{"role":"tool","content":"result"}]}`))
	if !ok || !tool.HasTools {
		t.Errorf("tool-role history not flagged: %+v", tool)
	}
}

func TestAuditPromptEligibleReasons(t *testing.T) {
	temp := 0.7
	long := "one two three four five"
	cases := []struct {
		prompt Prompt
		mode   bool
		reason string
	}{
		{Prompt{Text: long, Stream: true}, false, "streaming request"},
		{Prompt{Text: long, Temperature: &temp}, false, "temperature above 0.2"},
		{Prompt{Text: long, HasTools: true}, false, "tools present"},
		{Prompt{Text: long, HasCacheControl: true}, false, "cache_control present"},
		{Prompt{Text: long, NonText: true}, false, "non-text content"},
		{Prompt{Text: "too short"}, false, "prompt too short"},
	}
	for _, tc := range cases {
		if ok, reason := tc.prompt.Eligible(tc.mode); ok || reason != tc.reason {
			t.Errorf("Eligible(%+v) = %v %q, want %q", tc.prompt, ok, reason, tc.reason)
		}
	}
	// cache_control is allowed in explicit prompt-cache mode.
	if ok, _ := (Prompt{Text: long, HasCacheControl: true}).Eligible(true); !ok {
		t.Error("prompt-cache mode should allow cache_control")
	}
	if ok, _ := (Prompt{Text: long}).Eligible(false); !ok {
		t.Error("plain long prompt should be eligible")
	}
}

func TestAuditMatchGuardsAndScopeKeys(t *testing.T) {
	now := time.Now()
	scope := ScopeKey("m", "sys", "caller")
	if scope == ScopeKey("m", "sys", "other") || scope == ScopeKey("other", "sys", "caller") {
		t.Error("scope key does not isolate model/caller")
	}
	if EntryID(scope, "Hello, World!") != EntryID(scope, "hello world") {
		t.Error("entry id should be stable under token normalization")
	}
	if IdempotencyScopeKey("caller", "k") == IdempotencyScopeKey("other", "k") {
		t.Error("idempotency scope does not isolate callers")
	}

	entry := func(text string) Entry {
		return Entry{Scope: scope, PromptText: text, Response: "r", ExpiresAt: now.Add(time.Hour)}
	}
	// Number and negation guards reject near-identical prompts whose
	// answer would differ.
	if _, _, ok := Match([]Entry{entry("what is 2 plus 3 exactly please")}, scope,
		"what is 2 plus 4 exactly please", 0.5, now); ok {
		t.Error("numeric difference matched")
	}
	if _, _, ok := Match([]Entry{entry("please delete the old backup files now")}, scope,
		"please do not delete the old backup files now", 0.5, now); ok {
		t.Error("negation difference matched")
	}
	// Expired and other-scope entries never match, even verbatim.
	expired := entry("how do i reset my password today")
	expired.ExpiresAt = now.Add(-time.Minute)
	other := entry("how do i reset my password today")
	other.Scope = ScopeKey("m", "sys", "someone-else")
	if _, _, ok := Match([]Entry{expired, other}, scope,
		"how do i reset my password today", 0.5, now); ok {
		t.Error("expired/other-scope entry matched")
	}
	// Short queries never match.
	if _, _, ok := Match([]Entry{entry("yes ok thanks")}, scope, "yes ok", 0.1, now); ok {
		t.Error("short query matched")
	}
}
