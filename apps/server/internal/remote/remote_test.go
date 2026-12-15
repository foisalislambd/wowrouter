package remote

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestClassifyAndCheckRemoteBind(t *testing.T) {
	cases := map[string]BindKind{
		"127.0.0.1:8787": BindLoopback, "localhost:8787": BindLoopback,
		"[::1]:8787": BindLoopback, "0.0.0.0:8787": BindAll, ":8787": BindAll,
		"192.168.1.5:8787": BindNonLoopback, "myhost.lan:8787": BindNonLoopback,
	}
	for addr, want := range cases {
		got, err := ClassifyAddr(addr)
		if err != nil || got != want {
			t.Errorf("%s: got %q err %v, want %q", addr, got, err, want)
		}
	}
	if err := CheckRemoteBind("127.0.0.1:8787", false, false, 0); err != nil {
		t.Errorf("loopback refused: %v", err)
	}
	for _, tc := range []struct {
		allow, locked bool
		keys          int
	}{
		{false, true, 1}, {true, false, 1}, {true, true, 0},
	} {
		if err := CheckRemoteBind("0.0.0.0:8787", tc.allow, tc.locked, tc.keys); err == nil {
			t.Errorf("remote bind accepted with allow=%v locked=%v keys=%d", tc.allow, tc.locked, tc.keys)
		}
	}
	if err := CheckRemoteBind("0.0.0.0:8787", true, true, 1); err != nil {
		t.Errorf("fully opted-in remote bind refused: %v", err)
	}
}

func TestBundleRoundTripAndWrongPassphrase(t *testing.T) {
	plaintext := []byte(`{"version":1,"combos":[]}`)
	bundle, err := EncryptBundle(plaintext, "correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(bundle.Ciphertext, "combos") {
		t.Fatal("ciphertext leaks plaintext")
	}
	got, err := DecryptBundle(bundle, "correct horse battery")
	if err != nil || string(got) != string(plaintext) {
		t.Fatalf("round trip: %s %v", got, err)
	}
	if _, err := DecryptBundle(bundle, "wrong passphrase"); err == nil {
		t.Fatal("wrong passphrase decrypted the bundle")
	}
	if _, err := EncryptBundle(plaintext, "short"); err == nil {
		t.Fatal("short passphrase accepted")
	}
	bundle.Ciphertext = bundle.Ciphertext[:len(bundle.Ciphertext)-4] + "AAAA"
	if _, err := DecryptBundle(bundle, "correct horse battery"); err == nil {
		t.Fatal("tampered bundle decrypted")
	}
}

func TestTunnelStartStopWithFakeBinary(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "cloudflared")
	body := "#!/bin/sh\necho 'INF https://fake-tunnel.trycloudflare.com ready'\nsleep 30\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	manager := &Manager{LookPath: func(name string) (string, error) {
		if name == "cloudflared" {
			return script, nil
		}
		return "", exec.ErrNotFound
	}}
	status := manager.Status()
	if len(status) != 3 || !status[0].Installed || status[0].Running {
		t.Fatalf("status before start: %+v", status)
	}
	started, err := manager.Start(context.Background(), "cloudflared", 8787)
	if err != nil {
		t.Fatal(err)
	}
	if !started.Running || started.URL != "https://fake-tunnel.trycloudflare.com" {
		t.Fatalf("started: %+v", started)
	}
	if _, err := manager.Start(context.Background(), "cloudflared", 8787); err == nil {
		t.Fatal("second start accepted")
	}
	if _, err := manager.Start(context.Background(), "ngrok", 8787); err == nil ||
		!strings.Contains(err.Error(), "not installed") {
		t.Fatalf("missing binary error: %v", err)
	}
	if err := manager.Stop("cloudflared"); err != nil {
		t.Fatal(err)
	}
	if manager.Status()[0].Running {
		t.Fatal("tunnel still running after stop")
	}
	if _, err := tunnelArgs("bogus", 8787); err == nil {
		t.Fatal("unknown provider accepted")
	}
}
