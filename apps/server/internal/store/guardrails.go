package store

import (
	"encoding/json"
	"strings"

	"airoute/server/internal/guardrails"
)

// Guardrail settings live in app_settings as JSON rows:
//
//	guardrails_settings        global guardrails.Config
//	guardrails_key:<keyID>     per-router-key guardrails.Override
//	guardrails_combo:<name>    per-combo guardrails.Override
//
// A missing global row means the env-backed defaults (injection warn,
// masking opt-in). Overrides merge field-by-field over the global config;
// combo overrides win over key overrides.
const (
	settingGuardrails      = "guardrails_settings"
	settingGuardrailsKey   = "guardrails_key:"
	settingGuardrailsCombo = "guardrails_combo:"
)

// GuardrailSettings returns the stored global config, or defaults.
func (s *Store) GuardrailSettings() (guardrails.Config, error) {
	raw, err := s.setting(settingGuardrails)
	if err != nil || raw == "" {
		return guardrails.DefaultConfig(), err
	}
	out := guardrails.DefaultConfig()
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return guardrails.DefaultConfig(), nil
	}
	return out, nil
}

// SaveGuardrailSettings validates and stores the global config.
func (s *Store) SaveGuardrailSettings(in guardrails.Config) (guardrails.Config, error) {
	if err := in.Validate(); err != nil {
		return guardrails.Config{}, errString(err.Error())
	}
	raw, err := json.Marshal(in)
	if err != nil {
		return guardrails.Config{}, err
	}
	if err := s.setSetting(settingGuardrails, string(raw)); err != nil {
		return guardrails.Config{}, err
	}
	return in, nil
}

func (s *Store) guardrailOverride(settingKey string) (guardrails.Override, bool, error) {
	raw, err := s.setting(settingKey)
	if err != nil || raw == "" {
		return guardrails.Override{}, false, err
	}
	var out guardrails.Override
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return guardrails.Override{}, false, nil
	}
	return out, true, nil
}

func (s *Store) saveGuardrailOverride(settingKey string, in guardrails.Override) (guardrails.Override, error) {
	if err := guardrails.ValidateOverride(in); err != nil {
		return guardrails.Override{}, errString(err.Error())
	}
	raw, err := json.Marshal(in)
	if err != nil {
		return guardrails.Override{}, err
	}
	if err := s.setSetting(settingKey, string(raw)); err != nil {
		return guardrails.Override{}, err
	}
	return in, nil
}

// GuardrailKeyOverride returns the override for a router key, if any.
func (s *Store) GuardrailKeyOverride(keyID string) (guardrails.Override, bool, error) {
	return s.guardrailOverride(settingGuardrailsKey + keyID)
}

// SaveGuardrailKeyOverride stores a per-key override.
func (s *Store) SaveGuardrailKeyOverride(keyID string, in guardrails.Override) (guardrails.Override, error) {
	if strings.TrimSpace(keyID) == "" {
		return guardrails.Override{}, errString("key id is required")
	}
	return s.saveGuardrailOverride(settingGuardrailsKey+keyID, in)
}

// DeleteGuardrailKeyOverride removes a per-key override.
func (s *Store) DeleteGuardrailKeyOverride(keyID string) error {
	return s.deleteSetting(settingGuardrailsKey + keyID)
}

// GuardrailComboOverride returns the override for a combo name, if any.
func (s *Store) GuardrailComboOverride(name string) (guardrails.Override, bool, error) {
	return s.guardrailOverride(settingGuardrailsCombo + NormalizeComboName(name))
}

// SaveGuardrailComboOverride stores a per-combo override.
func (s *Store) SaveGuardrailComboOverride(name string, in guardrails.Override) (guardrails.Override, error) {
	if NormalizeComboName(name) == "" {
		return guardrails.Override{}, errString("combo name is required")
	}
	return s.saveGuardrailOverride(settingGuardrailsCombo+NormalizeComboName(name), in)
}

// DeleteGuardrailComboOverride removes a per-combo override.
func (s *Store) DeleteGuardrailComboOverride(name string) error {
	return s.deleteSetting(settingGuardrailsCombo + NormalizeComboName(name))
}

// NormalizeComboName maps an asked model reference to a combo name:
// "fallback/team" and "team" both resolve to "team".
func NormalizeComboName(asked string) string {
	name := strings.TrimSpace(asked)
	name = strings.TrimPrefix(name, "fallback/")
	return name
}

// ResolveGuardrails merges global <- key override <- combo override.
func (s *Store) ResolveGuardrails(keyID, asked string) (guardrails.Config, error) {
	cfg, err := s.GuardrailSettings()
	if err != nil {
		return cfg, err
	}
	if keyID != "" {
		if override, ok, err := s.GuardrailKeyOverride(keyID); err != nil {
			return cfg, err
		} else if ok {
			cfg = override.Apply(cfg)
		}
	}
	if name := NormalizeComboName(asked); name != "" {
		if override, ok, err := s.GuardrailComboOverride(name); err != nil {
			return cfg, err
		} else if ok {
			cfg = override.Apply(cfg)
		}
	}
	return cfg, nil
}
