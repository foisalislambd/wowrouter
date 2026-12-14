// Package cachex holds the local, embedding-free caching helpers:
// lexical (token TF-IDF / cosine) semantic-cache matching, prompt
// extraction and eligibility rules, cache_control prefix hashing, and
// idempotency request hashing.
//
// Honest limits: there is no embedding model here. Similarity is purely
// lexical, so paraphrases with different vocabulary will miss, and two
// prompts that share most words but differ in one critical word can
// score high. The mitigations are a high default threshold (0.92),
// strict scoping (model + system-prompt hash + caller), eligibility
// gates (non-streaming, temperature <= 0.2, no tools, no cache_control,
// minimum token count), and hard guards that reject a match when the
// numeric tokens or negation tokens differ.
package cachex

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
	"unicode"
)

// Settings is the cache configuration persisted as one JSON row in
// app_settings under "cache_settings" (see store/cachex.go).
type Settings struct {
	SemanticCache SemanticSettings    `json:"semanticCache"`
	PromptCache   PromptCacheSettings `json:"promptCache"`
	Idempotency   IdempotencySettings `json:"idempotency"`
}

// SemanticSettings controls the lexical semantic response cache.
// It is off by default: a hit serves a previous response to a merely
// similar prompt, which is a correctness/privacy tradeoff the operator
// must opt into.
type SemanticSettings struct {
	Enabled    bool    `json:"enabled"`
	Threshold  float64 `json:"threshold"`  // cosine similarity, default 0.92
	TTLSec     int     `json:"ttlSec"`     // default 1800
	MaxEntries int     `json:"maxEntries"` // default 1000, oldest evicted
}

// PromptCacheSettings controls cache_control prefix annotation. It is
// on by default because it only records prefix hashes and annotates
// responses with X-WowRouter-Prompt-Cache; it never changes the
// upstream request body.
type PromptCacheSettings struct {
	Enabled bool `json:"enabled"`
}

// IdempotencySettings controls Idempotency-Key replay on chat POSTs.
// It is on by default because it only activates when a client sends an
// Idempotency-Key header, which is an explicit request for replay
// semantics.
type IdempotencySettings struct {
	Enabled bool `json:"enabled"`
	TTLSec  int  `json:"ttlSec"` // default 86400 (24h)
}

// DefaultSettings returns semantic cache off, prompt-cache annotation
// on, and idempotency on with a 24h TTL.
func DefaultSettings() Settings {
	return Settings{
		SemanticCache: SemanticSettings{Enabled: false, Threshold: 0.92, TTLSec: 1800, MaxEntries: 1000},
		PromptCache:   PromptCacheSettings{Enabled: true},
		Idempotency:   IdempotencySettings{Enabled: true, TTLSec: 86400},
	}
}

// Normalize fills zero fields with defaults and validates ranges.
// A zero Threshold/TTLSec/MaxEntries means "use the default", matching
// the merge-over-current PUT contract in the HTTP API.
func (s Settings) Normalize() (Settings, error) {
	d := DefaultSettings()
	if s.SemanticCache.Threshold == 0 {
		s.SemanticCache.Threshold = d.SemanticCache.Threshold
	}
	if s.SemanticCache.Threshold < 0.5 || s.SemanticCache.Threshold > 1 {
		return Settings{}, fmt.Errorf("semanticCache.threshold must be from 0.5 to 1")
	}
	if s.SemanticCache.TTLSec == 0 {
		s.SemanticCache.TTLSec = d.SemanticCache.TTLSec
	}
	if s.SemanticCache.TTLSec < 30 || s.SemanticCache.TTLSec > 86400 {
		return Settings{}, fmt.Errorf("semanticCache.ttlSec must be from 30 to 86400")
	}
	if s.SemanticCache.MaxEntries == 0 {
		s.SemanticCache.MaxEntries = d.SemanticCache.MaxEntries
	}
	if s.SemanticCache.MaxEntries < 1 || s.SemanticCache.MaxEntries > 100000 {
		return Settings{}, fmt.Errorf("semanticCache.maxEntries must be from 1 to 100000")
	}
	if s.Idempotency.TTLSec == 0 {
		s.Idempotency.TTLSec = d.Idempotency.TTLSec
	}
	if s.Idempotency.TTLSec < 60 || s.Idempotency.TTLSec > 604800 {
		return Settings{}, fmt.Errorf("idempotency.ttlSec must be from 60 to 604800")
	}
	return s, nil
}

