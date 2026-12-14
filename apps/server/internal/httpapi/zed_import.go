package httpapi

import (
	"encoding/json"
	"net/http"

	"airoute/server/internal/provider/exec"
	"airoute/server/internal/store"
)

// Zed credential import, two steps like OmniRoute:
//   POST /api/providers/zed/discover
//     -> {success, zedInstalled, count, candidates:[{provider, service,
//        account, fingerprint}]}   (raw tokens never leave the server)
//   POST /api/providers/zed/import
//     body {confirmedAccounts:[{service, account, fingerprint}]}
//     -> re-reads the keychain, saves only confirmed credentials as
//        accounts on their own providers, returns {success, count, providers}
// Both sit behind the panel password via allowPanel.

var zedDiscover = exec.DiscoverZedCredentials

type zedCandidate struct {
	Provider    string `json:"provider"`
	Service     string `json:"service"`
	Account     string `json:"account"`
	Fingerprint string `json:"fingerprint"`
}

func (s *Server) zedDiscoverHandler(w http.ResponseWriter, r *http.Request) {
	if exec.ZedInDocker() {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{
			"success": false, "zedInstalled": false, "zedDockerEnvironment": true,
			"error": "WowRouter is running inside Docker and cannot access the host keychain. Paste the provider API keys manually instead.",
		})
		return
	}
	credentials, err := zedDiscover(r.Context())
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{
			"success": false, "zedInstalled": exec.ZedInstalled(), "error": err.Error(),
		})
		return
	}
	if len(credentials) == 0 && !exec.ZedInstalled() {
		writeJSON(w, http.StatusNotFound, map[string]any{
			"success": false, "zedInstalled": false, "zedDockerEnvironment": false,
			"error": "Zed IDE does not appear to be installed on this system.",
		})
		return
	}
	candidates := make([]zedCandidate, 0, len(credentials))
	for _, cred := range credentials {
		candidates = append(candidates, zedCandidate{
			Provider: cred.Provider, Service: cred.Service,
			Account: cred.Account, Fingerprint: cred.Fingerprint(),
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"success": true, "zedInstalled": true,
		"count": len(candidates), "candidates": candidates,
	})
}

func (s *Server) zedImportHandler(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ConfirmedAccounts []zedCandidate `json:"confirmedAccounts"`
	}
	raw, err := readBody(r, 1<<20)
	if err != nil || json.Unmarshal(raw, &body) != nil || len(body.ConfirmedAccounts) == 0 {
		writeAPIError(w, http.StatusBadRequest,
			"confirmedAccounts is required. Call POST /api/providers/zed/discover first, let the user pick which credentials to import, then POST {confirmedAccounts: [{service, account, fingerprint}]}")
		return
	}
	if exec.ZedInDocker() {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{
			"success": false, "zedInstalled": false, "zedDockerEnvironment": true,
			"error": "WowRouter is running inside Docker and cannot access the host keychain. Paste the provider API keys manually instead.",
		})
		return
	}
	// Re-read the keychain so the import set comes from live OS state.
	credentials, err := zedDiscover(r.Context())
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{
			"success": false, "error": err.Error(),
		})
		return
	}
	confirmed := map[string]bool{}
	for _, item := range body.ConfirmedAccounts {
		confirmed[item.Service+"|"+item.Account+"|"+item.Fingerprint] = true
	}
	var providers []string
	imported := 0
	for _, cred := range credentials {
		key := cred.Service + "|" + cred.Account + "|" + cred.Fingerprint()
		if !confirmed[key] {
			continue
		}
		name := "Zed import"
		if cred.Account != "" {
			name += " (" + cred.Account + ")"
		}
		token := cred.Token
		if _, err := s.Store.CreateAccount(cred.Provider, store.AccountInput{
			Name: &name, APIKey: &token,
		}); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{
				"success": false, "count": imported, "providers": providers,
				"error": "saving the " + cred.Provider + " credential failed: " + err.Error(),
			})
			return
		}
		imported++
		providers = append(providers, cred.Provider)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"success": true, "count": imported, "providers": providers,
	})
}
