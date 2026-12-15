// Package remote implements opt-in remote use: non-loopback bind checks,
// tunnel processes (cloudflared, tailscale, ngrok) and encrypted config
// sync bundles. Everything here is off by default; callers must enforce the
// panel-password safety model before starting a tunnel or exporting config.
package remote

import (
	"bufio"
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"
)

// BindKind classifies a listen address.
type BindKind string

const (
	BindLoopback    BindKind = "loopback"
	BindAll         BindKind = "all-interfaces"
	BindNonLoopback BindKind = "non-loopback"
)

// ClassifyAddr reports whether addr is loopback, all-interfaces, or a
// specific non-loopback address. Hostnames other than localhost are treated
// as non-loopback: resolving them here would be a TOCTOU-prone guess.
func ClassifyAddr(addr string) (BindKind, error) {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return "", fmt.Errorf("listen address: %w", err)
	}
	if strings.EqualFold(host, "localhost") {
		return BindLoopback, nil
	}
	if host == "" {
		return BindAll, nil
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return BindNonLoopback, nil
	}
	if ip.IsLoopback() {
		return BindLoopback, nil
	}
	if ip.IsUnspecified() {
		return BindAll, nil
	}
	return BindNonLoopback, nil
}

// CheckRemoteBind refuses a non-loopback bind unless the operator opted in
// AND a panel password (or OIDC) is on AND at least one router API key
// exists. Loopback always passes. Docker all-interfaces is handled by the
// caller, which knows the container boundary is the protection there.
func CheckRemoteBind(addr string, allowRemote, panelLocked bool, routerKeys int) error {
	kind, err := ClassifyAddr(addr)
	if err != nil {
		return err
	}
	if kind == BindLoopback {
		return nil
	}
	if !allowRemote {
		return errors.New("listen address must stay on this computer; to expose it on your network, restart with -allow-remote (or WOWROUTER_ALLOW_REMOTE=1) after setting a panel password and creating a router API key")
	}
	if !panelLocked {
		return errors.New("refusing non-loopback bind: set a panel password first (Settings > Panel password), then restart")
	}
	if routerKeys < 1 {
		return errors.New("refusing non-loopback bind: create at least one router API key first (Keys page), then restart")
	}
	return nil
}

// Tunnel providers, in display order.
var Providers = []string{"cloudflared", "tailscale", "ngrok"}

// TunnelStatus is the public state of one tunnel provider.
type TunnelStatus struct {
	Provider  string `json:"provider"`
	Installed bool   `json:"installed"`
	Path      string `json:"path,omitempty"`
	Running   bool   `json:"running"`
	URL       string `json:"url,omitempty"`
	Detail    string `json:"detail,omitempty"`
}

type tunnelProc struct {
	cmd    *exec.Cmd
	stdout io.Closer
	url    string
	detail string
	done   chan struct{}
	// ready is closed once cmd is set (or startup failed with cmd nil),
	// so a Stop racing Start can wait for the process handle instead
	// of orphaning a tunnel that launches after Stop returned.
	ready    chan struct{}
	starting bool
	daemon   bool // tailscale serve: tailscaled owns it, done never closes
}

// Manager owns at most one running tunnel per provider. The zero value is
// ready to use.
type Manager struct {
	mu      sync.Mutex
	running map[string]*tunnelProc
	// LookPath and Command are test seams.
	LookPath func(string) (string, error)
	Command  func(name string, args ...string) *exec.Cmd
}

func (m *Manager) lookPath(name string) (string, error) {
	if m.LookPath != nil {
		return m.LookPath(name)
	}
	// Explicit overrides win, matching the local-CLI provider pattern.
	if override := os.Getenv("WOWROUTER_" + strings.ToUpper(name) + "_BIN"); override != "" {
		if _, err := os.Stat(override); err != nil {
			return "", err
		}
		return override, nil
	}
	return exec.LookPath(name)
}

func (m *Manager) command(name string, args ...string) *exec.Cmd {
	if m.Command != nil {
		return m.Command(name, args...)
	}
	return exec.Command(name, args...)
}

// tunnelArgs builds the exact command for a provider exposing localPort.
// Only fixed argument shapes are used; no user input reaches argv.
func tunnelArgs(provider string, localPort int) ([]string, error) {
	switch provider {
	case "cloudflared":
		return []string{"tunnel", "--url", fmt.Sprintf("http://127.0.0.1:%d", localPort), "--no-autoupdate"}, nil
	case "ngrok":
		return []string{"http", fmt.Sprintf("%d", localPort), "--log", "stdout"}, nil
	case "tailscale":
		// Funnel is the public variant; serve (tailnet-only) needs an
		// explicit flag so nobody publishes by accident.
		return []string{"serve", "--bg", fmt.Sprintf("http://127.0.0.1:%d", localPort)}, nil
	}
	return nil, fmt.Errorf("unknown tunnel provider %q (cloudflared, tailscale, ngrok)", provider)
}

