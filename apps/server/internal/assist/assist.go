// Package assist holds optional, local prompt helpers. All of them are off until Settings says otherwise.
package assist

import (
	"bytes"
	"context"
	"encoding/json"
	"sort"
	"strings"
	"unicode"
)

// KnownMode reports whether mode is a compression mode the router knows.
// llmlingua and omniglyph need an optional sidecar (see engines.go); their
// model weights are never bundled.
func KnownMode(mode string) bool {
	mode = strings.TrimSpace(mode)
	if mode == "" {
		return true
	}
	for _, known := range Modes {
		if mode == known {
			return true
		}
	}
	return false
}

// Apply rewrites text message parts. Tool calls, images, and unknown JSON stay as they are.
func Apply(body []byte, mode string) []byte {
	mode = strings.TrimSpace(mode)
	if mode == "" || mode == "off" {
		return body
	}
	return rewriteMessages(body, mode)
}

// Rewrite is the plain-text form of a compression mode, used by the preview page.
func Rewrite(text, mode string) string {
	switch strings.TrimSpace(mode) {
	case "", "off":
		return text
	case "light":
		return squeeze(text)
	case "caveman":
		return caveman(squeeze(text))
	case "dedup":
		return dedupLines(text)
	case "headroom":
		return headroomLocal(text)
	case "llmlingua":
		// Synchronous form: heuristic pruning. RewriteE prefers the sidecar.
		return pruneTokens(text, 0.5)
	case "omniglyph":
		// Context-as-image needs the sidecar; no honest text fallback.
		return text
	case "rtk":
		return dropShell(squeeze(text))
	case "terse":
		return clipRunes(caveman(squeeze(text)), 2000)
	case "ultra":
		return clipRunes(caveman(squeeze(dedupLines(text))), 800)
	default:
		return text
	}
}

// Light collapses repeated whitespace in text message parts.
// Tool calls, images, and unknown JSON are left alone.
func Light(body []byte) []byte {
	return Apply(body, "light")
}

func rewriteMessages(body []byte, mode string) []byte {
	var parsed map[string]any
	if err := json.Unmarshal(body, &parsed); err != nil {
		return body
	}
	changed := false
	if messages, ok := parsed["messages"].([]any); ok {
		for _, item := range messages {
			message, ok := item.(map[string]any)
			if !ok {
				continue
			}
			next, ok := rewriteContent(message["content"], mode)
			if ok {
				message["content"] = next
				changed = true
			}
		}
	}
	if system, ok := parsed["system"].(string); ok {
		next := rewriteEngine(system, mode)
		if next != system {
			parsed["system"] = next
			changed = true
		}
	}
	if !changed {
		return body
	}
	out, err := json.Marshal(parsed)
	if err != nil {
		return body
	}
	return out
}

func squeeze(text string) string {
	var b strings.Builder
	b.Grow(len(text))
	space := false
	for _, r := range text {
		if unicode.IsSpace(r) {
			if r == '\n' {
				b.WriteByte('\n')
				space = false
				continue
			}
			if !space {
				b.WriteByte(' ')
				space = true
			}
			continue
		}
		space = false
		b.WriteRune(r)
	}
	return strings.TrimSpace(b.String())
}

func caveman(text string) string {
	drop := map[string]bool{
		"a": true, "an": true, "the": true, "really": true, "just": true, "please": true,
		"very": true, "basically": true, "actually": true, "that": true, "this": true,
	}
	parts := strings.Fields(text)
	kept := make([]string, 0, len(parts))
	for _, part := range parts {
		word := strings.Trim(strings.ToLower(part), ".,;:!?")
		if drop[word] {
			continue
		}
		kept = append(kept, part)
	}
	return strings.Join(kept, " ")
}

func dedupLines(text string) string {
	seen := map[string]bool{}
	var b strings.Builder
	for _, line := range strings.Split(text, "\n") {
		key := strings.TrimSpace(line)
		if key != "" && seen[key] {
			continue
		}
		if key != "" {
			seen[key] = true
		}
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(line)
	}
	return strings.TrimSpace(b.String())
}

func dropShell(text string) string {
	var b strings.Builder
	for _, line := range strings.Split(text, "\n") {
		trim := strings.TrimSpace(line)
		if strings.HasPrefix(trim, "$ ") || strings.HasPrefix(trim, "> ") || strings.HasPrefix(trim, "# ") {
			continue
		}
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(line)
	}
	return strings.TrimSpace(b.String())
}

func rewriteContent(content any, mode string) (any, bool) {
	if text, ok := content.(string); ok {
		next := rewriteEngine(text, mode)
		return next, next != text
	}
	parts, ok := content.([]any)
	if !ok {
		return content, false
	}
	changed := false
	for _, part := range parts {
		item, ok := part.(map[string]any)
		if !ok {
			continue
		}
		text, ok := item["text"].(string)
		if !ok {
			continue
		}
		next := rewriteEngine(text, mode)
		if next != text {
			item["text"] = next
			changed = true
		}
	}
	return parts, changed
}

