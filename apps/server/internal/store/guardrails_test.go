package store

import (
	"path/filepath"
	"testing"

	"airoute/server/internal/guardrails"
	"airoute/server/internal/secret"
)

func TestGuardrailSettingsAndOverrides(t *testing.T) {
	dir := t.TempDir()
	key, err := secret.LoadKey(dir)
	if err != nil {
		t.Fatal(err)
	}
	s, err := Open(filepath.Join(dir, "airoute.db"), key)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	cfg, err := s.GuardrailSettings()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MaskPIIRequest || cfg.MaskCredentialsRequest || cfg.InjectionMode != "warn" {
		t.Fatalf("defaults = %+v, want masking off and injection warn", cfg)
	}

	cfg.MaskPIIRequest = true
	if _, err := s.SaveGuardrailSettings(cfg); err != nil {
		t.Fatal(err)
	}
	bad := cfg
	bad.InjectionMode = "bogus"
	if _, err := s.SaveGuardrailSettings(bad); err == nil {
		t.Fatal("bogus injection mode accepted")
	}

	block := "block"
	if _, err := s.SaveGuardrailKeyOverride("key-1", guardrails.Override{InjectionMode: &block}); err != nil {
		t.Fatal(err)
	}
	maskCreds := true
	if _, err := s.SaveGuardrailComboOverride("team", guardrails.Override{MaskCredentialsRequest: &maskCreds}); err != nil {
		t.Fatal(err)
	}

	resolved, err := s.ResolveGuardrails("key-1", "fallback/team")
	if err != nil {
		t.Fatal(err)
	}
	if !resolved.MaskPIIRequest || resolved.InjectionMode != "block" || !resolved.MaskCredentialsRequest {
		t.Fatalf("resolved = %+v, want global+key+combo merged", resolved)
	}
	// Combo override wins over key override.
	warn := "warn"
	if _, err := s.SaveGuardrailComboOverride("team", guardrails.Override{InjectionMode: &warn}); err != nil {
		t.Fatal(err)
	}
	resolved, err = s.ResolveGuardrails("key-1", "team")
	if err != nil {
		t.Fatal(err)
	}
	if resolved.InjectionMode != "warn" {
		t.Fatalf("combo override did not win: %+v", resolved)
	}
	if err := s.DeleteGuardrailComboOverride("team"); err != nil {
		t.Fatal(err)
	}
	if _, present, err := s.GuardrailComboOverride("team"); err != nil || present {
		t.Fatalf("override still present: %v %v", present, err)
	}
}
