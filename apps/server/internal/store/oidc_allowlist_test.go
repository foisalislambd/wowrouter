package store

import (
	"path/filepath"
	"testing"

	"airoute/server/internal/secret"
)

func oidcBoolPtr(v bool) *bool { return &v }

func TestOIDCAllowListAllows(t *testing.T) {
	empty := OIDCAllowList{}
	if !empty.Allows("anyone", "any@example.com", nil) {
		t.Fatal("empty allow-list must keep legacy behaviour (allow, warned in panel)")
	}
	list := OIDCAllowList{
		Emails:   []string{"owner@example.com", "*@team.example"},
		Subjects: []string{"sub-123"},
	}
	cases := []struct {
		subject, email string
		verified       *bool
		want           bool
	}{
		{"sub-123", "", nil, true},
		{"other", "Owner@Example.com", oidcBoolPtr(true), true},
		{"other", "dev@team.example", nil, true},
		{"other", "dev@team.example.evil.com", nil, false},
		{"other", "stranger@example.com", oidcBoolPtr(true), false},
		{"", "", nil, false},
		{"other", "owner@example.com", oidcBoolPtr(false), false},
		{"SUB-123", "", nil, false}, // subjects are case-sensitive
	}
	for _, tc := range cases {
		if got := list.Allows(tc.subject, tc.email, tc.verified); got != tc.want {
			t.Errorf("Allows(%q,%q) = %v, want %v", tc.subject, tc.email, got, tc.want)
		}
	}
}

func TestSaveOIDCRequiresAllowList(t *testing.T) {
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

	if _, err := s.SaveOIDC(true, "https://idp.example", "client", "secret", nil, nil); err == nil {
		t.Fatal("enabling OIDC without an allow-list must be rejected")
	}
	if _, err := s.SaveOIDC(true, "https://idp.example", "client", "secret", []string{"not-an-email"}, nil); err == nil {
		t.Fatal("invalid allowed email must be rejected")
	}
	pub, err := s.SaveOIDC(true, "https://idp.example", "client", "secret",
		[]string{"Owner@Example.com", "*@team.example"}, []string{"sub-123"})
	if err != nil {
		t.Fatal(err)
	}
	if !pub.AllowListConfigured || len(pub.AllowedEmails) != 2 || len(pub.AllowedSubjects) != 1 {
		t.Fatalf("pub = %+v", pub)
	}
	allow, err := s.OIDCAllowList()
	if err != nil {
		t.Fatal(err)
	}
	if !allow.Allows("", "owner@example.com", oidcBoolPtr(true)) || allow.Allows("", "x@other.example", nil) {
		t.Fatalf("allow = %+v", allow)
	}

	// Env allow-list unions with the saved one and alone satisfies enable.
	t.Setenv("WOWROUTER_OIDC_ALLOWED_EMAILS", "env@example.com")
	allow, err = s.OIDCAllowList()
	if err != nil {
		t.Fatal(err)
	}
	if !allow.Allows("", "env@example.com", nil) || !allow.Allows("sub-123", "", nil) {
		t.Fatalf("env union allow = %+v", allow)
	}
	if _, err := s.SaveOIDC(true, "https://idp.example", "client", "", nil, nil); err != nil {
		t.Fatalf("env allow-list should satisfy enable: %v", err)
	}
	pub, err = s.OIDCPublic()
	if err != nil {
		t.Fatal(err)
	}
	if !pub.EnvAllowList || !pub.AllowListConfigured {
		t.Fatalf("pub env flags = %+v", pub)
	}
}