// Prompt is the cache-relevant view of a chat request body. It covers
// both OpenAI-style bodies (messages with role "system") and
// Anthropic-style bodies (top-level "system" string or blocks).
type Prompt struct {
	// Text is the normalized non-system conversation text, one
	// "role: text" line per message.
	Text string
	// SystemHash isolates entries by system prompt. Two requests with
	// different system prompts never share a semantic entry.
	SystemHash string
	// ParamsHash isolates entries by generation parameters that change
	// the answer shape (temperature, top_p, max_tokens, response_format,
	// seed, stop, ...). Same prompt with different limits or output
	// format never shares an entry.
	ParamsHash string
	// Temperature is nil when the request does not set it. An absent
	// temperature is treated as eligible (the spec gate is an explicit
	// temperature above 0.2); operators who want stricter behaviour
	// should note the upstream default then applies to the first call.
	Temperature *float64
	Stream      bool
	// HasTools is true when tools/functions/tool_choice are present or
	// the history contains tool calls or tool-role messages.
	HasTools bool
	// HasCacheControl is true when any cache_control block is present.
	HasCacheControl bool
	// NonText is true when a message carries non-text parts (images,
	// audio, files) that lexical similarity cannot compare.
	NonText bool
}

// ExtractPrompt parses a chat request body. It returns ok=false when
// the body is not a JSON object with messages.
func ExtractPrompt(body []byte) (Prompt, bool) {
	var root map[string]any
	if err := json.Unmarshal(body, &root); err != nil {
		return Prompt{}, false
	}
	var p Prompt
	if v, ok := root["stream"].(bool); ok {
		p.Stream = v
	}
	if v, ok := root["temperature"].(float64); ok {
		t := v
		p.Temperature = &t
	}
	for _, key := range []string{"tools", "functions", "tool_choice", "function_call"} {
		if v, present := root[key]; present && v != nil {
			p.HasTools = true
		}
	}
	p.HasCacheControl = containsCacheControl(root)

	var systemParts []string
	if sys, present := root["system"]; present {
		text, nonText := contentText(sys)
		if text != "" {
			systemParts = append(systemParts, text)
		}
		if nonText {
			p.NonText = true
		}
	}
	messages, _ := root["messages"].([]any)
	var lines []string
	for _, item := range messages {
		msg, ok := item.(map[string]any)
		if !ok {
			continue
		}
		role, _ := msg["role"].(string)
		if _, present := msg["tool_calls"]; present {
			p.HasTools = true
		}
		if role == "tool" || role == "function" {
			p.HasTools = true
		}
		text, nonText := contentText(msg["content"])
		if nonText {
			p.NonText = true
		}
		if role == "system" || role == "developer" {
			if text != "" {
				systemParts = append(systemParts, text)
			}
			continue
		}
		if strings.TrimSpace(text) == "" {
			continue
		}
		if role == "" {
			role = "user"
		}
		lines = append(lines, role+": "+text)
	}
	if len(lines) == 0 {
		return Prompt{}, false
	}
	p.Text = strings.Join(lines, "\n")
	sum := sha256.Sum256([]byte(strings.Join(systemParts, "\n")))
	p.SystemHash = hex.EncodeToString(sum[:])
	p.ParamsHash = paramsHash(root)
	return p, true
}

// paramsHash hashes the generation parameters that change what a
// correct response looks like, so a cached answer is only replayed
// for a request that asked for the same shape of answer.
func paramsHash(root map[string]any) string {
	params := map[string]any{}
	for _, key := range []string{
		"temperature", "top_p", "top_k", "max_tokens", "max_completion_tokens",
		"n", "seed", "stop", "response_format", "presence_penalty",
		"frequency_penalty", "logit_bias", "logprobs", "top_logprobs",
		"reasoning_effort", "thinking",
	} {
		if value, present := root[key]; present {
			params[key] = value
		}
	}
	canonical, err := json.Marshal(params)
	if err != nil {
		canonical = []byte("{}")
	}
	sum := sha256.Sum256(canonical)
	return hex.EncodeToString(sum[:])
}

// HasCacheControl reports whether a request body carries any
// cache_control block, wherever it is nested.
func HasCacheControl(body []byte) bool {
	var root any
	if err := json.Unmarshal(body, &root); err != nil {
		return false
	}
	return containsCacheControl(root)
}

