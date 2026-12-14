package httpapi

// Safety-gated features: MITM/TLS interception proxy + traffic capture,
// embedded-service reverse proxy / 1Proxy relay, plugin system, shell
// launch for CLI/ACP/conductor agents, and local radar/leaderboard.
//
// Every feature is off by default and enabled only from Settings
// (PUT /api/safety/settings). All routes live under /api/, so the panel
// password / OIDC middleware (allowPanel) protects them whenever panel
// auth is on. The MITM proxy binds to 127.0.0.1 unless the user changes
// mitmBind in Settings.
//
// JSON contract for the panel (readJSON rejects unknown fields):
//
//	GET  /api/safety/settings
//	     -> {"settings": SafetySettings, "warnings": {feature: text},
//	         "mitm": {"running": bool, "addr": string}}
//	PUT  /api/safety/settings   body: SafetySettings (full object)
//	     -> same as GET. Enabling mitm starts the proxy; disabling stops it.
//	GET  /api/safety/mitm/status
//	     -> {"enabled": bool, "running": bool, "addr": string,
//	         "bind": string, "port": int, "nonLoopback": bool}
//	POST /api/safety/mitm/start | /stop   (start requires mitmEnabled)
//	     -> status object above
//	GET  /api/safety/mitm/ca
//	     -> {"pem": string, "fingerprint": string, "path": string,
//	         "instructions": {"linux": text, "macos": text,
//	                          "windows": text, "node": text, "curl": text}}
//	POST /api/safety/mitm/ca/regenerate -> same as GET ca (new CA; restart
//	     the proxy and reinstall the certificate in clients)
//	GET  /api/safety/mitm/captures?limit=100
//	     -> {"captures": [Capture]}   (also logged in Activity, source "mitm")
//	GET  /api/safety/services
//	     -> {"enabled": bool, "allowHosts": [string],
//	         "relayUrlTemplate": "/api/safety/relay?url={url}"}
//	ANY  /api/safety/relay?url=https://host/path
//	     -> proxied response; 403 when relay is off or host not allow-listed
//	GET  /api/safety/plugins
//	     -> {"enabled": bool, "dir": string,
//	         "plugins": [{"manifest": {name, version, description,
//	                       permissions, command, timeoutSec},
//	                      "dir": string, "enabled": bool, "error": string}]}
//	PUT  /api/safety/plugins/{name}/enabled  body {"enabled": bool}
//	     -> {"name": string, "enabled": bool}
//	POST /api/safety/plugins/{name}/run      body {"input": any}
//	     -> {"output": any}
//	POST /api/safety/shell/preview  body {"binary": string, "args": [string]}
//	     -> {"command": string, "allowed": bool, "enabled": bool}
//	POST /api/safety/shell/preview  also returns confirmationToken when the
//	     command is allowed. The token is single-use and bound to that command.
//	POST /api/safety/shell/run
//	     body {"binary": string, "args": [string],
//	           "confirmationToken": string, "timeoutSec": int}
//	     -> {"command", "exitCode", "stdout", "stderr", "truncated",
//	         "durationMs"}; 403 unless shellEnabled, binary allow-listed,
//	         and confirmationToken was issued for this exact command
//	GET  /api/safety/radar
//	     -> {"enabled": bool, "sharing": bool, "radar": Radar}
//	POST /api/safety/radar/share -> {"shared": true}; 403 unless
//	     radarShareEnabled with a configured radarShareUrl
//
// SafetySettings fields: mitmEnabled, mitmBind, mitmPort, relayEnabled,
// relayAllowHosts[], pluginsEnabled, pluginDir, enabledPlugins[],
// shellEnabled, shellAllowBinaries[] (absolute paths), radarEnabled,
// radarShareEnabled, radarShareUrl.

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"airoute/server/internal/safety"
	"airoute/server/internal/store"
)

// shellGrant is a server-issued, one-time confirmation for one exact command.
type shellGrant struct {
	command string
	expires time.Time
}

const shellGrantTTL = 2 * time.Minute

