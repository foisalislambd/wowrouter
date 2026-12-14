package store

import (
	"path/filepath"
	"testing"

	"airoute/server/internal/secret"
)

func TestSafetySettingsDefaultOffAndValidation(t *testing.T) {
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

	cfg, err := s.SafetySettings()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MitmEnabled || cfg.RelayEnabled || cfg.PluginsEnabled || cfg.ShellEnabled ||
		cfg.RadarEnabled || cfg.RadarShareEnabled || cfg.LocalCLIEnabled {
		t.Fatalf("safety features not off by default: %+v", cfg)
	}
	if cfg.MitmBind != "127.0.0.1" || cfg.MitmPort != 8899 {
		t.Fatalf("MITM defaults = %s:%d, want 127.0.0.1:8899", cfg.MitmBind, cfg.MitmPort)
	}

	// Invalid values are rejected.
	bad := cfg
	bad.ShellAllowBinaries = []string{"relative/echo"}
	if _, err := s.SaveSafetySettings(bad); err == nil {
		t.Fatal("relative shell binary accepted")
	}
	bad = cfg
	bad.RadarShareEnabled = true // no URL
	if _, err := s.SaveSafetySettings(bad); err == nil {
		t.Fatal("radar sharing without URL accepted")
	}
	bad = cfg
	bad.RelayAllowHosts = []string{"https://evil.example/path"}
	if _, err := s.SaveSafetySettings(bad); err == nil {
		t.Fatal("URL as allow host accepted")
	}

	if _, err := s.SaveSafetySettings(SafetySettings{LocalCLIEnabled: true, LocalCLIAllowBinaries: []string{"/usr/bin/true"}}); err == nil {
		t.Fatal("local CLI executors enabled without a panel password")
	}
	if err := s.ConfigurePanelAuth(true, "correct horse", ""); err != nil {
		t.Fatal(err)
	}

	// A valid save round-trips and normalizes.
	cfg.MitmEnabled = true
	cfg.RelayAllowHosts = []string{"API.Example.com", "api.example.com"}
	saved, err := s.SaveSafetySettings(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(saved.RelayAllowHosts) != 1 || saved.RelayAllowHosts[0] != "api.example.com" {
		t.Fatalf("allow hosts not normalized: %v", saved.RelayAllowHosts)
	}
	loaded, err := s.SafetySettings()
	if err != nil {
		t.Fatal(err)
	}
	if !loaded.MitmEnabled || loaded.RelayEnabled {
		t.Fatalf("round-trip mismatch: %+v", loaded)
	}
	if err := s.ConfigurePanelAuth(false, "", "correct horse"); err == nil {
		t.Fatal("panel password removed while MITM is still on")
	}
}
