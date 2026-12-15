package remote

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
)

// Audit expansion: bind classification matrix, tunnel manager error paths,
// and sync-bundle tamper rejection.

func TestAuditClassifyAddrMatrix(t *testing.T) {
	cases := []struct {
		addr string
		want BindKind
	}{
		{"127.0.0.1:8787", BindLoopback},
		{"127.5.0.9:8787", BindLoopback},
		{"[::1]:8787", BindLoopback},
		{"localhost:8787", BindLoopback},
		{"LOCALHOST:8787", BindLoopback},
		{"0.0.0.0:8787", BindAll},
		{"[::]:8787", BindAll},
		{":8787", BindAll},
		{"192.168.1.10:8787", BindNonLoopback},
		{"example.com:8787", BindNonLoopback}, // hostnames are never resolved/guessed
	}
	for _, tc := range cases {
		got, err := ClassifyAddr(tc.addr)
		if err != nil || got != tc.want {
			t.Errorf("ClassifyAddr(%q) = %q, %v; want %q", tc.addr, got, err, tc.want)
		}
	}
	if _, err := ClassifyAddr("no-port"); err == nil {
		t.Error("ClassifyAddr without port should error")
	}
}

func TestAuditCheckRemoteBindMatrix(t *testing.T) {
	// Loopback never needs opt-in, password, or keys.
	if err := CheckRemoteBind("127.0.0.1:8787", false, false, 0); err != nil {
		t.Errorf("loopback refused: %v", err)
	}
	// Each missing requirement is refused with its own message.
	if err := CheckRemoteBind("0.0.0.0:8787", false, true, 1); err == nil ||
		!strings.Contains(err.Error(), "-allow-remote") {
		t.Errorf("no opt-in: %v", err)
	}
	if err := CheckRemoteBind("0.0.0.0:8787", true, false, 1); err == nil ||
		!strings.Contains(err.Error(), "panel password") {
		t.Errorf("no password: %v", err)
	}
	if err := CheckRemoteBind("0.0.0.0:8787", true, true, 0); err == nil ||
		!strings.Contains(err.Error(), "router API key") {
		t.Errorf("no key: %v", err)
	}
	if err := CheckRemoteBind("0.0.0.0:8787", true, true, 1); err != nil {
		t.Errorf("all requirements met but refused: %v", err)
	}
}

func TestAuditTunnelManagerErrorsAndStatus(t *testing.T) {
	m := &Manager{LookPath: func(name string) (string, error) {
		if name == "ngrok" {
			return "/fake/ngrok", nil
		}
		return "", errors.New("not found")
	}}

	status := m.Status()
	if len(status) != len(Providers) {
		t.Fatalf("status rows = %d, want %d", len(status), len(Providers))
	}
	for _, st := range status {
		if st.Provider == "ngrok" && (!st.Installed || st.Path != "/fake/ngrok" || st.Running) {
			t.Errorf("ngrok status = %+v", st)
		}
		if st.Provider != "ngrok" && (st.Installed || st.Detail != "not installed") {
			t.Errorf("%s status = %+v", st.Provider, st)
		}
	}

	ctx := context.Background()
	if _, err := m.Start(ctx, "ngrok", 0); err == nil || !strings.Contains(err.Error(), "invalid local port") {
		t.Errorf("port 0: %v", err)
	}
	if _, err := m.Start(ctx, "ngrok", 70000); err == nil {
		t.Error("port 70000 should error")
	}
	if _, err := m.Start(ctx, "bore", 8787); err == nil || !strings.Contains(err.Error(), "unknown tunnel provider") {
		t.Errorf("unknown provider: %v", err)
	}
	if _, err := m.Start(ctx, "cloudflared", 8787); err == nil || !strings.Contains(err.Error(), "not installed") {
		t.Errorf("missing binary: %v", err)
	}
	if err := m.Stop("ngrok"); err == nil || !strings.Contains(err.Error(), "not running") {
		t.Errorf("stop not running: %v", err)
	}
}

func TestAuditBundleTamperRejection(t *testing.T) {
	if _, err := EncryptBundle([]byte(`{}`), "short"); err == nil {
		t.Error("short passphrase accepted")
	}
	bundle, err := EncryptBundle([]byte(`{"ok":true}`), "correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	if plain, err := DecryptBundle(bundle, "correct horse battery"); err != nil || string(plain) != `{"ok":true}` {
		t.Fatalf("round trip = %s, %v", plain, err)
	}

	mutate := func(fn func(*Bundle)) Bundle {
		b := bundle
		fn(&b)
		return b
	}
	cases := map[string]Bundle{
		"wrong version":   mutate(func(b *Bundle) { b.Version = 99 }),
		"wrong kind":      mutate(func(b *Bundle) { b.Kind = "other" }),
		"wrong kdf":       mutate(func(b *Bundle) { b.KDF = "argon2" }),
		"iterations low":  mutate(func(b *Bundle) { b.Iterations = 1000 }),
		"iterations huge": mutate(func(b *Bundle) { b.Iterations = 999_000_000 }),
		"corrupt salt":    mutate(func(b *Bundle) { b.Salt = "!!!" }),
		"corrupt nonce":   mutate(func(b *Bundle) { b.Nonce = "!!!" }),
		"corrupt cipher":  mutate(func(b *Bundle) { b.Ciphertext = "!!!" }),
		"flipped cipher": mutate(func(b *Bundle) {
			raw, _ := base64.StdEncoding.DecodeString(b.Ciphertext)
			raw[0] ^= 0xff
			b.Ciphertext = base64.StdEncoding.EncodeToString(raw)
		}),
		"swapped salt": mutate(func(b *Bundle) {
			b.Salt = base64.StdEncoding.EncodeToString(make([]byte, 16))
		}),
	}
	for name, tampered := range cases {
		if plain, err := DecryptBundle(tampered, "correct horse battery"); err == nil {
			t.Errorf("%s: decrypted to %s, want error", name, plain)
		}
	}

	// Non-JSON plaintext is refused even with the right passphrase.
	raw, err := EncryptBundle([]byte("not json"), "correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := DecryptBundle(raw, "correct horse battery"); err == nil ||
		!strings.Contains(err.Error(), "not JSON") {
		t.Errorf("non-JSON plaintext: %v", err)
	}
}
