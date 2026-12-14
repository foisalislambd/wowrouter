package store

import (
	"bytes"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"airoute/server/internal/secret"
)

// Audit expansion: key-policy normalization/allow-list edges, backup id and
// import rejection, provider-node URL/slug validation, one-time challenges,
// and passkey storage. Pure checks run without a database; the rest share
// one store because Open syncs the whole catalog.

func TestAuditNormalizeKeyPolicy(t *testing.T) {
	expires := "2030-01-01T03:00:00+03:00"
	rpm := 10
	got, err := NormalizeKeyPolicy(KeyPolicy{
		Scopes:           []string{" chat ", "chat", "", "models"},
		AllowedModels:    []string{"openai/*", "openai/*"},
		AllowedProviders: []string{" openai "},
		RPMLimit:         &rpm,
		ExpiresAt:        &expires,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Scopes) != 2 || len(got.AllowedModels) != 1 || got.AllowedProviders[0] != "openai" {
		t.Errorf("normalized = %+v", got)
	}
	if got.ExpiresAt == nil || *got.ExpiresAt != "2030-01-01T00:00:00Z" {
		t.Errorf("expiry not converted to UTC: %v", got.ExpiresAt)
	}

	zero, negative := 0, -1.5
	badExpiry := "tomorrow"
	for name, policy := range map[string]KeyPolicy{
		"unknown scope": {Scopes: []string{"admin"}},
		"rpm zero":      {RPMLimit: &zero},
		"tpm zero":      {TPMLimit: &zero},
		"budget neg":    {MonthlyBudgetUSD: &negative},
		"bad expiry":    {ExpiresAt: &badExpiry},
	} {
		if _, err := NormalizeKeyPolicy(policy); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	blank := "  "
	got, err = NormalizeKeyPolicy(KeyPolicy{ExpiresAt: &blank})
	if err != nil || got.ExpiresAt != nil {
		t.Errorf("blank expiry = %+v, %v", got, err)
	}
}

func TestAuditKeyPolicyAllowlists(t *testing.T) {
	open := KeyPolicy{}
	if !open.HasScope("chat") || !open.ModelAllowed("any/model") || !open.ProviderAllowed("any") {
		t.Error("empty policy must be unrestricted (pre-feature keys keep working)")
	}
	policy := KeyPolicy{
		Scopes:           []string{"chat"},
		AllowedModels:    []string{"openai/*", "exact-model", "*"},
		AllowedProviders: []string{"openai"},
	}
	if policy.HasScope("models") || !policy.HasScope("chat") {
		t.Error("scope check wrong")
	}
	if !policy.ModelAllowed("openai/gpt-5") || !policy.ModelAllowed("exact-model") {
		t.Error("model allow-list wrong")
	}
	if policy.ProviderAllowed("anthropic") || !policy.ProviderAllowed("openai") {
		t.Error("provider allow-list wrong")
	}
	wildcardOnly := KeyPolicy{AllowedModels: []string{"openai/*"}}
	if wildcardOnly.ModelAllowed("openai") || wildcardOnly.ModelAllowed("openai2/gpt") {
		t.Error("prefix wildcard matched outside its provider")
	}

	at := "2030-01-01T00:00:00Z"
	expiring := KeyPolicy{ExpiresAt: &at}
	if expiring.Expired(time.Date(2029, 12, 31, 23, 59, 59, 0, time.UTC)) {
		t.Error("expired before its time")
	}
	if !expiring.Expired(time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)) {
		t.Error("not expired at its exact time")
	}
	if open.Expired(time.Now()) {
		t.Error("no-expiry policy reported expired")
	}
}

func TestAuditValidBackupIDAndImportRejection(t *testing.T) {
	for _, id := range []string{
		"wowrouter-20260101T120000Z",
		"wowrouter-20260101T120000Z-abcdef",
	} {
		if !ValidBackupID(id) {
			t.Errorf("valid id %q rejected", id)
		}
	}
	for _, id := range []string{
		"", "../airoute", "wowrouter-20260101", "wowrouter-20260101T120000",
		"wowrouter-20260101T120000Z-ABCDEF", "wowrouter-20260101T120000Z-abcdef.db",
		"other-20260101T120000Z", "wowrouter-20260101T120000Z/../../etc",
	} {
		if ValidBackupID(id) {
			t.Errorf("invalid id %q accepted", id)
		}
	}

	dir := t.TempDir()
	if _, err := ImportBackup(dir, bytes.NewReader(nil), 1024); !errors.Is(err, ErrBackupCorrupt) {
		t.Errorf("empty import = %v", err)
	}
	if _, err := ImportBackup(dir, strings.NewReader("not a sqlite file at all"), 1024); err == nil {
		t.Error("garbage import accepted")
	}
	if _, err := ImportBackup(dir, bytes.NewReader(make([]byte, 2048)), 1024); !errors.Is(err, ErrBackupTooLarge) {
		t.Errorf("oversize import = %v", err)
	}
	if list, err := ListBackups(dir); err != nil || len(list) != 0 {
		t.Errorf("rejected imports left snapshots: %v, %v", list, err)
	}
	if _, err := BackupPath(dir, "../airoute"); !errors.Is(err, ErrInvalidBackupID) {
		t.Errorf("traversal id = %v", err)
	}
	if _, err := BackupPath(dir, "wowrouter-20260101T120000Z-abcdef"); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing backup = %v", err)
	}
	if RestorePending(dir) {
		t.Error("restore pending in a fresh dir")
	}
}

