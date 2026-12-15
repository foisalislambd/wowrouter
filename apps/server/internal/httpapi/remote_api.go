package httpapi

import (
	"net"
	"net/http"
	"os"
	"strconv"

	"airoute/server/internal/remote"
	"airoute/server/internal/store"
)

// Remote use (non-loopback bind, tunnels, config sync) is off by default.
// Tunnel start/stop and sync export/import additionally require a panel
// password to be set, on top of the normal allowPanel gate, so a tunnel
// can never publish an unauthenticated panel.

func (s *Server) tunnels() *remote.Manager {
	s.remoteMu.Lock()
	defer s.remoteMu.Unlock()
	if s.remoteTunnels == nil {
		s.remoteTunnels = &remote.Manager{}
	}
	return s.remoteTunnels
}

// CloseTunnels stops every running tunnel; app shutdown calls it so
// a tunnel does not keep publishing after the server stops.
func (s *Server) CloseTunnels() error {
	s.remoteMu.Lock()
	manager := s.remoteTunnels
	s.remoteMu.Unlock()
	if manager == nil {
		return nil
	}
	return manager.StopAll()
}

func (s *Server) remoteRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/remote/status", s.remoteStatus)
	mux.HandleFunc("POST /api/remote/tunnel/{provider}/start", s.tunnelStart)
	mux.HandleFunc("POST /api/remote/tunnel/{provider}/stop", s.tunnelStop)
	mux.HandleFunc("POST /api/remote/sync/export", s.syncExport)
	mux.HandleFunc("POST /api/remote/sync/import", s.syncImport)
}

// requirePanelPassword refuses risky remote actions until a panel password
// exists. OIDC alone is not accepted here: tunnel/sync actions must also
// work from the CLI with a password session.
func (s *Server) requirePanelPassword(w http.ResponseWriter) bool {
	on, err := s.panelOn()
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return false
	}
	if !on {
		writeAPIError(w, http.StatusForbidden, "Set a panel password first (Settings > Panel password). Tunnels and config sync stay off until then, so nothing publishes an unauthenticated panel.")
		return false
	}
	return true
}

func (s *Server) localPort() int {
	_, port, err := net.SplitHostPort(s.Addr)
	if err != nil {
		return 8787
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 {
		return 8787
	}
	return n
}

func (s *Server) remoteStatus(w http.ResponseWriter, _ *http.Request) {
	kind, err := remote.ClassifyAddr(s.Addr)
	if err != nil {
		kind = remote.BindLoopback
	}
	passwordOn, _ := s.panelOn()
	keys := 0
	if s.Store != nil {
		if list, err := s.Store.ListRouterKeys(); err == nil {
			keys = len(list)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"addr":          s.Addr,
		"bind":          string(kind),
		"allowRemote":   os.Getenv("WOWROUTER_ALLOW_REMOTE") == "1" || kind != remote.BindLoopback,
		"panelPassword": passwordOn,
		"routerKeys":    keys,
		"tunnels":       s.tunnels().Status(),
		"warning":       "A tunnel publishes this panel and API to anyone with the URL. Keep the panel password on, use router API keys for clients, and stop the tunnel when you are done. Tailscale serve stays inside your tailnet; cloudflared and ngrok quick tunnels are public.",
	})
}

func (s *Server) tunnelStart(w http.ResponseWriter, r *http.Request) {
	if !s.requirePanelPassword(w) {
		return
	}
	status, err := s.tunnels().Start(r.Context(), r.PathValue("provider"), s.localPort())
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, status)
}

func (s *Server) tunnelStop(w http.ResponseWriter, r *http.Request) {
	if !s.requirePanelPassword(w) {
		return
	}
	provider := r.PathValue("provider")
	if err := s.tunnels().Stop(provider); err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"provider": provider, "running": false})
}

type syncExportBody struct {
	Passphrase string `json:"passphrase"`
}

func (s *Server) syncExport(w http.ResponseWriter, r *http.Request) {
	if !s.requirePanelPassword(w) {
		return
	}
	var body syncExportBody
	if err := readJSON(r, &body); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	plaintext, err := s.Store.MarshalSyncConfig()
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	bundle, err := remote.EncryptBundle(plaintext, body.Passphrase)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"bundle": bundle,
		"note":   "Encrypted with your passphrase (PBKDF2-SHA256 + AES-256-GCM). Contains settings, combos, provider on/off and base URLs, skills, bookmarks and webhook URLs. It never contains provider API keys, OAuth tokens, router keys, webhook secrets or the panel password; re-enter those on the other machine.",
	})
}

type syncImportBody struct {
	Passphrase string        `json:"passphrase"`
	Bundle     remote.Bundle `json:"bundle"`
}

func (s *Server) syncImport(w http.ResponseWriter, r *http.Request) {
	if !s.requirePanelPassword(w) {
		return
	}
	var body syncImportBody
	if err := readJSON(r, &body); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	plaintext, err := remote.DecryptBundle(body.Bundle, body.Passphrase)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	config, err := store.UnmarshalSyncConfig(plaintext)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	report, err := s.Store.ImportConfig(config)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, report)
}