var (
	cloudflaredURL = regexp.MustCompile(`https://[a-z0-9-]+\.trycloudflare\.com`)
	ngrokURL       = regexp.MustCompile(`https://[a-z0-9-]+\.ngrok(?:-free)?\.(?:app|io)`)
	tailscaleURL   = regexp.MustCompile(`https://[a-z0-9.-]+\.ts\.net\S*`)
)

// parseTunnelURL extracts the public URL a tunnel prints, if any.
func parseTunnelURL(provider, line string) string {
	var re *regexp.Regexp
	switch provider {
	case "cloudflared":
		re = cloudflaredURL
	case "ngrok":
		re = ngrokURL
	case "tailscale":
		re = tailscaleURL
	default:
		return ""
	}
	return strings.TrimRight(re.FindString(line), ".,)")
}

// Status reports every provider: installed, running, public URL.
func (m *Manager) Status() []TunnelStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]TunnelStatus, 0, len(Providers))
	for _, provider := range Providers {
		st := TunnelStatus{Provider: provider}
		if path, err := m.lookPath(provider); err == nil {
			st.Installed = true
			st.Path = path
		} else {
			st.Detail = "not installed"
		}
		if proc, ok := m.running[provider]; ok {
			select {
			case <-proc.done:
				if proc.daemon {
					st.Running = true
					st.URL = proc.url
					st.Detail = proc.detail
					break
				}
				delete(m.running, provider)
				st.Detail = "exited: " + proc.detail
			default:
				st.Running = true
				st.URL = proc.url
				st.Detail = proc.detail
				if proc.starting && st.Detail == "" {
					st.Detail = "starting"
				}
			}
		}
		out = append(out, st)
	}
	return out
}

// Start launches a tunnel for localPort and waits briefly for its public
// URL. The process keeps running in the background until Stop. Tailscale
// serve is tailnet-only and daemonised by tailscaled itself; its URL is
// read from `tailscale serve status` on a best-effort basis.
func (m *Manager) Start(ctx context.Context, provider string, localPort int) (TunnelStatus, error) {
	if localPort < 1 || localPort > 65535 {
		return TunnelStatus{}, fmt.Errorf("invalid local port %d", localPort)
	}
	args, err := tunnelArgs(provider, localPort)
	if err != nil {
		return TunnelStatus{}, err
	}
	path, err := m.lookPath(provider)
	if err != nil {
		return TunnelStatus{}, fmt.Errorf("%s is not installed; install it, sign in to it, then try again", provider)
	}
	// Reserve the slot before launching: two concurrent Starts used to
	// both pass the check, launch two processes, and the second map
	// write orphaned the first process beyond Stop's reach.
	proc := &tunnelProc{done: make(chan struct{}), ready: make(chan struct{}), starting: true}
	m.mu.Lock()
	if m.running == nil {
		m.running = map[string]*tunnelProc{}
	}
	if _, ok := m.running[provider]; ok {
		m.mu.Unlock()
		return TunnelStatus{}, fmt.Errorf("%s tunnel is already running", provider)
	}
	m.running[provider] = proc
	m.mu.Unlock()
	fail := func(err error) (TunnelStatus, error) {
		m.mu.Lock()
		if m.running[provider] == proc {
			delete(m.running, provider)
		}
		proc.starting = false
		m.mu.Unlock()
		close(proc.ready)
		close(proc.done)
		return TunnelStatus{}, err
	}

	cmd := m.command(path, args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return fail(err)
	}
	cmd.Stderr = cmd.Stdout
	if err := cmd.Start(); err != nil {
		return fail(fmt.Errorf("start %s: %w", provider, err))
	}
	m.mu.Lock()
	proc.cmd = cmd
	proc.stdout = stdout
	m.mu.Unlock()
	close(proc.ready)

	urlCh := make(chan string, 1)
	done := proc.done
	go func() {
		scanner := bufio.NewScanner(stdout)
		scanner.Buffer(make([]byte, 64*1024), 1024*1024)
		for scanner.Scan() {
			line := scanner.Text()
			m.mu.Lock()
			proc.detail = truncate(line, 300)
			if proc.url == "" {
				if url := parseTunnelURL(provider, line); url != "" {
					proc.url = url
					select {
					case urlCh <- url:
					default:
					}
				}
			}
			m.mu.Unlock()
		}
		if scanner.Err() != nil {
			// A line over the scanner cap (or a read error) must not
			// stop draining: the child would block on a full pipe and
			// Wait below would never return.
			_, _ = io.Copy(io.Discard, stdout)
		}
		_ = cmd.Wait()
		close(done)
	}()

	// Tailscale serve --bg exits immediately once tailscaled owns the
	// config; treat a clean exit as running and fetch the URL separately.
	wait := 12 * time.Second
	if provider == "tailscale" {
		wait = 5 * time.Second
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	finish := func() {
		m.mu.Lock()
		proc.starting = false
		m.mu.Unlock()
	}
	select {
	case url := <-urlCh:
		finish()
		return TunnelStatus{Provider: provider, Installed: true, Path: path, Running: true, URL: url}, nil
	case <-done:
		if provider == "tailscale" && cmd.ProcessState != nil && cmd.ProcessState.Success() {
			url := m.tailscaleServeURL(ctx)
			m.mu.Lock()
			proc.url = url
			proc.daemon = true // daemonised; Stop runs serve reset
			proc.starting = false
			stopped := m.running[provider] != proc
			m.mu.Unlock()
			if stopped {
				// Stop raced us and already returned; do not leave a
				// daemonised serve config publishing untracked.
				_ = m.Stop(provider)
				if path, err := m.lookPath("tailscale"); err == nil {
					resetCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
					_, _ = runCommandOutput(resetCtx, m.command(path, "serve", "reset"))
					cancel()
				}
				return TunnelStatus{}, fmt.Errorf("%s tunnel was stopped while starting", provider)
			}
			return TunnelStatus{Provider: provider, Installed: true, Path: path, Running: true, URL: url, Detail: "tailnet only (tailscale serve)"}, nil
		}
		m.mu.Lock()
		detail := proc.detail
		if m.running[provider] == proc {
			delete(m.running, provider)
		}
		proc.starting = false
		m.mu.Unlock()
		return TunnelStatus{}, fmt.Errorf("%s tunnel exited before publishing a URL: %s", provider, detail)
	case <-timer.C:
		// Still running but no URL yet; report honestly instead of faking.
		m.mu.Lock()
		detail := proc.detail
		proc.starting = false
		m.mu.Unlock()
		return TunnelStatus{Provider: provider, Installed: true, Path: path, Running: true, Detail: "started, no public URL seen yet: " + detail}, nil
	case <-ctx.Done():
		_ = m.Stop(provider)
		return TunnelStatus{}, ctx.Err()
	}
}

func (m *Manager) tailscaleServeURL(ctx context.Context) string {
	path, err := m.lookPath("tailscale")
	if err != nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := runCommandOutput(ctx, m.command(path, "serve", "status"))
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(out), "\n") {
		if url := parseTunnelURL("tailscale", line); url != "" {
			return url
		}
	}
	return ""
}