var safetyWarnings = map[string]string{
	"mitm":     "The MITM proxy decrypts HTTPS traffic from clients that trust its local CA. Only enable it on your own machine, install the CA only where you need capture, and remove it when done.",
	"relay":    "The relay proxies requests to allow-listed hosts only. Anyone who can reach this panel can use it, so keep the allow-list short.",
	"plugins":  "Plugins are external programs from a folder you choose. They run with your user permissions; enable only plugins you trust.",
	"shell":    "Shell launch runs allow-listed binaries with your user permissions. The panel must have a password, and the server issues a one-time token for the exact command before it runs.",
	"localCli": "Local CLI executors (Auggie, Codex app-server, Devin CLI, ZCode) spawn a binary on ordinary chat requests. They stay off until you enable them and allow-list each absolute path. The shell allow-list also counts when shell launch is on.",
	"radar":    "Radar stats are computed locally from your usage. Nothing leaves this machine unless you separately enable sharing to a URL you configure.",
}

func (s *Server) safetyRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/safety/settings", s.safetySettings)
	mux.HandleFunc("PUT /api/safety/settings", s.saveSafetySettings)
	mux.HandleFunc("GET /api/safety/mitm/status", s.mitmStatus)
	mux.HandleFunc("POST /api/safety/mitm/start", s.mitmStart)
	mux.HandleFunc("POST /api/safety/mitm/stop", s.mitmStop)
	mux.HandleFunc("GET /api/safety/mitm/ca", s.mitmCA)
	mux.HandleFunc("POST /api/safety/mitm/ca/regenerate", s.mitmRegenerateCA)
	mux.HandleFunc("GET /api/safety/mitm/captures", s.mitmCaptures)
	mux.HandleFunc("GET /api/safety/services", s.safetyServices)
	mux.HandleFunc("/api/safety/relay", s.safetyRelay)
	mux.HandleFunc("GET /api/safety/plugins", s.listPlugins)
	mux.HandleFunc("PUT /api/safety/plugins/{name}/enabled", s.setPluginEnabled)
	mux.HandleFunc("POST /api/safety/plugins/{name}/run", s.runPlugin)
	mux.HandleFunc("POST /api/safety/shell/preview", s.shellPreview)
	mux.HandleFunc("POST /api/safety/shell/run", s.shellRun)
	mux.HandleFunc("GET /api/safety/radar", s.getRadar)
	mux.HandleFunc("POST /api/safety/radar/share", s.shareRadar)
}

func (s *Server) safetyConfig(w http.ResponseWriter) (store.SafetySettings, bool) {
	cfg, err := s.Store.SafetySettings()
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return cfg, false
	}
	return cfg, true
}

func featureOff(w http.ResponseWriter, name string) {
	writeAPIError(w, http.StatusForbidden, name+" is off. Enable it in Settings first.")
}

// safetyDir is where the MITM CA lives, inside the data directory.
func (s *Server) safetyDir() string {
	return filepath.Join(s.DataDir, "safety")
}

// mitmProxy returns the running-or-idle proxy, creating it (and the CA)
// on first use. Capture is wired into Activity with source "mitm".
func (s *Server) mitmProxy() (*safety.Proxy, *safety.CA, error) {
	s.safetyMu.Lock()
	defer s.safetyMu.Unlock()
	if s.safetyProxy != nil && s.safetyCA != nil {
		return s.safetyProxy, s.safetyCA, nil
	}
	ca, err := safety.EnsureCA(s.safetyDir())
	if err != nil {
		return nil, nil, err
	}
	s.safetyCA = ca
	s.safetyProxy = safety.NewProxy(ca, nil, func(c safety.Capture) {
		_ = s.Store.AddLog(store.LogInput{
			Source:       "mitm",
			ModelID:      c.Host,
			StatusCode:   c.StatusCode,
			LatencyMS:    c.LatencyMS,
			ErrorMessage: scrubSecrets(c.Error),
			Request:      c.ReqPreview,
			RouteNote:    c.Method + " " + scrubURLForDisplay(c.URL),
		})
	})
	return s.safetyProxy, ca, nil
}

