package httpapi

import (
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"airoute/server/internal/store"
)

const (
	sessionCookie = "wowrouter_session"
	sessionTTL    = 14 * 24 * time.Hour
	signInMessage = "Sign in to use the panel."
)

func (s *Server) allowPanel(w http.ResponseWriter, r *http.Request) bool {
	// Ollama-dialect gateway routes share the /api/ prefix with the
	// panel but authenticate with a router key like /v1, so neither the
	// loopback-mutation rule nor the panel lock applies to them.
	if ollamaGatewayPath(r.URL.Path) {
		return true
	}
	// Sign-in endpoints must work from a remote/tunnel Host before a
	// session exists; they still reject cross-site Origin/Sec-Fetch so a
	// third-party page cannot drive them (login CSRF).
	if authEndpoint(r) {
		if !sameOriginRequest(r) {
			writeAPIError(w, http.StatusForbidden, "Cross-site sign-in requests are not accepted.")
			return false
		}
		return true
	}
	if effectiveStateChanging(r) && panelAPI(r.URL.Path) && !loopbackMutation(r) && !s.remoteMutationOK(r) {
		writeAPIError(w, http.StatusForbidden, "State-changing panel and API requests are only accepted from localhost, or remotely with a panel password sign-in from the same origin. Open the panel at http://127.0.0.1 or http://localhost, sign in, and reject any other Host or Origin.")
		return false
	}
	if !strings.HasPrefix(r.URL.Path, "/api/") {
		return true
	}
	if s.Store == nil {
		return true
	}
	on, err := s.Store.PanelLocked()
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return false
	}
	_, role, ok, err := s.currentIdentity(r)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return false
	}
	// DNS-rebinding / remote-read guard: panel API reads (not just
	// mutations) require a literal loopback Host, or a signed-in session
	// when the panel is locked (remote/tunnel panel). With no password
	// set, a non-loopback Host gets nothing: a rebound attacker origin
	// must not read keys, activity, backups or captures.
	if !loopbackHost(requestHost(r)) && !(on && ok) {
		if on {
			writeAPIError(w, http.StatusUnauthorized, signInMessage)
		} else {
			writeAPIError(w, http.StatusForbidden, "Panel API requests are only accepted from localhost until a panel password is set. Open the panel at http://127.0.0.1 or http://localhost, or set a panel password for remote use.")
		}
		return false
	}
	if !on {
		return true
	}
	if !ok {
		writeAPIError(w, http.StatusUnauthorized, signInMessage)
		return false
	}
	// RBAC: legacy / no-role sessions are admin (currentIdentity maps
	// them). Viewer is read-only and cannot read secret-bearing surfaces
	// (backup download, MITM captures/CA, activity export). Operator
	// runs day-to-day operations but cannot touch admin surfaces:
	// security, safety gates (shell/MITM/plugins/relay), tunnels/sync,
	// auth/OIDC settings, backups, guards (upstream proxy), client
	// config writes, Zed credential import, desktop persistence, or
	// shutdown. Logout stays open to every role.
	if role != store.RoleAdmin && !(r.URL.Path == "/api/session" && r.Method == http.MethodDelete) {
		if role == store.RoleViewer && (effectiveStateChanging(r) || sensitivePanelRead(r.URL.Path)) {
			writeAPIError(w, http.StatusForbidden, "Viewer accounts are read-only and cannot access that.")
			return false
		}
		if role != store.RoleViewer && ((effectiveStateChanging(r) && adminOnlyPanelPath(r.URL.Path)) || sensitivePanelRead(r.URL.Path)) {
			writeAPIError(w, http.StatusForbidden, "Only an admin can do that.")
			return false
		}
	}
	return true
}

// authEndpoint reports the unauthenticated sign-in routes.
func authEndpoint(r *http.Request) bool {
	switch {
	case r.URL.Path == "/api/session" && (r.Method == http.MethodGet || r.Method == http.MethodPost):
		return true
	case r.Method == http.MethodPost && (r.URL.Path == "/api/session/totp" ||
		r.URL.Path == "/api/session/passkey/options" ||
		r.URL.Path == "/api/session/passkey/verify"):
		return true
	case r.URL.Path == "/api/oidc/start" || r.URL.Path == "/api/oidc/callback":
		return true
	}
	return false
}

// sameOriginRequest rejects cross-site Origin/Referer/Sec-Fetch on
// sign-in endpoints while allowing a same-origin remote panel.
func sameOriginRequest(r *http.Request) bool {
	host := requestHost(r)
	for _, header := range []string{"Origin", "Referer"} {
		value := strings.TrimSpace(r.Header.Get(header))
		if value == "" {
			continue
		}
		parsed, err := url.Parse(value)
		if err != nil || !strings.EqualFold(parsed.Host, host) {
			return false
		}
	}
	switch strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site"))) {
	case "", "same-origin", "none":
		return true
	default:
		return false
	}
}