// runCommandOutput runs cmd and returns its stdout, killing the
// process when ctx expires. (The Command seam returns a bare
// *exec.Cmd, so CommandContext cannot be used here; a hung
// `tailscale serve status` used to block forever despite the
// caller's timeout context.)
func runCommandOutput(ctx context.Context, cmd *exec.Cmd) ([]byte, error) {
	var buf bytes.Buffer
	cmd.Stdout = &buf
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		return buf.Bytes(), err
	case <-ctx.Done():
		_ = cmd.Process.Kill()
		<-done
		return nil, ctx.Err()
	}
}

// Stop terminates a running tunnel. Tailscale serve is reset through the
// CLI because tailscaled owns it.
func (m *Manager) Stop(provider string) error {
	m.mu.Lock()
	proc, ok := m.running[provider]
	if ok {
		delete(m.running, provider)
	}
	m.mu.Unlock()
	if !ok {
		return fmt.Errorf("%s tunnel is not running", provider)
	}
	// A Stop racing Start waits for the process handle; without this
	// the tunnel could launch after Stop and run untracked.
	select {
	case <-proc.ready:
	case <-time.After(15 * time.Second):
		return fmt.Errorf("%s tunnel did not finish starting", provider)
	}
	m.mu.Lock()
	cmd, done, daemon, stdout := proc.cmd, proc.done, proc.daemon, proc.stdout
	m.mu.Unlock()
	if provider == "tailscale" && daemon {
		path, err := m.lookPath("tailscale")
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if _, err := runCommandOutput(ctx, m.command(path, "serve", "reset")); err != nil {
			return fmt.Errorf("tailscale serve reset: %w", err)
		}
		return nil
	}
	if cmd == nil || cmd.Process == nil {
		return nil // startup failed before a process existed
	}
	select {
	case <-done:
		return nil
	default:
	}
	if err := cmd.Process.Kill(); err != nil {
		select {
		case <-done:
			return nil
		default:
			return fmt.Errorf("stop %s tunnel: %w", provider, err)
		}
	}
	select {
	case <-done:
		return nil
	case <-time.After(2 * time.Second):
	}
	// A child of the tunnel may inherit the stdout pipe and keep the
	// scanner (and therefore Wait) blocked after the tunnel itself
	// died. Closing our end unblocks it.
	if stdout != nil {
		_ = stdout.Close()
	}
	select {
	case <-done:
		return nil
	case <-time.After(3 * time.Second):
		return fmt.Errorf("%s tunnel did not exit after kill", provider)
	}
}

