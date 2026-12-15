package store

import (
	"errors"
	"testing"
	"time"
)

func TestKeyPolicyScopesAllowlistsExpiryAndRate(t *testing.T) {
	s := openTestStore(t)
	rpm, tpm := 2, 100
	created, err := s.CreateRouterKeyWithPolicy("limited", KeyPolicy{
		Scopes: []string{"chat", "models"}, AllowedModels: []string{"openai/*"},
		AllowedProviders: []string{"openai"}, RPMLimit: &rpm, TPMLimit: &tpm,
	}, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.CheckKeyScope(created.ID, "chat"); err != nil {
		t.Fatal(err)
	}
	if err := s.CheckKeyScope(created.ID, "media"); !errors.Is(err, ErrKeyScope) {
		t.Fatalf("scope err = %v", err)
	}
	policy, err := s.KeyPolicyFor(created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !policy.ModelAllowed("openai/gpt-4o-mini") || policy.ModelAllowed("anthropic/claude") {
		t.Fatalf("model allowlist = %+v", policy.AllowedModels)
	}
	if !policy.ProviderAllowed("openai") || policy.ProviderAllowed("anthropic") {
		t.Fatalf("provider allowlist = %+v", policy.AllowedProviders)
	}
	if _, err := s.CreateRouterKeyWithPolicy("bad", KeyPolicy{Scopes: []string{"nope"}}, ""); err == nil {
		t.Fatal("unknown scope accepted")
	}
	// Rate limits count trailing-minute logs.
	for i := 0; i < 2; i++ {
		if err := s.AddLog(LogInput{Source: "gateway", RouterKeyID: created.ID, ModelID: "openai/gpt-4o-mini", StatusCode: 200, PromptTokens: 10}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.RejectIfKeyRateLimited(created.ID); !errors.Is(err, ErrKeyRateLimit) {
		t.Fatalf("rpm err = %v", err)
	}
	// Expiry blocks authentication.
	past := time.Now().UTC().Add(-time.Hour).Format(time.RFC3339)
	expired, err := s.CreateRouterKeyWithPolicy("old", KeyPolicy{ExpiresAt: &past}, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AuthenticateRouterKey(expired.Secret); !errors.Is(err, ErrKeyExpired) {
		t.Fatalf("expiry err = %v", err)
	}
	// Update replaces policy.
	updated, err := s.UpdateRouterKey(created.ID, "renamed", KeyPolicy{Scopes: []string{"media"}})
	if err != nil {
		t.Fatal(err)
	}
	if updated.Name != "renamed" || len(updated.Scopes) != 1 || updated.RPMLimit != nil {
		t.Fatalf("updated = %+v", updated)
	}
}

func TestKeyTemplates(t *testing.T) {
	s := openTestStore(t)
	rpm := 5
	tpl, err := s.CreateKeyTemplate("coding", KeyPolicy{Scopes: []string{"chat"}, RPMLimit: &rpm})
	if err != nil {
		t.Fatal(err)
	}
	created, err := s.CreateRouterKeyWithPolicy("from-template", KeyPolicy{AllowedModels: []string{"openai/*"}}, tpl.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(created.Scopes) != 1 || created.RPMLimit == nil || *created.RPMLimit != 5 || len(created.AllowedModels) != 1 {
		t.Fatalf("created = %+v", created.KeyPolicy)
	}
	templates, err := s.ListKeyTemplates()
	if err != nil || len(templates) != 1 {
		t.Fatalf("templates = %+v err=%v", templates, err)
	}
	if err := s.DeleteKeyTemplate(tpl.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateRouterKeyWithPolicy("x", KeyPolicy{}, tpl.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted template err = %v", err)
	}
}