// effectiveStateChanging covers routes that mutate or proxy despite a
// GET method (safety relay, compression model download).
func effectiveStateChanging(r *http.Request) bool {
	if stateChanging(r.Method) {
		return true
	}
	if r.URL.Path == "/api/safety/relay" {
		return true
	}
	return strings.HasPrefix(r.URL.Path, "/api/compression/models/") &&
		strings.HasSuffix(r.URL.Path, "/download")
}

func adminOnlyPanelPath(path string) bool {
	for _, prefix := range []string{
		"/api/security/", "/api/safety/", "/api/remote/", "/api/settings/",
		"/api/backups", "/api/clients/setup", "/api/guards", "/api/shutdown",
		"/api/providers/zed/", "/api/desktop",
	} {
		if strings.HasPrefix(path, prefix) {
			return true
		}
	}
	return false
}

// sensitivePanelRead is a GET whose body is secret-bearing (full DB
// backup, intercepted traffic, CA, activity export, stored CCR content,
// local file/batch inventory, console/audit logs).
func sensitivePanelRead(path string) bool {
	switch {
	case strings.HasPrefix(path, "/api/backups/") && strings.HasSuffix(path, "/download"):
		return true
	case path == "/api/safety/mitm/captures" || path == "/api/safety/mitm/ca":
		return true
	case path == "/api/activity/export" || path == "/api/console" || path == "/api/audit":
		return true
	case strings.HasPrefix(path, "/api/compression/ccr"):
		return true
	case path == "/api/files/local" || path == "/api/batches/local":
		return true
	}
	return false
}

func (s *Server) getSession(w http.ResponseWriter, r *http.Request) {
	password, oidcOn, err := s.panelFlags()
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	ok, err := s.sessionOK(r)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	locked := password || oidcOn
	userID, role, _, _ := s.currentIdentity(r)
	writeJSON(w, http.StatusOK, map[string]any{
		"authRequired": locked, "password": password, "oidc": oidcOn,
		"authenticated": !locked || ok, "role": role, "userId": userID,
	})
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	on, err := s.panelOn()
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !on {
		writeAPIError(w, http.StatusBadRequest, "Password protection is off.")
		return
	}
	if !s.allowLogin(clientIP(r)) {
		writeAPIError(w, http.StatusTooManyRequests, "Too many sign-in attempts. Wait a few minutes and try again.")
		return
	}
	var body struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := readJSON(r, &body); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	userID, _, err := s.Store.AuthenticatePanel(body.Username, body.Password)
	if err != nil {
		s.noteLoginFailure(clientIP(r))
		if errors.Is(err, store.ErrPanelPassword) {
			writeAPIError(w, http.StatusUnauthorized, "Incorrect password.")
			return
		}
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	totpOn, err := s.Store.TOTPEnabled(userID)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if totpOn {
		// No session yet: a one-time challenge token (hash stored, 5
		// minutes) must be redeemed with a TOTP code.
		challenge, err := s.Store.CreateChallenge("totp-login", userID, "", 5*time.Minute)
		if err != nil {
			writeAPIError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"authRequired": true, "authenticated": false,
			"totpRequired": true, "challenge": challenge,
		})
		return
	}
	s.finishLogin(w, r, userID)
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if cookie, err := r.Cookie(sessionCookie); err == nil {
		_ = s.Store.DeleteSession(cookie.Value)
	}
	clearSessionCookie(w)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) savePanelAuth(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Enabled         bool   `json:"enabled"`
		Password        string `json:"password"`
		CurrentPassword string `json:"currentPassword"`
	}
	if err := readJSON(r, &body); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	wasOn, err := s.panelOn()
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := s.Store.ConfigurePanelAuth(body.Enabled, body.Password, body.CurrentPassword); err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, store.ErrPanelPassword) {
			status = http.StatusUnauthorized
		}
		writeAPIError(w, status, err.Error())
		return
	}
	nowOn, err := s.panelOn()
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	signedOut := wasOn && nowOn && strings.TrimSpace(body.Password) != ""
	if !wasOn && nowOn {
		token, expires, err := s.Store.CreateSession(sessionTTL)
		if err != nil {
			writeAPIError(w, http.StatusInternalServerError, err.Error())
			return
		}
		setSessionCookie(w, r, token, expires)
	}
	if signedOut || !nowOn {
		if cookie, err := r.Cookie(sessionCookie); err == nil {
			_ = s.Store.DeleteSession(cookie.Value)
		}
		clearSessionCookie(w)
	}
	writeJSON(w, http.StatusOK, map[string]any{"authRequired": nowOn, "signedOut": signedOut})
}

