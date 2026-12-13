package exec

// Optional browser transport. OmniRoute drives chatgpt-web (and any site
// that cannot be spoken to over plain HTTP) with Playwright. WowRouter
// ships no browser: this transport is off by default, never downloads
// anything, and only runs when the operator opts in:
//
//	WOWROUTER_BROWSER_TRANSPORT=1     enable the transport
//	WOWROUTER_CHROMIUM_PATH=/path     Chromium/Chrome binary to launch
//	                                  (WOWROUTER_BROWSER_PATH also works;
//	                                  otherwise PATH is searched)
//	WOWROUTER_CDP_URL=http://127.0.0.1:9222
//	                                  attach to an already-running
//	                                  Chromium instead of launching one
//	                                  (a ws:// DevTools URL also works)
//	WOWROUTER_BROWSER_NO_SANDBOX=1    pass --no-sandbox (containers)
//	WOWROUTER_BROWSER_HEADLESS=0      show the window (local debugging)
//
// The driver is CDP (Chrome DevTools Protocol) over the stdlib-only
// WebSocket client in ws.go, so no new Go dependency is needed. The
// browser-enabled Docker image (Dockerfile.browser) installs Chromium
// and sets these variables; the base image stays small.

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const browserDisabledHint = "browser transport is off: set WOWROUTER_BROWSER_TRANSPORT=1 and install Chromium (or set WOWROUTER_CHROMIUM_PATH, or run the browser Docker image) to use this provider"

func browserTransportEnabled() bool {
	if envFlag("WOWROUTER_BROWSER_TRANSPORT") {
		return true
	}
	// An explicit binary or CDP endpoint is itself the opt-in.
	return os.Getenv("WOWROUTER_CHROMIUM_PATH") != "" ||
		os.Getenv("WOWROUTER_BROWSER_PATH") != "" ||
		os.Getenv("WOWROUTER_CDP_URL") != ""
}

func envFlag(name string) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(name))) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

var chromiumNames = []string{
	"chromium", "chromium-browser", "google-chrome", "google-chrome-stable",
	"chrome", "brave-browser", "brave", "microsoft-edge", "msedge",
}

// findChromium returns the browser binary to launch, or "".
func findChromium() string {
	for _, name := range []string{"WOWROUTER_CHROMIUM_PATH", "WOWROUTER_BROWSER_PATH"} {
		if path := strings.TrimSpace(os.Getenv(name)); path != "" {
			if _, err := os.Stat(path); err == nil {
				return path
			}
			if resolved, err := exec.LookPath(path); err == nil {
				return resolved
			}
			// A stale configured path must not hide a working install.
		}
	}
	for _, name := range chromiumNames {
		if path, err := exec.LookPath(name); err == nil {
			return path
		}
	}
	// Common install locations that are not always on PATH.
	for _, path := range []string{
		"/usr/bin/chromium", "/usr/bin/chromium-browser", "/usr/bin/google-chrome",
		"/snap/bin/chromium",
		"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
		"/Applications/Chromium.app/Contents/MacOS/Chromium",
	} {
		if _, err := os.Stat(path); err == nil {
			return path
		}
	}
	return ""
}

// --- CDP client -------------------------------------------------------

type cdpMessage struct {
	ID        int64           `json:"id,omitempty"`
	SessionID string          `json:"sessionId,omitempty"`
	Method    string          `json:"method,omitempty"`
	Params    json.RawMessage `json:"params,omitempty"`
	Result    json.RawMessage `json:"result,omitempty"`
	Error     *cdpError       `json:"error,omitempty"`
}

type cdpError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func encodeCDPCall(id int64, sessionID, method string, params any) ([]byte, error) {
	rawParams, err := json.Marshal(params)
	if err != nil {
		return nil, err
	}
	return json.Marshal(cdpMessage{ID: id, SessionID: sessionID, Method: method, Params: rawParams})
}

func decodeCDPMessage(raw []byte) (cdpMessage, error) {
	var message cdpMessage
	err := json.Unmarshal(raw, &message)
	return message, err
}