// contentText extracts text from a string or a list of content parts.
// It reports nonText when a part is not plain text.
func contentText(content any) (string, bool) {
	switch v := content.(type) {
	case string:
		return v, false
	case []any:
		var parts []string
		nonText := false
		for _, item := range v {
			part, ok := item.(map[string]any)
			if !ok {
				nonText = true
				continue
			}
			typ, _ := part["type"].(string)
			switch typ {
			case "text", "input_text", "output_text", "":
				if text, ok := part["text"].(string); ok {
					parts = append(parts, text)
				}
			default:
				nonText = true
			}
		}
		return strings.Join(parts, "\n"), nonText
	case nil:
		return "", false
	default:
		return "", true
	}
}

func containsCacheControl(v any) bool {
	switch value := v.(type) {
	case map[string]any:
		if _, present := value["cache_control"]; present {
			return true
		}
		for _, child := range value {
			if containsCacheControl(child) {
				return true
			}
		}
	case []any:
		for _, child := range value {
			if containsCacheControl(child) {
				return true
			}
		}
	}
	return false
}

// MinTokens is the shortest prompt (in tokens) eligible for semantic
// caching. Very short prompts ("yes", "ok thanks") collide too easily.
const MinTokens = 4

// Eligible reports whether a prompt may use the semantic cache, with a
// short reason when it may not. promptCacheMode allows cache_control
// requests through (the caller is explicitly in prompt-cache mode);
// by default cache_control requests are skipped because the client is
// already managing upstream prompt caching and expects a fresh call.
func (p Prompt) Eligible(promptCacheMode bool) (bool, string) {
	switch {
	case p.Stream:
		return false, "streaming request"
	case p.Temperature != nil && *p.Temperature > 0.2:
		return false, "temperature above 0.2"
	case p.HasTools:
		return false, "tools present"
	case p.HasCacheControl && !promptCacheMode:
		return false, "cache_control present"
	case p.NonText:
		return false, "non-text content"
	case len(Tokens(p.Text)) < MinTokens:
		return false, "prompt too short"
	}
	return true, ""
}

// Tokens normalizes text into lowercase word/number tokens. Unicode
// letters and digits are kept, so non-English prompts tokenize too.
// Combining marks (Mn/Mc: Bengali vowel signs and virama, Devanagari
// matras, decomposed accents) stay attached to their base letter —
// splitting on them turned "বাংলার" into [ব ল র].
func Tokens(text string) []string {
	var tokens []string
	var cur strings.Builder
	flush := func() {
		if cur.Len() > 0 {
			tokens = append(tokens, cur.String())
			cur.Reset()
		}
	}
	for _, r := range strings.ToLower(text) {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			cur.WriteRune(r)
		case cur.Len() > 0 && unicode.In(r, unicode.Mn, unicode.Mc):
			cur.WriteRune(r)
		default:
			flush()
		}
	}
	flush()
	return tokens
}

func termFreq(tokens []string) map[string]float64 {
	tf := map[string]float64{}
	for _, tok := range tokens {
		tf[tok]++
	}
	if len(tokens) > 0 {
		for tok := range tf {
			tf[tok] /= float64(len(tokens))
		}
	}
	return tf
}

// Similarity is plain TF cosine similarity between two texts, in
// [0, 1]. Match uses TF-IDF over the candidate corpus instead; this
// is the two-document form, useful for tests and previews.
func Similarity(a, b string) float64 {
	return cosine(termFreq(Tokens(a)), termFreq(Tokens(b)))
}

func cosine(a, b map[string]float64) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	if len(a) > len(b) {
		a, b = b, a
	}
	var dot, normA, normB float64
	for tok, va := range a {
		normA += va * va
		if vb, ok := b[tok]; ok {
			dot += va * vb
		}
	}
	for _, vb := range b {
		normB += vb * vb
	}
	if normA == 0 || normB == 0 {
		return 0
	}
	score := dot / (math.Sqrt(normA) * math.Sqrt(normB))
	if score > 1 {
		return 1
	}
	return score
}

// Entry is one stored semantic-cache response.
type Entry struct {
	ID         string
	Scope      string
	Model      string
	SystemHash string
	PromptText string
	Response   string
	CreatedAt  time.Time
	ExpiresAt  time.Time
	Hits       int
}

// ScopeKey isolates semantic entries by model, system prompt, and
// caller. callerHash is a hash of the caller's credential (or a fixed
// bucket for panel/playground traffic) so one API key's cached
// response is never served to another key.
func ScopeKey(model, systemHash, callerHash string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(model) + "\n" + systemHash + "\n" + callerHash))
	return hex.EncodeToString(sum[:])
}

// EntryID is stable for a scope + prompt text, so re-remembering the
// same prompt refreshes the entry instead of duplicating it.
func EntryID(scope, promptText string) string {
	sum := sha256.Sum256([]byte(scope + "\n" + strings.Join(Tokens(promptText), " ")))
	return hex.EncodeToString(sum[:])
}

