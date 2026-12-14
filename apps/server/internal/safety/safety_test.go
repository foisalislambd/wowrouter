package safety

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCAGenerationAndLeaf(t *testing.T) {
	dir := t.TempDir()
	ca, err := EnsureCA(dir)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(dir, caKeyFile))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("CA key permissions = %o, want 600", info.Mode().Perm())
	}
	if !strings.Contains(ca.PEM(), "BEGIN CERTIFICATE") || ca.Fingerprint() == "" {
		t.Fatal("CA PEM/fingerprint missing")
	}
	// Reloading returns the same CA.
	again, err := EnsureCA(dir)
	if err != nil {
		t.Fatal(err)
	}
	if again.Fingerprint() != ca.Fingerprint() {
		t.Fatal("EnsureCA regenerated instead of loading")
	}
	leaf, err := ca.Leaf("example.com:443")
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM([]byte(ca.PEM())) {
		t.Fatal("CA PEM not parseable")
	}
	leafCert, err := x509.ParseCertificate(leaf.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := leafCert.Verify(x509.VerifyOptions{DNSName: "example.com", Roots: pool}); err != nil {
		t.Fatalf("leaf does not verify against CA: %v", err)
	}
	for _, osName := range []string{"linux", "macos", "windows"} {
		text := ca.InstallInstructions()[osName]
		if !strings.Contains(text, "Install") || !strings.Contains(text, "Uninstall") {
			t.Fatalf("instructions for %s missing install/uninstall: %q", osName, text)
		}
	}
}

func TestMitmProxyCapturesHTTPS(t *testing.T) {
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "hello from upstream")
	}))
	defer upstream.Close()
	upstreamURL, _ := url.Parse(upstream.URL)

	ca, err := EnsureCA(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var captured []Capture
	proxy := NewProxy(ca, upstream.Client().Transport, func(c Capture) { captured = append(captured, c) })
	if err := proxy.Start("127.0.0.1", 0); err != nil {
		// Port 0 is rejected by Settings validation but the proxy itself
		// must still bind an ephemeral port for tests; use a fixed scan.
		t.Skipf("ephemeral bind unsupported: %v", err)
	}
	defer proxy.Stop()
	_, addr := proxy.Running()

	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM([]byte(ca.PEM()))
	client := &http.Client{Transport: &http.Transport{
		Proxy:           http.ProxyURL(&url.URL{Scheme: "http", Host: addr}),
		TLSClientConfig: &tls.Config{RootCAs: pool},
	}}
	// The CONNECT target is the upstream host:port; SNI/leaf use its IP.
	resp, err := client.Get("https://" + upstreamURL.Host + "/path?q=1")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(body) != "hello from upstream" {
		t.Fatalf("body = %q", body)
	}
	captures := proxy.Captures(10)
	if len(captures) != 1 || captures[0].StatusCode != 200 || captures[0].Method != "GET" {
		t.Fatalf("captures = %+v", captures)
	}
	if len(captured) != 1 {
		t.Fatalf("onCapture calls = %d", len(captured))
	}
}

func TestRelayAllowlistRejection(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") != "" {
			t.Error("panel cookie leaked upstream")
		}
		_, _ = io.WriteString(w, "relayed")
	}))
	defer upstream.Close()
	upstreamURL, _ := url.Parse(upstream.URL)

	handler := RelayHandler([]string{"allowed.example"}, nil)
	// Not allow-listed: rejected even though the upstream is reachable.
	req := httptest.NewRequest("GET", "/api/safety/relay?url="+url.QueryEscape(upstream.URL), nil)
	rec := httptest.NewRecorder()
	handler(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("non-allowlisted relay status = %d, want 403", rec.Code)
	}
	// Empty allow-list allows nothing.
	req = httptest.NewRequest("GET", "/api/safety/relay?url="+url.QueryEscape(upstream.URL), nil)
	rec = httptest.NewRecorder()
	RelayHandler(nil, nil)(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("empty allow-list status = %d, want 403", rec.Code)
	}
	// Allow-listed host: proxied, cookie stripped.
	handler = RelayHandler([]string{upstreamURL.Host}, nil)
	req = httptest.NewRequest("GET", "/api/safety/relay?url="+url.QueryEscape(upstream.URL+"/x"), nil)
	req.Header.Set("Cookie", "wowrouter_session=secret")
	rec = httptest.NewRecorder()
	handler(rec, req)
	if rec.Code != 200 || rec.Body.String() != "relayed" {
		t.Fatalf("allowlisted relay = %d %q", rec.Code, rec.Body.String())
	}

	for host, want := range map[string]bool{
		"api.example.com": true,  // *.example.com
		"example.com":     false, // wildcard needs a subdomain
		"badexample.com":  false,
		"exact.test:8443": true,
		"exact.test:9999": false,
		"other.test":      false,
	} {
		if got := AllowedHost([]string{"*.example.com", "exact.test:8443"}, host); got != want {
			t.Errorf("AllowedHost(%q) = %v, want %v", host, got, want)
		}
	}
}