type cdpClient struct {
	ws      *wsConn
	nextID  atomic.Int64
	mu      sync.Mutex
	pending map[int64]chan cdpMessage
	events  chan cdpMessage
	done    chan struct{}
}

func newCDPClient(ws *wsConn) *cdpClient {
	client := &cdpClient{
		ws:      ws,
		pending: map[int64]chan cdpMessage{},
		events:  make(chan cdpMessage, 256),
		done:    make(chan struct{}),
	}
	go client.readLoop()
	return client
}

func (c *cdpClient) readLoop() {
	defer close(c.done)
	for {
		raw, err := c.ws.ReadMessage()
		if err != nil {
			c.mu.Lock()
			for id, ch := range c.pending {
				ch <- cdpMessage{ID: id, Error: &cdpError{Message: "browser connection closed: " + err.Error()}}
				delete(c.pending, id)
			}
			c.mu.Unlock()
			return
		}
		message, err := decodeCDPMessage(raw)
		if err != nil {
			continue
		}
		if message.ID != 0 {
			c.mu.Lock()
			ch := c.pending[message.ID]
			delete(c.pending, message.ID)
			c.mu.Unlock()
			if ch != nil {
				ch <- message
			}
			continue
		}
		select {
		case c.events <- message:
		default: // a slow consumer must not stall CDP replies
		}
	}
}

// call sends one CDP command on a session ("" = browser level) and waits
// for its reply.
func (c *cdpClient) call(ctx context.Context, sessionID, method string, params any) (json.RawMessage, error) {
	id := c.nextID.Add(1)
	raw, err := encodeCDPCall(id, sessionID, method, params)
	if err != nil {
		return nil, err
	}
	ch := make(chan cdpMessage, 1)
	c.mu.Lock()
	c.pending[id] = ch
	c.mu.Unlock()
	if err := c.ws.WriteMessage(raw); err != nil {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return nil, err
	}
	select {
	case reply := <-ch:
		if reply.Error != nil {
			return nil, fmt.Errorf("browser %s failed: %s", method, reply.Error.Message)
		}
		return reply.Result, nil
	case <-ctx.Done():
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return nil, ctx.Err()
	}
}

// --- Browser session --------------------------------------------------

// browserPage is one tab in a launched or attached Chromium.
type browserPage struct {
	cdp       *cdpClient
	sessionID string
	targetID  string
	closeFn   func()
}

func (p *browserPage) Close() {
	if p.closeFn != nil {
		p.closeFn()
	}
}

func (p *browserPage) call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	return p.cdp.call(ctx, p.sessionID, method, params)
}

// openBrowserPage launches (or attaches to) Chromium and opens a tab.
// Callers must check browserTransportEnabled first; this returns the
// clear operator-facing error when no browser is available.
func openBrowserPage(ctx context.Context) (*browserPage, error) {
	if !browserTransportEnabled() {
		return nil, fmt.Errorf("%s", browserDisabledHint)
	}
	wsURL := strings.TrimSpace(os.Getenv("WOWROUTER_CDP_URL"))
	var cleanup func()
	if wsURL == "" {
		var err error
		wsURL, cleanup, err = launchChromium(ctx)
		if err != nil {
			return nil, err
		}
	} else if !strings.HasPrefix(wsURL, "ws://") && !strings.HasPrefix(wsURL, "wss://") {
		resolved, err := cdpWebSocketURL(ctx, wsURL)
		if err != nil {
			return nil, err
		}
		wsURL = resolved
	}
	ws, err := dialWS(ctx, wsURL, nil)
	if err != nil {
		if cleanup != nil {
			cleanup()
		}
		return nil, fmt.Errorf("cannot reach Chromium DevTools: %w", err)
	}
	client := newCDPClient(ws)
	page := &browserPage{cdp: client}
	page.closeFn = func() {
		if page.targetID != "" {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			client.call(ctx, "", "Target.closeTarget", map[string]any{"targetId": page.targetID})
			cancel()
		}
		ws.Close()
		if cleanup != nil {
			cleanup()
		}
	}
	result, err := client.call(ctx, "", "Target.createTarget", map[string]any{"url": "about:blank"})
	if err != nil {
		page.Close()
		return nil, err
	}
	var target struct {
		TargetID string `json:"targetId"`
	}
	json.Unmarshal(result, &target)
	page.targetID = target.TargetID
	result, err = client.call(ctx, "", "Target.attachToTarget", map[string]any{
		"targetId": target.TargetID, "flatten": true,
	})
	if err != nil {
		page.Close()
		return nil, err
	}
	var attached struct {
		SessionID string `json:"sessionId"`
	}
	json.Unmarshal(result, &attached)
	page.sessionID = attached.SessionID
	for _, method := range []string{"Page.enable", "Runtime.enable", "Network.enable"} {
		if _, err := page.call(ctx, method, map[string]any{}); err != nil {
			page.Close()
			return nil, err
		}
	}
	return page, nil
}