func (s *Server) safetySettings(w http.ResponseWriter, _ *http.Request) {
	cfg, ok := s.safetyConfig(w)
	if !ok {
		return
	}
	s.writeSafetySettings(w, cfg)
}

func (s *Server) saveSafetySettings(w http.ResponseWriter, r *http.Request) {
	var body store.SafetySettings
	if err := readJSON(r, &body); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	cfg, err := s.Store.SaveSafetySettings(body)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	// Apply the MITM toggle immediately so Settings is the single switch.
	if cfg.MitmEnabled {
		proxy, _, err := s.mitmProxy()
		if err != nil {
			writeAPIError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if err := proxy.Start(cfg.MitmBind, cfg.MitmPort); err != nil {
			writeAPIError(w, http.StatusBadRequest, err.Error())
			return
		}
	} else if s.safetyProxy != nil {
		s.safetyProxy.Stop()
	}
	s.writeSafetySettings(w, cfg)
}

func (s *Server) writeSafetySettings(w http.ResponseWriter, cfg store.SafetySettings) {
	running, addr := false, ""
	if s.safetyProxy != nil {
		running, addr = s.safetyProxy.Running()
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"settings": cfg,
		"warnings": safetyWarnings,
		"mitm":     map[string]any{"running": running, "addr": addr},
	})
}

func (s *Server) mitmStatusBody(cfg store.SafetySettings) map[string]any {
	running, addr := false, ""
	if s.safetyProxy != nil {
		running, addr = s.safetyProxy.Running()
	}
	nonLoopback := false
	if ip := net.ParseIP(cfg.MitmBind); ip != nil && !ip.IsLoopback() {
		nonLoopback = true
	}
	return map[string]any{
		"enabled": cfg.MitmEnabled, "running": running, "addr": addr,
		"bind": cfg.MitmBind, "port": cfg.MitmPort, "nonLoopback": nonLoopback,
	}
}

func (s *Server) mitmStatus(w http.ResponseWriter, _ *http.Request) {
	cfg, ok := s.safetyConfig(w)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, s.mitmStatusBody(cfg))
}

func (s *Server) mitmStart(w http.ResponseWriter, _ *http.Request) {
	cfg, ok := s.safetyConfig(w)
	if !ok {
		return
	}
	if !cfg.MitmEnabled {
		featureOff(w, "MITM proxy")
		return
	}
	proxy, _, err := s.mitmProxy()
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := proxy.Start(cfg.MitmBind, cfg.MitmPort); err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.mitmStatusBody(cfg))
}

func (s *Server) mitmStop(w http.ResponseWriter, _ *http.Request) {
	cfg, ok := s.safetyConfig(w)
	if !ok {
		return
	}
	if s.safetyProxy != nil {
		s.safetyProxy.Stop()
	}
	writeJSON(w, http.StatusOK, s.mitmStatusBody(cfg))
}

func (s *Server) writeCA(w http.ResponseWriter, ca *safety.CA) {
	writeJSON(w, http.StatusOK, map[string]any{
		"pem":          ca.PEM(),
		"fingerprint":  ca.Fingerprint(),
		"path":         ca.CertPath(),
		"instructions": ca.InstallInstructions(),
	})
}

func (s *Server) mitmCA(w http.ResponseWriter, _ *http.Request) {
	cfg, ok := s.safetyConfig(w)
	if !ok {
		return
	}
	if !cfg.MitmEnabled {
		featureOff(w, "MITM proxy")
		return
	}
	_, ca, err := s.mitmProxy()
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.writeCA(w, ca)
}

func (s *Server) mitmRegenerateCA(w http.ResponseWriter, _ *http.Request) {
	cfg, ok := s.safetyConfig(w)
	if !ok {
		return
	}
	if !cfg.MitmEnabled {
		featureOff(w, "MITM proxy")
		return
	}
	ca, err := safety.RegenerateCA(s.safetyDir())
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.safetyMu.Lock()
	if s.safetyProxy != nil {
		s.safetyProxy.Stop()
	}
	s.safetyProxy, s.safetyCA = nil, nil
	s.safetyMu.Unlock()
	s.writeCA(w, ca)
}