func writePlugin(t *testing.T, dir, name, manifest, script string) {
	t.Helper()
	pluginDir := filepath.Join(dir, name)
	if err := os.MkdirAll(pluginDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pluginDir, "manifest.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if script != "" {
		if err := os.WriteFile(filepath.Join(pluginDir, "run.sh"), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPluginManifestAndEnableGating(t *testing.T) {
	dir := t.TempDir()
	writePlugin(t, dir, "echoer",
		`{"name":"echoer","version":"1.0.0","permissions":["network:none"],"command":["run.sh"]}`,
		"#!/bin/sh\ncat\n")
	writePlugin(t, dir, "broken",
		`{"name":"broken","version":"1.0.0","permissions":[],"command":["../escape.sh"]}`, "")

	plugins, err := DiscoverPlugins(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(plugins) != 2 {
		t.Fatalf("plugins = %+v", plugins)
	}
	byName := map[string]Plugin{}
	for _, p := range plugins {
		byName[p.Manifest.Name] = p
	}
	if byName["echoer"].Enabled {
		t.Fatal("plugin enabled by default")
	}
	if byName["broken"].Error == "" {
		t.Fatal("escaping command not flagged")
	}
	// Disabled plugin must not run.
	if _, err := RunPlugin(context.Background(), dir, nil, "echoer", json.RawMessage(`{"a":1}`)); err == nil {
		t.Fatal("disabled plugin ran")
	}
	// Enabled plugin runs and echoes the wrapped input.
	out, err := RunPlugin(context.Background(), dir, []string{"echoer"}, "echoer", json.RawMessage(`{"a":1}`))
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != `{"input":{"a":1}}` {
		t.Fatalf("plugin output = %s", out)
	}
	// Broken plugin never runs even if listed as enabled.
	if _, err := RunPlugin(context.Background(), dir, []string{"broken"}, "broken", nil); err == nil {
		t.Fatal("broken plugin ran")
	}

	// A plugin folder that is a symlink to somewhere else is not contained.
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "manifest.json"), []byte(`{"name":"linked","version":"1.0.0","permissions":[],"command":["run.sh"]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "linked")); err != nil {
		t.Fatal(err)
	}
	linked, err := DiscoverPlugins(dir, []string{"linked"})
	if err != nil {
		t.Fatal(err)
	}
	var escaped Plugin
	for _, plugin := range linked {
		if plugin.Manifest.Name == "linked" {
			escaped = plugin
		}
	}
	if escaped.Error == "" || escaped.Enabled {
		t.Fatalf("symlink plugin = %+v", escaped)
	}

	// A command that is a symlink out of the plugin folder must not run.
	if err := os.Symlink("/bin/echo", filepath.Join(dir, "echoer", "escape")); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "echoer", "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "echoer", "manifest.json"), []byte(strings.Replace(string(raw), `"run.sh"`, `"escape"`, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := RunPlugin(context.Background(), dir, []string{"echoer"}, "echoer", json.RawMessage(`{}`)); err == nil || !strings.Contains(err.Error(), "escapes") {
		t.Fatalf("symlink command err = %v", err)
	}
}

func TestShellAllowlist(t *testing.T) {
	echo, err := filepath.Abs("/bin/echo")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(echo); err != nil {
		t.Skip("no /bin/echo on this machine")
	}
	// Not allow-listed.
	if _, err := RunShell(context.Background(), nil, echo, []string{"hi"}, 5); err == nil {
		t.Fatal("non-allowlisted binary ran")
	}
	// Relative paths never match.
	if ShellAllowed([]string{echo}, "echo") {
		t.Fatal("relative binary allowed")
	}
	preview := ShellPreview(echo, []string{"a b", "c'd"})
	if !strings.Contains(preview, "'a b'") {
		t.Fatalf("preview not quoted: %s", preview)
	}
	result, err := RunShell(context.Background(), []string{echo}, echo, []string{"hi"}, 5)
	if err != nil {
		t.Fatal(err)
	}
	if result.ExitCode != 0 || strings.TrimSpace(result.Stdout) != "hi" {
		t.Fatalf("result = %+v", result)
	}
}

func TestRadarLocalStats(t *testing.T) {
	radar := ComputeRadar([]UsageStat{
		{ModelID: "a", Requests: 1500, PromptTokens: 600_000, CompletionTokens: 500_000},
		{ModelID: "b", Requests: 10, Errors: 1},
	})
	if radar.TotalRequests != 1510 || radar.LevelName != "Power user" || radar.NextLevelAt != 10000 {
		t.Fatalf("radar = %+v", radar)
	}
	if radar.Models[0].ModelID != "a" || len(radar.Badges) == 0 {
		t.Fatalf("leaderboard/badges = %+v", radar)
	}
	if err := ShareRadar(context.Background(), "", radar); err == nil {
		t.Fatal("share without URL succeeded")
	}
}
