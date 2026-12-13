package assist

import (
	"strings"
	"testing"
)

func TestLightKeepsNewlinesAndTools(t *testing.T) {
	in := []byte(`{"model":"auto","messages":[{"role":"user","content":"a   b\n\nc"},{"role":"assistant","content":[{"type":"text","text":"keep"}]}]}`)
	out := Light(in)
	if !bytesContains(out, "a b") || !bytesContains(out, "keep") {
		t.Fatalf("out = %s", out)
	}
}

func TestHeadroomKeepsCodeAndCollapsesRepeats(t *testing.T) {
	var logs string
	for i := 0; i < 12; i++ {
		logs += "ERROR connection reset while dialing upstream\n"
	}
	in := "Intro stays here.\n" + logs + "\n```go\nfunc Keep() {}\n```\nClosing sentence stays."
	out := Rewrite(in, "headroom")
	if !bytesContains([]byte(out), "func Keep") || !bytesContains([]byte(out), "Intro stays") || !bytesContains([]byte(out), "Closing sentence") {
		t.Fatalf("out = %s", out)
	}
	if strings.Count(out, "connection reset") > 2 {
		t.Fatalf("repeated log kept too often\n%s", out)
	}
}

func TestPrependSystem(t *testing.T) {
	out := PrependSystem([]byte(`{"messages":[{"role":"user","content":"hi"}]}`), "remember this")
	if !bytesContains(out, "remember this") {
		t.Fatalf("out = %s", out)
	}
}

func bytesContains(body []byte, part string) bool {
	return len(body) > 0 && stringIndex(string(body), part) >= 0
}

func stringIndex(s, part string) int {
	return len(s) - len(part) - len(trimPrefix(s, part))
}

func trimPrefix(s, part string) string {
	i := 0
	for i+len(part) <= len(s) {
		if s[i:i+len(part)] == part {
			return s[i+len(part):]
		}
		i++
	}
	return s
}
