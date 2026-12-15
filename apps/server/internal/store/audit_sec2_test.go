package store

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAuditNodeBaseURLMetadataEncodedForms(t *testing.T) {
	for _, raw := range []string{
		"http://2852039166/latest",            // 169.254.169.254 as one decimal
		"http://0xa9fea9fe/latest",            // hex
		"http://0251.0376.0251.0376/latest",   // octal dotted
		"http://169.254.169.254./latest",      // trailing dot
		"https://metadata.google.internal./x", // trailing dot name
		"http://[0:0:0:0:0:ffff:a9fe:a9fe]/x", // v4-mapped
		"http://[fd00:0ec2:0000:0000:0000:0000:0000:0254]/x",
		"https://100.100.100.200/latest",
	} {
		if _, err := ValidateNodeBaseURL(raw, NodeProtocolOpenAI); err == nil {
			t.Fatalf("metadata base URL accepted: %s", raw)
		}
	}
	// Encoded loopback is still a local server, allowed over http.
	if _, err := ValidateNodeBaseURL("http://2130706433:11434/v1", NodeProtocolOpenAI); err != nil {
		t.Fatalf("encoded loopback rejected: %v", err)
	}
}

func TestAuditCatalogProviderBaseURLValidation(t *testing.T) {
	s := openTestStore(t)
	// Find a catalog provider slug that exists.
	providers, err := s.ListProviders()
	if err != nil || len(providers) == 0 {
		t.Fatalf("providers: %v %d", err, len(providers))
	}
	slug := providers[0].Slug
	for _, raw := range []string{
		"http://169.254.169.254/latest",
		"http://2852039166/latest",
		"http://api.example.com/v1", // cleartext public: key would leak
		"https://user:pass@api.example.com/v1",
		"https://api.example.com/v1?key=secret",
		"ftp://api.example.com/v1",
	} {
		url := raw
		if _, err := s.UpdateProvider(slug, ProviderUpdate{BaseURL: &url}); err == nil {
			t.Fatalf("catalog base URL accepted: %s", raw)
		}
	}
	good := "https://api.example.com/v1"
	if _, err := s.UpdateProvider(slug, ProviderUpdate{BaseURL: &good}); err != nil {
		t.Fatalf("good base URL rejected: %v", err)
	}
	local := "http://127.0.0.1:11434/v1"
	if _, err := s.UpdateProvider(slug, ProviderUpdate{BaseURL: &local}); err != nil {
		t.Fatalf("local base URL rejected: %v", err)
	}
}

func TestAuditRateLimitBurstReservation(t *testing.T) {
	s := openTestStore(t)
	rpm := 2
	created, err := s.CreateRouterKeyWithPolicy("burst", KeyPolicy{RPMLimit: &rpm}, "")
	if err != nil {
		t.Fatal(err)
	}
	// No completed request logs yet: a parallel burst must still be
	// limited by reservations, not only by finished calls.
	if err := s.RejectIfKeyRateLimited(created.ID); err != nil {
		t.Fatalf("first call rejected: %v", err)
	}
	if err := s.RejectIfKeyRateLimited(created.ID); err != nil {
		t.Fatalf("second call rejected: %v", err)
	}
	if err := s.RejectIfKeyRateLimited(created.ID); !errors.Is(err, ErrKeyRateLimit) {
		t.Fatalf("third burst call not rate limited: %v", err)
	}
}

func TestAuditSyncExportScrubsURLCredentials(t *testing.T) {
	s := openTestStore(t)
	if _, err := s.AddWebhook("https://hooks.example.com/notify?token=supersecrettoken123", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddBookmark("b", "https://user:hunter2pass@example.com/page?api_key=abcdef123456"); err != nil {
		t.Fatal(err)
	}
	raw, err := s.MarshalSyncConfig()
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"supersecrettoken123", "hunter2pass", "abcdef123456"} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("sync bundle leaks %q: %s", secret, raw)
		}
	}
}

func TestAuditBackupSymlinkRefused(t *testing.T) {
	dir := t.TempDir()
	backupDir := filepath.Join(dir, "backups")
	if err := os.MkdirAll(backupDir, 0o700); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(dir, "outside.db")
	if err := os.WriteFile(outside, []byte("SQLite format 3\x00payload"), 0o600); err != nil {
		t.Fatal(err)
	}
	id := "wowrouter-20260101T000000Z-abcdef"
	if err := os.Symlink(outside, filepath.Join(backupDir, id+".db")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if _, err := BackupPath(dir, id); err == nil {
		t.Fatal("symlinked backup accepted")
	}
	listed, err := ListBackups(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range listed {
		if item.ID == id {
			t.Fatal("symlinked backup listed")
		}
	}
}