// headroom keeps code fences, the opening and closing sentences, and the
// sentences with the most specific tokens. Repeated log lines collapse.
func headroom(text string) string {
	text = collapseRepeats(text)
	fences, stripped := liftFences(text)
	parts := sentences(stripped)
	if len(parts) <= 3 && len(fences) == 0 {
		return clipRunes(squeeze(text), 8000)
	}
	keep := map[int]bool{0: true}
	if len(parts) > 1 {
		keep[len(parts)-1] = true
	}
	type scored struct {
		index int
		score int
	}
	ranks := make([]scored, 0, len(parts))
	for i, part := range parts {
		if keep[i] {
			continue
		}
		ranks = append(ranks, scored{index: i, score: sentenceScore(part)})
	}
	sort.SliceStable(ranks, func(i, j int) bool { return ranks[i].score > ranks[j].score })
	budget := 2400
	used := 0
	for i, part := range parts {
		if keep[i] {
			used += len(part)
		}
	}
	for _, rank := range ranks {
		if used >= budget {
			break
		}
		keep[rank.index] = true
		used += len(parts[rank.index])
	}
	var b strings.Builder
	for i, part := range parts {
		if !keep[i] {
			continue
		}
		if b.Len() > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(strings.TrimSpace(part))
	}
	out := b.String()
	if len(fences) > 0 {
		out = strings.TrimSpace(out + "\n" + strings.Join(fences, "\n"))
	}
	return clipRunes(out, 8000)
}

func collapseRepeats(text string) string {
	lines := strings.Split(text, "\n")
	var b strings.Builder
	for i := 0; i < len(lines); {
		j := i + 1
		for j < len(lines) && strings.TrimSpace(lines[j]) == strings.TrimSpace(lines[i]) && strings.TrimSpace(lines[i]) != "" {
			j++
		}
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(lines[i])
		if j-i > 2 {
			b.WriteString(" (x")
			b.WriteString(itoa(j - i))
			b.WriteByte(')')
		} else if j-i == 2 {
			b.WriteByte('\n')
			b.WriteString(lines[i])
		}
		i = j
	}
	return b.String()
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var digits [12]byte
	i := len(digits)
	for n > 0 {
		i--
		digits[i] = byte('0' + n%10)
		n /= 10
	}
	return string(digits[i:])
}

func liftFences(text string) (fences []string, rest string) {
	var b strings.Builder
	for {
		start := strings.Index(text, "```")
		if start < 0 {
			b.WriteString(text)
			break
		}
		b.WriteString(text[:start])
		restText := text[start+3:]
		end := strings.Index(restText, "```")
		if end < 0 {
			fences = append(fences, text[start:])
			break
		}
		fences = append(fences, text[start:start+3+end+3])
		text = restText[end+3:]
	}
	return fences, b.String()
}

func sentences(text string) []string {
	text = squeeze(text)
	if text == "" {
		return nil
	}
	var parts []string
	var b strings.Builder
	for _, r := range text {
		b.WriteRune(r)
		if r == '.' || r == '!' || r == '?' || r == '\n' {
			part := strings.TrimSpace(b.String())
			if part != "" {
				parts = append(parts, part)
			}
			b.Reset()
		}
	}
	if tail := strings.TrimSpace(b.String()); tail != "" {
		parts = append(parts, tail)
	}
	return parts
}

func sentenceScore(text string) int {
	score := 0
	seen := map[string]bool{}
	for _, word := range strings.Fields(text) {
		key := strings.ToLower(strings.Trim(word, ".,;:!?\"'`()[]"))
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		score++
		for _, r := range key {
			if r >= '0' && r <= '9' {
				score += 2
				break
			}
		}
		if strings.Contains(key, "/") || strings.Contains(key, "_") || strings.Contains(key, ".") {
			score += 2
		}
	}
	return score
}

func clipRunes(text string, max int) string {
	if max <= 0 {
		return ""
	}
	runes := []rune(text)
	if len(runes) <= max {
		return text
	}
	return strings.TrimSpace(string(runes[:max])) + "…"
}

// PrependSystem inserts a system message when one should be remembered.
func PrependSystem(body []byte, note string) []byte {
	note = strings.TrimSpace(note)
	if note == "" {
		return body
	}
	var parsed map[string]any
	if err := json.Unmarshal(body, &parsed); err != nil {
		return body
	}
	messages, ok := parsed["messages"].([]any)
	if !ok {
		return body
	}
	system := map[string]any{"role": "system", "content": note}
	parsed["messages"] = append([]any{system}, messages...)
	out, err := json.Marshal(parsed)
	if err != nil {
		return body
	}
	return out
}

// PrependAnthropicSystem adds a note to the top-level system field.
func PrependAnthropicSystem(body []byte, note string) []byte {
	note = strings.TrimSpace(note)
	if note == "" {
		return body
	}
	var parsed map[string]any
	if err := json.Unmarshal(body, &parsed); err != nil {
		return body
	}
	system, _ := parsed["system"].(string)
	if system == "" {
		parsed["system"] = note
	} else if !strings.Contains(system, note) {
		parsed["system"] = note + "\n" + system
	} else {
		return body
	}
	out, err := json.Marshal(parsed)
	if err != nil {
		return body
	}
	return out
}

// StreamAsked reports whether the chat body sets stream true.
func StreamAsked(body []byte) bool {
	var meta struct {
		Stream bool `json:"stream"`
	}
	_ = json.Unmarshal(body, &meta)
	return meta.Stream
}

// SameJSON reports whether two JSON documents match, ignoring object key order.
func SameJSON(a, b []byte) bool {
	var left, right any
	if json.Unmarshal(a, &left) != nil || json.Unmarshal(b, &right) != nil {
		return bytes.Equal(a, b)
	}
	leftRaw, _ := json.Marshal(left)
	rightRaw, _ := json.Marshal(right)
	return bytes.Equal(leftRaw, rightRaw)
}

// rewriteEngine runs sidecar-backed modes through the shared compressor and
// fails open (original text) when a configured sidecar errors mid-chat, the
// same fail-open policy OmniRoute uses for these engines. The preview API
// surfaces the error instead.
func rewriteEngine(text, mode string) string {
	switch mode {
	case "headroom", "llmlingua", "omniglyph":
		out, _, err := shared.RewriteE(context.Background(), text, mode, 0)
		if err != nil {
			return text
		}
		return out
	default:
		return Rewrite(text, mode)
	}
}