func (s *Server) mitmCaptures(w http.ResponseWriter, r *http.Request) {
	cfg, ok := s.safetyConfig(w)
	if !ok {
		return
	}
	if !cfg.MitmEnabled {
		featureOff(w, "MITM proxy")
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	captures := []safety.Capture{}
	if s.safetyProxy != nil {
		captures = s.safetyProxy.Captures(limit)
	}
	writeJSON(w, http.StatusOK, map[string]any{"captures": captures})
}

func (s *Server) safetyServices(w http.ResponseWriter, _ *http.Request) {
	cfg, ok := s.safetyConfig(w)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"enabled":          cfg.RelayEnabled,
		"allowHosts":       cfg.RelayAllowHosts,
		"relayUrlTemplate": "/api/safety/relay?url={url}",
		"warning":          safetyWarnings["relay"],
	})
}

func (s *Server) safetyRelay(w http.ResponseWriter, r *http.Request) {
	cfg, ok := s.safetyConfig(w)
	if !ok {
		return
	}
	if !cfg.RelayEnabled {
		featureOff(w, "Service relay")
		return
	}
	safety.RelayHandler(cfg.RelayAllowHosts, nil)(w, r)
}

func (s *Server) listPlugins(w http.ResponseWriter, _ *http.Request) {
	cfg, ok := s.safetyConfig(w)
	if !ok {
		return
	}
	plugins, err := safety.DiscoverPlugins(cfg.PluginDir, cfg.EnabledPlugins)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"enabled": cfg.PluginsEnabled, "dir": cfg.PluginDir, "plugins": plugins,
		"warning": safetyWarnings["plugins"],
	})
}

func (s *Server) setPluginEnabled(w http.ResponseWriter, r *http.Request) {
	cfg, ok := s.safetyConfig(w)
	if !ok {
		return
	}
	var body struct {
		Enabled bool `json:"enabled"`
	}
	if err := readJSON(r, &body); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	name := r.PathValue("name")
	plugins, err := safety.DiscoverPlugins(cfg.PluginDir, cfg.EnabledPlugins)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	found := false
	for _, plugin := range plugins {
		if plugin.Manifest.Name == name {
			found = true
			if body.Enabled && plugin.Error != "" {
				writeAPIError(w, http.StatusBadRequest, "plugin cannot be enabled: "+plugin.Error)
				return
			}
		}
	}
	if !found {
		writeAPIError(w, http.StatusNotFound, "plugin not found in the plugin folder")
		return
	}
	enabled := []string{}
	for _, existing := range cfg.EnabledPlugins {
		if existing != name {
			enabled = append(enabled, existing)
		}
	}
	if body.Enabled {
		enabled = append(enabled, name)
	}
	cfg.EnabledPlugins = enabled
	if _, err := s.Store.SaveSafetySettings(cfg); err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"name": name, "enabled": body.Enabled})
}

func (s *Server) runPlugin(w http.ResponseWriter, r *http.Request) {
	cfg, ok := s.safetyConfig(w)
	if !ok {
		return
	}
	if !cfg.PluginsEnabled {
		featureOff(w, "Plugins")
		return
	}
	var body struct {
		Input json.RawMessage `json:"input"`
	}
	if err := readJSON(r, &body); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	output, err := safety.RunPlugin(r.Context(), cfg.PluginDir, cfg.EnabledPlugins, r.PathValue("name"), body.Input)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"output": output})
}

func (s *Server) shellPreview(w http.ResponseWriter, r *http.Request) {
	cfg, ok := s.safetyConfig(w)
	if !ok {
		return
	}
	var body struct {
		Binary string   `json:"binary"`
		Args   []string `json:"args"`
	}
	if err := readJSON(r, &body); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	command := safety.ShellPreview(body.Binary, body.Args)
	allowed := cfg.ShellEnabled && safety.ShellAllowed(cfg.ShellAllowBinaries, body.Binary)
	payload := map[string]any{
		"command": command,
		"allowed": allowed,
		"enabled": cfg.ShellEnabled,
		"warning": safetyWarnings["shell"],
	}
	if allowed {
		payload["confirmationToken"] = s.issueShellGrant(command)
	}
	writeJSON(w, http.StatusOK, payload)
}