func (s *Server) panelOn() (bool, error) {
	if s.Store == nil {
		return false, nil
	}
	return s.Store.PanelAuthEnabled()
}

func (s *Server) panelFlags() (password bool, oidcOn bool, err error) {
	if s.Store == nil {
		return false, false, nil
	}
	password, err = s.Store.PanelAuthEnabled()
	if err != nil {
		return false, false, err
	}
	oidcOn, err = s.Store.OIDCEnabled()
	return password, oidcOn, err
}

func (s *Server) sessionOK(r *http.Request) (bool, error) {
	if s.Store == nil {
		return false, nil
	}
	cookie, err := r.Cookie(sessionCookie)
	if err != nil {
		return false, nil
	}
	return s.Store.ValidSession(cookie.Value)
}

func (s *Server) allowLogin(ip string) bool {
	s.loginMu.Lock()
	defer s.loginMu.Unlock()
	if s.loginAttempts == nil {
		s.loginAttempts = map[string][]time.Time{}
	}
	cutoff := time.Now().Add(-10 * time.Minute)
	kept := s.loginAttempts[ip][:0]
	for _, at := range s.loginAttempts[ip] {
		if at.After(cutoff) {
			kept = append(kept, at)
		}
	}
	if len(kept) == 0 {
		// Do not retain an entry per source IP forever.
		delete(s.loginAttempts, ip)
	} else {
		s.loginAttempts[ip] = kept
	}
	return len(kept) < 8
}

func (s *Server) noteLoginFailure(ip string) {
	s.loginMu.Lock()
	defer s.loginMu.Unlock()
	if s.loginAttempts == nil {
		s.loginAttempts = map[string][]time.Time{}
	}
	s.loginAttempts[ip] = append(s.loginAttempts[ip], time.Now())
}

func stateChanging(method string) bool {
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	default:
		return false
	}
}

// remoteMutationOK lets a signed-in remote panel (non-loopback bind or
// tunnel) make state-changing requests: a panel password must be set, the
// session cookie must be valid, and Origin/Referer when present must match
// the Host exactly (CSRF defence). Without a password this is always false,
// preserving the loopback-only default.
func (s *Server) remoteMutationOK(r *http.Request) bool {
	if s.Store == nil {
		return false
	}
	on, err := s.Store.PanelLocked()
	if err != nil || !on {
		return false
	}
	ok, err := s.sessionOK(r)
	if err != nil || !ok {
		return false
	}
	host := requestHost(r)
	for _, header := range []string{"Origin", "Referer"} {
		value := strings.TrimSpace(r.Header.Get(header))
		if value == "" {
			continue
		}
		parsed, err := url.Parse(value)
		if err != nil || !strings.EqualFold(parsed.Host, host) {
			return false
		}
	}
	switch strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site"))) {
	case "", "same-origin", "none":
		return true
	default:
		return false
	}
}

// panelAPI is the panel and its machine API. The public /v1 gateway stays
// reachable with a router key so remote clients can call chat.
func panelAPI(path string) bool {
	if ollamaGatewayPath(path) {
		return false
	}
	return strings.HasPrefix(path, "/api/") || path == "/mcp" || strings.HasPrefix(path, "/mcp/")
}

// loopbackMutation accepts only a literal loopback Host, and the same for
// Origin and Referer when the browser sends them. DNS-rebinding names
// (127.0.0.1.attacker.example, decimal IPs, localhost.evil.com) are rejected.
func loopbackMutation(r *http.Request) bool {
	if !loopbackHost(requestHost(r)) {
		return false
	}
	if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" {
		parsed, err := url.Parse(origin)
		if err != nil || !loopbackHost(parsed.Host) {
			return false
		}
	}
	if referer := strings.TrimSpace(r.Header.Get("Referer")); referer != "" {
		parsed, err := url.Parse(referer)
		if err != nil || !loopbackHost(parsed.Host) {
			return false
		}
	}
	switch strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site"))) {
	case "", "same-origin", "none":
		return true
	default:
		return false
	}
}

func requestHost(r *http.Request) string {
	if strings.TrimSpace(r.Host) != "" {
		return r.Host
	}
	return r.URL.Host
}

func loopbackHost(hostport string) bool {
	host := strings.TrimSpace(hostport)
	if host == "" {
		return false
	}
	if parsed, _, err := net.SplitHostPort(host); err == nil {
		host = parsed
	}
	host = strings.Trim(host, "[]")
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func setSessionCookie(w http.ResponseWriter, r *http.Request, token string, expires time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   r.TLS != nil,
		Expires:  expires,
		MaxAge:   int(time.Until(expires).Seconds()),
	})
}

func clearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
}