// StopAll terminates every running tunnel, for server shutdown.
// Tunnels are child processes / daemonised serve configs: leaving
// them up would keep publishing a panel that is no longer running.
func (m *Manager) StopAll() error {
	m.mu.Lock()
	providers := make([]string, 0, len(m.running))
	for provider := range m.running {
		providers = append(providers, provider)
	}
	m.mu.Unlock()
	var errs []error
	for _, provider := range providers {
		if err := m.Stop(provider); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

// --- Encrypted config sync bundle ---

const (
	bundleVersion = 1
	bundleKDF     = "pbkdf2-sha256"
	bundleIters   = 600_000
)

// Bundle is the encrypted sync envelope. The plaintext is a JSON config
// document produced by the store; it must never contain provider secrets
// or router key material (see store.ExportConfig).
type Bundle struct {
	Version    int    `json:"version"`
	Kind       string `json:"kind"`
	KDF        string `json:"kdf"`
	Iterations int    `json:"iterations"`
	Salt       string `json:"salt"`
	Nonce      string `json:"nonce"`
	Ciphertext string `json:"ciphertext"`
	CreatedAt  string `json:"createdAt"`
}

// EncryptBundle seals plaintext JSON with a passphrase-derived AES-256-GCM
// key. Passphrases shorter than 8 characters are refused.
func EncryptBundle(plaintext []byte, passphrase string) (Bundle, error) {
	if len(passphrase) < 8 {
		return Bundle{}, errors.New("sync passphrase must be at least 8 characters")
	}
	salt := make([]byte, 16)
	if _, err := io.ReadFull(rand.Reader, salt); err != nil {
		return Bundle{}, err
	}
	key, err := pbkdf2.Key(sha256.New, passphrase, salt, bundleIters, 32)
	if err != nil {
		return Bundle{}, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return Bundle{}, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return Bundle{}, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return Bundle{}, err
	}
	sealed := gcm.Seal(nil, nonce, plaintext, []byte("wowrouter-sync-v1"))
	return Bundle{
		Version: bundleVersion, Kind: "wowrouter-config-sync", KDF: bundleKDF,
		Iterations: bundleIters,
		Salt:       base64.StdEncoding.EncodeToString(salt),
		Nonce:      base64.StdEncoding.EncodeToString(nonce),
		Ciphertext: base64.StdEncoding.EncodeToString(sealed),
		CreatedAt:  time.Now().UTC().Format(time.RFC3339),
	}, nil
}

// DecryptBundle opens a bundle. A wrong passphrase or tampered ciphertext
// is a clear error, never partial plaintext.
func DecryptBundle(bundle Bundle, passphrase string) ([]byte, error) {
	if bundle.Version != bundleVersion || bundle.Kind != "wowrouter-config-sync" {
		return nil, errors.New("not a wowrouter config sync bundle")
	}
	if bundle.KDF != bundleKDF || bundle.Iterations < 100_000 || bundle.Iterations > 5_000_000 {
		return nil, errors.New("unsupported sync bundle key derivation")
	}
	salt, err := base64.StdEncoding.DecodeString(bundle.Salt)
	if err != nil || len(salt) < 16 || len(salt) > 64 {
		return nil, errors.New("corrupt sync bundle salt")
	}
	nonce, err := base64.StdEncoding.DecodeString(bundle.Nonce)
	if err != nil || len(nonce) != 12 {
		// gcm.Open panics on a wrong-length nonce; refuse it here.
		return nil, errors.New("corrupt sync bundle nonce")
	}
	sealed, err := base64.StdEncoding.DecodeString(bundle.Ciphertext)
	if err != nil {
		return nil, errors.New("corrupt sync bundle ciphertext")
	}
	key, err := pbkdf2.Key(sha256.New, passphrase, salt, bundle.Iterations, 32)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	plaintext, err := gcm.Open(nil, nonce, sealed, []byte("wowrouter-sync-v1"))
	if err != nil {
		return nil, errors.New("cannot decrypt sync bundle: wrong passphrase or damaged file")
	}
	if !json.Valid(plaintext) {
		return nil, errors.New("sync bundle plaintext is not JSON")
	}
	return plaintext, nil
}