func TestAuditProviderNodeValidation(t *testing.T) {
	for in, want := range map[string]string{
		"openai":               NodeProtocolOpenAI,
		" OpenAI-Compatible ":  NodeProtocolOpenAI,
		"anthropic":            NodeProtocolAnthropic,
		"anthropic-compatible": NodeProtocolAnthropic,
	} {
		got, err := NormalizeNodeProtocol(in)
		if err != nil || got != want {
			t.Errorf("NormalizeNodeProtocol(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	if _, err := NormalizeNodeProtocol("grpc"); err == nil {
		t.Error("unknown protocol accepted")
	}

	good := map[string]string{
		"https://api.example.com/v1/":                 "https://api.example.com/v1",
		"https://api.example.com/v1/chat/completions": "https://api.example.com/v1",
		"http://127.0.0.1:11434/v1":                   "http://127.0.0.1:11434/v1",
		"http://192.168.1.20:8080":                    "http://192.168.1.20:8080",
		"http://ollama:11434":                         "http://ollama:11434",
	}
	for raw, want := range good {
		got, err := ValidateNodeBaseURL(raw, NodeProtocolOpenAI)
		if err != nil || got != want {
			t.Errorf("ValidateNodeBaseURL(%q) = %q, %v; want %q", raw, got, err, want)
		}
	}
	if got, err := ValidateNodeBaseURL("https://api.example.com/v1/messages", NodeProtocolAnthropic); err != nil ||
		got != "https://api.example.com/v1" {
		t.Errorf("anthropic endpoint trim = %q, %v", got, err)
	}
	for _, raw := range []string{
		"", "api.example.com/v1", "ftp://api.example.com",
		"https://user:pass@api.example.com/v1",
		"https://api.example.com/v1?key=1",
		"https://api.example.com/v1#frag",
		"http://api.example.com/v1", // plain http to a public host
		"https://169.254.169.254/latest/meta-data",
		"https://metadata.google.internal/computeMetadata/v1",
		"https://<your-host>/v1",
	} {
		if _, err := ValidateNodeBaseURL(raw, NodeProtocolOpenAI); err == nil {
			t.Errorf("base URL %q accepted", raw)
		}
	}

	if deriveNodeSlug("My Fancy Box!! 2") != "my-fancy-box-2" ||
		deriveNodeSlug("!!!") != "custom" ||
		deriveNodeSlug("--lead and trail--") != "lead-and-trail" {
		t.Error("slug derivation wrong")
	}
	for _, slug := range []string{"a", "fake-box", "fake_box2"} {
		if !validNodeSlug(slug) {
			t.Errorf("slug %q rejected", slug)
		}
	}
	for _, slug := range []string{"", "-lead", "_lead", "Upper", "has space", strings.Repeat("a", 65)} {
		if validNodeSlug(slug) {
			t.Errorf("slug %q accepted", slug)
		}
	}
}

func TestAuditChallengesAndPasskeys(t *testing.T) {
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

	// A challenge redeems exactly once, for its own kind only, and a
	// wrong-kind attempt burns it (no replay probing).
	token, err := s.CreateChallenge("totp-login", "user-1", "challenge-data", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	userID, challenge, err := s.ConsumeChallenge(token, "totp-login")
	if err != nil || userID != "user-1" || challenge != "challenge-data" {
		t.Fatalf("consume = %q %q %v", userID, challenge, err)
	}
	if _, _, err := s.ConsumeChallenge(token, "totp-login"); err == nil {
		t.Error("challenge replayed")
	}
	token, err = s.CreateChallenge("totp-login", "user-1", "", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.ConsumeChallenge(token, "passkey-login"); err == nil {
		t.Error("wrong-kind challenge accepted")
	}
	if _, _, err := s.ConsumeChallenge(token, "totp-login"); err == nil {
		t.Error("wrong-kind attempt did not burn the challenge")
	}
	if _, _, err := s.ConsumeChallenge("", "totp-login"); err == nil {
		t.Error("empty challenge accepted")
	}

	// Passkeys: validation, duplicate rejection, per-user isolation.
	x, y := make([]byte, 32), make([]byte, 32)
	if _, err := s.CreatePasskey("user-1", nil, x, y, 0, ""); err == nil {
		t.Error("empty credential id accepted")
	}
	if _, err := s.CreatePasskey("user-1", []byte("cred"), []byte("short"), y, 0, ""); err == nil {
		t.Error("short public key accepted")
	}
	passkey, err := s.CreatePasskey("user-1", []byte("cred-1"), x, y, 7, "  Laptop  ")
	if err != nil {
		t.Fatal(err)
	}
	if passkey.Name != "Laptop" || passkey.SignCount != 7 || passkey.CredentialID == "" {
		t.Errorf("passkey = %+v", passkey)
	}
	if _, err := s.CreatePasskey("user-2", []byte("cred-1"), x, y, 0, ""); err == nil {
		t.Error("duplicate credential registered twice")
	}
	found, err := s.PasskeyByCredentialID([]byte("cred-1"))
	if err != nil || found.ID != passkey.ID || found.UserID != "user-1" {
		t.Errorf("lookup = %+v, %v", found, err)
	}
	if list, err := s.ListPasskeys("user-2"); err != nil || len(list) != 0 {
		t.Errorf("other user's passkeys = %v, %v", list, err)
	}
	if err := s.UpdatePasskeySignCount(passkey.ID, 8); err != nil {
		t.Fatal(err)
	}
	if found, _ = s.PasskeyByCredentialID([]byte("cred-1")); found.SignCount != 8 {
		t.Errorf("sign count = %d, want 8", found.SignCount)
	}
	if err := s.DeletePasskey("user-2", passkey.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("cross-user delete = %v", err)
	}
	if err := s.DeletePasskey("user-1", passkey.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PasskeyByCredentialID([]byte("cred-1")); err == nil {
		t.Error("deleted passkey still found")
	}

	if ValidRole(RoleAdmin) != true || ValidRole("superuser") || ValidRole("") {
		t.Error("role validation wrong")
	}
}