// cdpWebSocketURL turns http://127.0.0.1:9222 into the browser-level
// DevTools WebSocket URL via /json/version.
func cdpWebSocketURL(ctx context.Context, base string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(base, "/")+"/json/version", nil)
	if err != nil {
		return "", err
	}
	resp, err := httpClient().Do(req)
	if err != nil {
		return "", fmt.Errorf("cannot reach Chromium at %s (is it running with --remote-debugging-port?): %w", base, err)
	}
	defer resp.Body.Close()
	var doc struct {
		WebSocketDebuggerURL string `json:"webSocketDebuggerUrl"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&doc); err != nil || doc.WebSocketDebuggerURL == "" {
		return "", fmt.Errorf("Chromium at %s did not return a DevTools WebSocket URL", base)
	}
	return doc.WebSocketDebuggerURL, nil
}

// launchChromium starts a headless Chromium with a throwaway profile and
// returns its DevTools WebSocket URL plus a cleanup func. Nothing is
// downloaded; a missing binary is a clear error.
func launchChromium(ctx context.Context) (string, func(), error) {
	binary := findChromium()
	if binary == "" {
		return "", nil, fmt.Errorf("browser transport is enabled but no Chromium/Chrome binary was found: install Chromium or set WOWROUTER_CHROMIUM_PATH to its path (or run the browser Docker image)")
	}
	profile, err := os.MkdirTemp("", "wowrouter-browser-*")
	if err != nil {
		return "", nil, err
	}
	args := []string{
		"--remote-debugging-port=0",
		"--user-data-dir=" + profile,
		"--no-first-run", "--no-default-browser-check",
		"--disable-gpu", "--disable-dev-shm-usage", "--mute-audio",
		"--window-size=1280,900",
	}
	if os.Getenv("WOWROUTER_BROWSER_HEADLESS") != "0" {
		args = append(args, "--headless=new")
	}
	if envFlag("WOWROUTER_BROWSER_NO_SANDBOX") {
		args = append(args, "--no-sandbox", "--disable-setuid-sandbox")
	}
	args = append(args, "about:blank")
	cmd := exec.Command(binary, args...)
	stderr, err := cmd.StderrPipe()
	if err != nil {
		os.RemoveAll(profile)
		return "", nil, err
	}
	cmd.Stdout = io.Discard
	if err := cmd.Start(); err != nil {
		os.RemoveAll(profile)
		return "", nil, fmt.Errorf("cannot start Chromium at %s: %w", binary, err)
	}
	cleanup := func() {
		if cmd.Process != nil {
			cmd.Process.Kill()
			cmd.Wait()
		}
		os.RemoveAll(profile)
	}
	// Chromium prints "DevTools listening on ws://127.0.0.1:PORT/..." and
	// also writes DevToolsActivePort into the profile. Read both.
	type found struct {
		url string
		err error
	}
	lines := make(chan found, 1)
	go func() {
		scanner := bufio.NewScanner(stderr)
		scanner.Buffer(make([]byte, 64<<10), 64<<10)
		for scanner.Scan() {
			line := scanner.Text()
			if idx := strings.Index(line, "DevTools listening on "); idx >= 0 {
				lines <- found{url: strings.TrimSpace(line[idx+len("DevTools listening on "):])}
				io.Copy(io.Discard, stderr)
				return
			}
		}
		lines <- found{err: fmt.Errorf("Chromium exited before opening DevTools")}
	}()
	deadline := time.NewTimer(30 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case got := <-lines:
			if got.err != nil {
				cleanup()
				return "", nil, got.err
			}
			return got.url, cleanup, nil
		case <-ticker.C:
			if raw, err := os.ReadFile(filepath.Join(profile, "DevToolsActivePort")); err == nil {
				parts := strings.Split(strings.TrimSpace(string(raw)), "\n")
				if len(parts) == 2 {
					if _, err := strconv.Atoi(strings.TrimSpace(parts[0])); err == nil {
						return "ws://127.0.0.1:" + strings.TrimSpace(parts[0]) + strings.TrimSpace(parts[1]), cleanup, nil
					}
				}
			}
		case <-deadline.C:
			cleanup()
			return "", nil, fmt.Errorf("Chromium did not open DevTools within 30s")
		case <-ctx.Done():
			cleanup()
			return "", nil, ctx.Err()
		}
	}
}

// Navigate loads a URL and waits for the load event (best effort: SPA
// sites are then polled with waitForEval).
func (p *browserPage) Navigate(ctx context.Context, target string) error {
	if _, err := p.call(ctx, "Page.navigate", map[string]any{"url": target}); err != nil {
		return err
	}
	return p.waitForEval(ctx, "document.readyState === 'complete' || document.readyState === 'interactive'", 30*time.Second)
}

// SetCookieHeader plants a pasted "name=value; name2=value2" cookie
// header for one site before navigating to it.
func (p *browserPage) SetCookieHeader(ctx context.Context, siteURL, header string) error {
	for _, pair := range parseCookieHeader(header) {
		_, err := p.call(ctx, "Network.setCookie", map[string]any{
			"name": pair[0], "value": pair[1], "url": siteURL,
			"secure": strings.HasPrefix(siteURL, "https://"),
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func parseCookieHeader(header string) [][2]string {
	var out [][2]string
	for _, part := range strings.Split(header, ";") {
		name, value, ok := strings.Cut(strings.TrimSpace(part), "=")
		if ok && strings.TrimSpace(name) != "" {
			out = append(out, [2]string{strings.TrimSpace(name), strings.TrimSpace(value)})
		}
	}
	return out
}

// Eval runs JavaScript and returns the JSON value (returnByValue).
func (p *browserPage) Eval(ctx context.Context, expression string) (json.RawMessage, error) {
	result, err := p.call(ctx, "Runtime.evaluate", map[string]any{
		"expression": expression, "returnByValue": true, "awaitPromise": true,
	})
	if err != nil {
		return nil, err
	}
	var doc struct {
		Result struct {
			Value json.RawMessage `json:"value"`
		} `json:"result"`
		ExceptionDetails *struct {
			Text string `json:"text"`
		} `json:"exceptionDetails"`
	}
	if err := json.Unmarshal(result, &doc); err != nil {
		return nil, err
	}
	if doc.ExceptionDetails != nil {
		return nil, fmt.Errorf("page script failed: %s", doc.ExceptionDetails.Text)
	}
	return doc.Result.Value, nil
}

func (p *browserPage) EvalString(ctx context.Context, expression string) (string, error) {
	raw, err := p.Eval(ctx, expression)
	if err != nil {
		return "", err
	}
	var text string
	if json.Unmarshal(raw, &text) != nil {
		return "", nil
	}
	return text, nil
}

func (p *browserPage) EvalBool(ctx context.Context, expression string) bool {
	raw, err := p.Eval(ctx, expression)
	if err != nil {
		return false
	}
	var value bool
	json.Unmarshal(raw, &value)
	return value
}

// waitForEval polls a boolean expression until it is true or time runs out.
func (p *browserPage) waitForEval(ctx context.Context, expression string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		if p.EvalBool(ctx, expression) {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("timed out waiting for the page (%s)", clip([]byte(expression)))
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(400 * time.Millisecond):
		}
	}
}