var negationTokens = map[string]bool{
	"not": true, "no": true, "never": true, "none": true, "without": true,
	"don": true, "doesn": true, "didn": true, "isn": true, "aren": true,
	"wasn": true, "weren": true, "cannot": true, "cant": true, "won": true,
}

// guardsPass rejects matches where a small lexical difference is
// likely to change the answer: different numeric tokens ("2+2" vs
// "2+3") or a negation present on only one side ("do X" vs "do not X").
func guardsPass(queryTokens, entryTokens []string) bool {
	numbers := func(tokens []string) map[string]int {
		out := map[string]int{}
		for _, tok := range tokens {
			if strings.IndexFunc(tok, unicode.IsDigit) >= 0 {
				out[tok]++
			}
		}
		return out
	}
	qn, en := numbers(queryTokens), numbers(entryTokens)
	if len(qn) != len(en) {
		return false
	}
	for tok, n := range qn {
		if en[tok] != n {
			return false
		}
	}
	negated := func(tokens []string) bool {
		for _, tok := range tokens {
			if negationTokens[tok] {
				return true
			}
		}
		return false
	}
	return negated(queryTokens) == negated(entryTokens)
}

// Match finds the best entry in the same scope whose TF-IDF cosine
// similarity to the query text is at least threshold. IDF is computed
// over the candidate corpus in scope plus the query, so words shared
// by every entry in the scope (role markers, boilerplate) weigh less.
// Expired entries and entries from other scopes are ignored even if
// the caller passes them.
func Match(entries []Entry, scope, queryText string, threshold float64, now time.Time) (Entry, float64, bool) {
	queryTokens := Tokens(queryText)
	if len(queryTokens) < MinTokens {
		return Entry{}, 0, false
	}
	type candidate struct {
		entry  Entry
		tokens []string
	}
	var candidates []candidate
	docFreq := map[string]int{}
	for _, entry := range entries {
		if entry.Scope != scope || !entry.ExpiresAt.After(now) {
			continue
		}
		tokens := Tokens(entry.PromptText)
		if len(tokens) == 0 || !guardsPass(queryTokens, tokens) {
			continue
		}
		candidates = append(candidates, candidate{entry, tokens})
		seen := map[string]bool{}
		for _, tok := range tokens {
			if !seen[tok] {
				seen[tok] = true
				docFreq[tok]++
			}
		}
	}
	if len(candidates) == 0 {
		return Entry{}, 0, false
	}
	docs := float64(len(candidates) + 1) // +1 for the query document
	idf := func(tok string) float64 {
		return math.Log((docs+1)/(float64(docFreq[tok])+1)) + 1
	}
	weighted := func(tokens []string) map[string]float64 {
		vec := termFreq(tokens)
		for tok := range vec {
			vec[tok] *= idf(tok)
		}
		return vec
	}
	queryVec := weighted(queryTokens)
	best := Entry{}
	bestScore := 0.0
	for _, cand := range candidates {
		score := cosine(queryVec, weighted(cand.tokens))
		if score > bestScore {
			best, bestScore = cand.entry, score
		}
	}
	if bestScore < threshold {
		return Entry{}, bestScore, false
	}
	return best, bestScore, true
}

// DefaultPromptCacheFreshFor is how long a cache_control prefix is
// assumed warm upstream when the breakpoint carries no ttl. It matches
// the common ephemeral default (5 minutes); a ttl of "1h" on the last
// breakpoint extends it. After this window the prefix is annotated as
// a miss again instead of claiming a hit forever.
const DefaultPromptCacheFreshFor = 5 * time.Minute