func (s *Server) shellRun(w http.ResponseWriter, r *http.Request) {
	cfg, ok := s.safetyConfig(w)
	if !ok {
		return
	}
	if !cfg.ShellEnabled {
		featureOff(w, "Shell launch")
		return
	}
	var body struct {
		Binary            string   `json:"binary"`
		Args              []string `json:"args"`
		ConfirmationToken string   `json:"confirmationToken"`
		TimeoutSec        int      `json:"timeoutSec"`
	}
	if err := readJSON(r, &body); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	command := safety.ShellPreview(body.Binary, body.Args)
	if !s.consumeShellGrant(body.ConfirmationToken, command) {
		writeAPIError(w, http.StatusForbidden,
			"a one-time confirmation token for this exact command is required: "+command)
		return
	}
	result, err := safety.RunShell(r.Context(), cfg.ShellAllowBinaries, body.Binary, body.Args, body.TimeoutSec)
	if err != nil && result.Command == "" {
		writeAPIError(w, http.StatusForbidden, err.Error())
		return
	}
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"result": result, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) issueShellGrant(command string) string {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return ""
	}
	token := hex.EncodeToString(raw)
	s.confirmMu.Lock()
	defer s.confirmMu.Unlock()
	if s.shellGrants == nil {
		s.shellGrants = map[string]shellGrant{}
	}
	now := time.Now()
	for key, grant := range s.shellGrants {
		if now.After(grant.expires) {
			delete(s.shellGrants, key)
		}
	}
	s.shellGrants[token] = shellGrant{command: command, expires: now.Add(shellGrantTTL)}
	return token
}

func (s *Server) consumeShellGrant(token, command string) bool {
	token = strings.TrimSpace(token)
	if token == "" {
		return false
	}
	s.confirmMu.Lock()
	defer s.confirmMu.Unlock()
	grant, ok := s.shellGrants[token]
	if !ok || time.Now().After(grant.expires) || grant.command != command {
		return false
	}
	delete(s.shellGrants, token)
	return true
}

func (s *Server) radarStats() (safety.Radar, error) {
	rows, err := s.Store.Usage()
	if err != nil {
		return safety.Radar{}, err
	}
	stats := make([]safety.UsageStat, 0, len(rows))
	for _, row := range rows {
		if strings.TrimSpace(row.ModelID) == "" {
			continue
		}
		stats = append(stats, safety.UsageStat{
			ModelID: row.ModelID, Requests: row.Requests, Errors: row.Errors,
			PromptTokens: row.PromptTokens, CompletionTokens: row.CompletionTokens,
			CostUSD: row.CostUSD,
		})
	}
	return safety.ComputeRadar(stats), nil
}

func (s *Server) getRadar(w http.ResponseWriter, _ *http.Request) {
	cfg, ok := s.safetyConfig(w)
	if !ok {
		return
	}
	if !cfg.RadarEnabled {
		featureOff(w, "Radar")
		return
	}
	radar, err := s.radarStats()
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	radar.Sharing = cfg.RadarShareEnabled
	writeJSON(w, http.StatusOK, map[string]any{
		"enabled": true, "sharing": cfg.RadarShareEnabled, "radar": radar,
		"warning": safetyWarnings["radar"],
	})
}

func (s *Server) shareRadar(w http.ResponseWriter, r *http.Request) {
	cfg, ok := s.safetyConfig(w)
	if !ok {
		return
	}
	if !cfg.RadarEnabled {
		featureOff(w, "Radar")
		return
	}
	if !cfg.RadarShareEnabled || cfg.RadarShareURL == "" {
		writeAPIError(w, http.StatusForbidden,
			"Radar sharing is off. Enable it in Settings with a share URL first.")
		return
	}
	radar, err := s.radarStats()
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := safety.ShareRadar(r.Context(), cfg.RadarShareURL, radar); err != nil {
		writeAPIError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"shared": true})
}
