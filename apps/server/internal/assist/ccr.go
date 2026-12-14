package assist

// CCR (compressed-context retrieval): when a plan enables CCR, a large
// original text chunk is stored keyed by its content hash and replaced in
// the outgoing body by a short reference token, <<ccr:hash>>. The original
// stays retrievable (panel API GET /api/compression/ccr/{hash}, MCP tools)
// and Expand substitutes references back, for example before a follow-up
// call that needs the full context again. Chunks expire after a TTL.
//
// The store lives behind the CCRStore interface so this package does not
// import the database package (which imports assist for mode validation).

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"
)

// DefaultCCRTTL is how long a stored CCR chunk lives when a plan does not
// set ccrTtlSeconds.
const DefaultCCRTTL = 24 * time.Hour

// CCRStore is the persistence surface CCR needs. internal/store implements
// it over a lazily created ccr_chunks table.
type CCRStore interface {
	PutCCR(hash, text string, ttl time.Duration) error
	GetCCR(hash string) (string, bool, error)
}

var (
	ccrMu   sync.RWMutex
	ccrSink CCRStore
)

// SetCCRStore registers the process-wide CCR store used by the legacy
// ApplyPlan entry points. Passing nil disables CCR storage (plans then
// compress normally and record a warning). Servers that own a store
// should prefer ApplyPlanCheckedWith, which scopes chunks to that
// server's store instead of whichever server registered last.
func SetCCRStore(store CCRStore) {
	ccrMu.Lock()
	defer ccrMu.Unlock()
	ccrSink = store
}

func currentCCRStore() CCRStore {
	ccrMu.RLock()
	defer ccrMu.RUnlock()
	return ccrSink
}

// CCRHash is the content address of a chunk: the first 32 hex characters
// (128 bits) of its SHA-256.
func CCRHash(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])[:32]
}

// CCRToken renders the reference token left in place of a stored chunk.
func CCRToken(hash string) string { return "<<ccr:" + hash + ">>" }

var ccrTokenPattern = regexp.MustCompile(`<<ccr:([0-9a-f]{32})>>`)

// FindCCRRefs lists the distinct CCR hashes referenced in text, in order.
func FindCCRRefs(text string) []string {
	seen := map[string]bool{}
	var out []string
	for _, match := range ccrTokenPattern.FindAllStringSubmatch(text, -1) {
		if !seen[match[1]] {
			seen[match[1]] = true
			out = append(out, match[1])
		}
	}
	return out
}

// StoreCCRChunk stores one chunk and returns its reference token.
func StoreCCRChunk(store CCRStore, text string, ttl time.Duration) (string, error) {
	if store == nil {
		return "", fmt.Errorf("no CCR store is configured")
	}
	hash := CCRHash(text)
	if err := store.PutCCR(hash, text, ttl); err != nil {
		return "", err
	}
	return CCRToken(hash), nil
}

// applyCCRToSlots replaces eligible text slots at or over the plan's size
// threshold with reference tokens and returns the slots that still need
// pipeline steps. Without a registered store it warns once and leaves the
// text to normal compression (fail-open).
func applyCCRToSlots(slots []textSlot, plan Plan, report *PlanReport, originals map[string]string, store CCRStore) []textSlot {
	if store == nil {
		report.Warnings = append(report.Warnings, "ccr is enabled but no CCR store is registered; chunks were compressed normally instead")
		return slots
	}
	minBytes := plan.ccrMinBytes()
	remaining := make([]textSlot, 0, len(slots))
	for _, slot := range slots {
		if !slot.isText || len(slot.get()) < minBytes {
			remaining = append(remaining, slot)
			continue
		}
		text := slot.get()
		token, err := StoreCCRChunk(store, text, plan.ccrTTL())
		if err != nil {
			report.Warnings = append(report.Warnings, "ccr store failed, chunk compressed normally: "+err.Error())
			remaining = append(remaining, slot)
			continue
		}
		hash := CCRHash(text)
		originals[hash] = text
		report.CCRRefs = append(report.CCRRefs, hash)
		slot.set(token)
		// The reference replaces the chunk; pipeline steps must not
		// rewrite the token itself.
	}
	return remaining
}

// ExpandText replaces every <<ccr:hash>> token in text with its stored
// original. Tokens whose chunk is missing or expired are left in place and
// reported in missing, so callers can fail open or surface the gap.
func ExpandText(text string, store CCRStore) (string, []string, error) {
	refs := FindCCRRefs(text)
	if len(refs) == 0 {
		return text, nil, nil
	}
	if store == nil {
		return text, refs, fmt.Errorf("no CCR store is configured")
	}
	out := text
	var missing []string
	for _, hash := range refs {
		original, ok, err := store.GetCCR(hash)
		if err != nil {
			return text, missing, err
		}
		if !ok {
			missing = append(missing, hash)
			continue
		}
		out = strings.ReplaceAll(out, CCRToken(hash), original)
	}
	return out, missing, nil
}

// Expand replaces CCR tokens inside the text parts of a chat body. It
// parses the body so originals containing quotes or newlines stay valid
// JSON. A non-JSON body is treated as plain text.
func Expand(body []byte, store CCRStore) ([]byte, []string, error) {
	// Scan the parsed text parts, not the raw bytes: a body produced by
	// another JSON encoder may carry the token HTML-escaped
	// (\u003c\u003ccr:...), which only the decoded text reveals.
	var parsed map[string]any
	if err := json.Unmarshal(body, &parsed); err != nil {
		out, missing, err := ExpandText(string(body), store)
		return []byte(out), missing, err
	}
	var missing []string
	seenMissing := map[string]bool{}
	changed := false
	for _, slot := range collectSlots(parsed) {
		if !slot.isText {
			continue
		}
		text := slot.get()
		if len(FindCCRRefs(text)) == 0 {
			continue
		}
		out, slotMissing, err := ExpandText(text, store)
		if err != nil {
			return body, missing, err
		}
		for _, hash := range slotMissing {
			if !seenMissing[hash] {
				seenMissing[hash] = true
				missing = append(missing, hash)
			}
		}
		if out != text {
			slot.set(out)
			changed = true
		}
	}
	if !changed {
		return body, missing, nil
	}
	out, err := marshalBody(parsed)
	if err != nil {
		return body, missing, err
	}
	return out, missing, nil
}