// PrefixHash computes a stable hash of the request prefix up to and
// including the last cache_control breakpoint, walking tools, then
// system, then messages in order. The cache_control markers
// themselves are excluded from the hash (they are not content), so
// changing only a ttl does not change the prefix identity. It also
// returns a rough token estimate for that prefix (bytes/4 over its
// text) and how long the upstream prefix cache is assumed warm
// (from the last breakpoint's ttl). ok is false when the body has no
// cache_control block.
func PrefixHash(body []byte) (hash string, prefixTokens int, freshFor time.Duration, ok bool) {
	var root map[string]any
	if err := json.Unmarshal(body, &root); err != nil {
		return "", 0, 0, false
	}
	// Flatten the cacheable regions into ordered segments. A segment
	// is one tool, the system value (or one system block), or one
	// message (or one content block inside a message).
	var segments []any
	appendRegion := func(value any) {
		switch v := value.(type) {
		case []any:
			for _, item := range v {
				if msg, isMap := item.(map[string]any); isMap {
					if _, own := msg["cache_control"]; own {
						segments = append(segments, item)
						continue
					}
					if blocks, isList := msg["content"].([]any); isList && len(blocks) > 0 {
						// Keep role with the first block so a prefix
						// cannot collide across roles.
						for i, block := range blocks {
							if i == 0 {
								segments = append(segments, map[string]any{
									"role": msg["role"], "block": block,
								})
							} else {
								segments = append(segments, block)
							}
						}
						continue
					}
				}
				segments = append(segments, item)
			}
		case nil:
		default:
			segments = append(segments, value)
		}
	}
	appendRegion(root["tools"])
	appendRegion(root["system"])
	appendRegion(root["messages"])

	breakpoint := -1
	for i, segment := range segments {
		if containsCacheControl(segment) {
			breakpoint = i
		}
	}
	if breakpoint < 0 {
		return "", 0, 0, false
	}
	prefix := segments[:breakpoint+1]
	canonical, err := json.Marshal(stripCacheControl(prefix)) // map keys marshal sorted
	if err != nil {
		return "", 0, 0, false
	}
	sum := sha256.Sum256(canonical)
	textBytes := 0
	var measure func(v any)
	measure = func(v any) {
		switch value := v.(type) {
		case string:
			textBytes += len(value)
		case []any:
			for _, child := range value {
				measure(child)
			}
		case map[string]any:
			keys := make([]string, 0, len(value))
			for key := range value {
				keys = append(keys, key)
			}
			sort.Strings(keys)
			for _, key := range keys {
				if key != "cache_control" && key != "type" && key != "role" {
					measure(value[key])
				}
			}
		}
	}
	measure(prefix)
	return hex.EncodeToString(sum[:]), textBytes / 4,
		cacheControlTTL(segments[breakpoint]), true
}

// stripCacheControl deep-copies a decoded JSON value without any
// cache_control keys, for prefix hashing.
func stripCacheControl(v any) any {
	switch value := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(value))
		for key, child := range value {
			if key == "cache_control" {
				continue
			}
			out[key] = stripCacheControl(child)
		}
		return out
	case []any:
		out := make([]any, len(value))
		for i, child := range value {
			out[i] = stripCacheControl(child)
		}
		return out
	default:
		return v
	}
}

// cacheControlTTL reads the ttl of the first cache_control block in a
// segment: "1h" and "5m" are the Anthropic forms; a numeric ttl is
// treated as seconds. Anything else uses the ephemeral default.
func cacheControlTTL(v any) time.Duration {
	switch value := v.(type) {
	case map[string]any:
		if raw, present := value["cache_control"]; present {
			if block, isMap := raw.(map[string]any); isMap {
				switch ttl := block["ttl"].(type) {
				case string:
					if parsed, err := time.ParseDuration(strings.TrimSpace(ttl)); err == nil &&
						parsed > 0 && parsed <= 24*time.Hour {
						return parsed
					}
				case float64:
					if ttl > 0 && ttl <= 86400 {
						return time.Duration(ttl) * time.Second
					}
				}
			}
			return DefaultPromptCacheFreshFor
		}
		// Deterministic walk order for nested blocks.
		keys := make([]string, 0, len(value))
		for key := range value {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			if containsCacheControl(value[key]) {
				return cacheControlTTL(value[key])
			}
		}
	case []any:
		for _, child := range value {
			if containsCacheControl(child) {
				return cacheControlTTL(child)
			}
		}
	}
	return DefaultPromptCacheFreshFor
}

// RequestHash is the canonical hash of a request body for idempotency
// comparison: JSON key order does not matter, everything else does.
// Non-JSON bodies hash as raw bytes.
func RequestHash(body []byte) string {
	// UseNumber keeps integer literals exact: decoding through
	// float64 would make two bodies that differ only in a large
	// integer hash the same and wrongly replay/conflict.
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	var parsed any
	if err := decoder.Decode(&parsed); err == nil && !decoder.More() {
		if canonical, err := json.Marshal(parsed); err == nil {
			sum := sha256.Sum256(canonical)
			return hex.EncodeToString(sum[:])
		}
	}
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}

// IdempotencyScopeKey hashes a client Idempotency-Key together with
// the caller identity, so the raw key is never stored and one
// caller's key cannot replay another caller's response.
func IdempotencyScopeKey(callerHash, key string) string {
	sum := sha256.Sum256([]byte(callerHash + "\n" + key))
	return hex.EncodeToString(sum[:])
}
