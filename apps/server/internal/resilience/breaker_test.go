package resilience

import (
	"testing"
	"time"
)

func TestProviderCircuitOpensAndModelLockoutIsSeparate(t *testing.T) {
	b := New()
	now := time.Unix(1_700_000_000, 0)
	for i := 0; i < providerFailures-1; i++ {
		b.Failure("openai", "openai/gpt", 500, false, now)
	}
	open, _ := b.Open("openai", "openai/other", now)
	if open {
		t.Fatal("opened too early")
	}
	b.Failure("openai", "openai/gpt", 500, false, now)
	open, reason := b.Open("openai", "openai/gpt", now)
	if !open || reason == "" {
		t.Fatalf("provider circuit = %v %q", open, reason)
	}
	open, reason = b.Open("openai", "openai/other", now)
	if !open {
		t.Fatal("provider circuit should cover every model")
	}
	b.Success("openai", "openai/gpt")
	open, _ = b.Open("openai", "openai/gpt", now)
	if open {
		t.Fatal("success should close the circuit")
	}

	for i := 0; i < modelFailures; i++ {
		b.Failure("other", "other/m", 429, false, now)
	}
	open, reason = b.Open("other", "other/m", now)
	if !open || reason == "" {
		t.Fatal("model should lock")
	}
	open, _ = b.Open("other", "other/n", now)
	if open {
		t.Fatal("a model lockout must not block the provider")
	}
	open, _ = b.Open("other", "other/m", now.Add(modelLockFor+time.Second))
	if open {
		t.Fatal("lockout should expire")
	}
}
