package httpapi

import (
	"crypto/rand"
	"encoding/base64"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"airoute/server/internal/catalog"
	"airoute/server/internal/oauthflow"
	"airoute/server/internal/store"
)

type oauthPending struct {
	DeviceCode string
	ClientID   string
	TokenURL   string
	Interval   time.Duration
	Verifier   string
	Redirect   string
	State      string
	Slug       string
}

func (s *Server) oauthDevice(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	def, ok := catalog.BySlug(slug)
	if !ok {
		writeAPIError(w, http.StatusNotFound, "provider not found")
		return
	}
	spec, specOK := catalog.OAuth(slug)
	if def.Protocol != catalog.ProtocolOAuthDevice && !(specOK && spec.Flow == "device") {
		writeAPIError(w, http.StatusBadRequest, "this provider does not use device sign-in")
		return
	}
	var body struct {
		ClientID string `json:"clientId"`
	}
	if err := readJSON(r, &body); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	clientID := strings.TrimSpace(body.ClientID)
	if clientID == "" {
		clientID = spec.ClientID
	}
	if clientID == "" {
		env := spec.ClientIDEnv
		if env == "" {
			env = "the provider OAuth client id"
		}
		writeAPIError(w, http.StatusBadRequest, "set "+env+" or paste the OAuth client id")
		return
	}
	deviceURL := spec.DeviceURL
	tokenURL := spec.TokenURL
	if spec.FromBase || deviceURL == "" {
		base, _, _, _, err := s.Store.ProviderSecret(slug)
		if err != nil {
			writeAPIError(w, http.StatusBadRequest, "set the enterprise base URL first")
			return
		}
		base = strings.TrimRight(strings.TrimSpace(base), "/")
		if base == "" {
			writeAPIError(w, http.StatusBadRequest, "set the enterprise base URL first")
			return
		}
		deviceURL = base + "/login/device/code"
		tokenURL = base + "/login/oauth/access_token"
	}
	form := url.Values{}
	form.Set("client_id", clientID)
	if spec.Scopes != "" {
		form.Set("scope", spec.Scopes)
	} else {
		form.Set("scope", "read:user")
	}
	header := http.Header{}
	header.Set("Content-Type", "application/x-www-form-urlencoded")
	header.Set("Accept", "application/json")
	resp, err := s.OpenAI.Send(r.Context(), http.MethodPost, deviceURL, []byte(form.Encode()), header)
	if err != nil {
		writeAPIError(w, http.StatusBadGateway, err.Error())
		return
	}
	defer resp.Body.Close()
	payload, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 400 {
		writeAPIError(w, http.StatusBadGateway, upstreamErrorMessage(payload))
		return
	}
	code, err := oauthflow.ParseDevice(payload)
	if err != nil {
		writeAPIError(w, http.StatusBadGateway, err.Error())
		return
	}
	s.oauthMu.Lock()
	if s.oauthPending == nil {
		s.oauthPending = map[string]oauthPending{}
	}
	s.oauthPending[slug] = oauthPending{
		Slug: slug, DeviceCode: code.DeviceCode, ClientID: clientID,
		TokenURL: tokenURL, Interval: time.Duration(code.Interval) * time.Second,
	}
	s.oauthMu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{
		"userCode": code.UserCode, "verificationUri": code.VerificationURI, "interval": code.Interval,
	})
}

func (s *Server) oauthPoll(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	s.oauthMu.Lock()
	pending, ok := s.oauthPending[slug]
	s.oauthMu.Unlock()
	if !ok {
		writeAPIError(w, http.StatusBadRequest, "start sign-in first")
		return
	}
	form := url.Values{}
	form.Set("client_id", pending.ClientID)
	form.Set("device_code", pending.DeviceCode)
	form.Set("grant_type", "urn:ietf:params:oauth:grant-type:device_code")
	header := http.Header{}
	header.Set("Content-Type", "application/x-www-form-urlencoded")
	header.Set("Accept", "application/json")
	resp, err := s.OpenAI.Send(r.Context(), http.MethodPost, pending.TokenURL, []byte(form.Encode()), header)
	if err != nil {
		writeAPIError(w, http.StatusBadGateway, err.Error())
		return
	}
	defer resp.Body.Close()
	payload, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	token, err := oauthflow.ParseToken(payload)
	if err != nil && (err.Error() == "authorization_pending" || err.Error() == "slow_down") {
		writeJSON(w, http.StatusAccepted, map[string]any{"pending": true})
		return
	}
	if err != nil {
		writeAPIError(w, http.StatusBadGateway, err.Error())
		return
	}
	token.ClientID = pending.ClientID
	token.TokenURL = pending.TokenURL
	saved := oauthflow.Encode(token)
	if _, err := s.Store.UpdateProvider(slug, store.ProviderUpdate{APIKey: &saved}); err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.oauthMu.Lock()
	delete(s.oauthPending, slug)
	s.oauthMu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"pending": false, "saved": true})
}

func (s *Server) oauthPKCE(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	spec, ok := catalog.OAuth(slug)
	if !ok || spec.Flow != "pkce" {
		writeAPIError(w, http.StatusBadRequest, "this provider does not use browser sign-in")
		return
	}
	var body struct {
		ClientID string `json:"clientId"`
	}
	_ = readJSON(r, &body)
	clientID := strings.TrimSpace(body.ClientID)
	if clientID == "" {
		clientID = spec.ClientID
	}
	if clientID == "" {
		writeAPIError(w, http.StatusBadRequest, "set "+spec.ClientIDEnv+" or paste the OAuth client id. WowRouter does not ship this provider's client id.")
		return
	}
	verifier, challenge, err := oauthflow.Verifier()
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	raw := make([]byte, 16)
	if _, err = rand.Read(raw); err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	state := base64.RawURLEncoding.EncodeToString(raw)
	redirect := "http://" + r.Host + "/oauth/callback"
	authURL, err := oauthflow.AuthURL(spec.AuthorizeURL, clientID, redirect, challenge, state, spec.Scopes)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.oauthMu.Lock()
	if s.oauthPending == nil {
		s.oauthPending = map[string]oauthPending{}
	}
	pending := oauthPending{Slug: slug, ClientID: clientID, TokenURL: spec.TokenURL, Verifier: verifier, Redirect: redirect, State: state}
	s.oauthPending[slug] = pending
	s.oauthPending["state:"+state] = pending
	s.oauthMu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"url": authURL, "state": state})
}

func (s *Server) oauthCallback(w http.ResponseWriter, r *http.Request) {
	state := r.URL.Query().Get("state")
	code := r.URL.Query().Get("code")
	s.oauthMu.Lock()
	pending, ok := s.oauthPending["state:"+state]
	s.oauthMu.Unlock()
	if !ok || code == "" {
		http.Error(w, "sign-in session was not found", http.StatusBadRequest)
		return
	}
	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", code)
	form.Set("client_id", pending.ClientID)
	form.Set("code_verifier", pending.Verifier)
	form.Set("redirect_uri", pending.Redirect)
	header := http.Header{}
	header.Set("Content-Type", "application/x-www-form-urlencoded")
	header.Set("Accept", "application/json")
	resp, err := s.OpenAI.Send(r.Context(), http.MethodPost, pending.TokenURL, []byte(form.Encode()), header)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	payload, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	token, err := oauthflow.ParseToken(payload)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	token.ClientID = pending.ClientID
	token.TokenURL = pending.TokenURL
	saved := oauthflow.Encode(token)
	if _, err := s.Store.UpdateProvider(pending.Slug, store.ProviderUpdate{APIKey: &saved}); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	s.oauthMu.Lock()
	delete(s.oauthPending, pending.Slug)
	delete(s.oauthPending, "state:"+state)
	s.oauthMu.Unlock()
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = io.WriteString(w, "<!doctype html><title>WowRouter</title><p>Signed in. You can close this tab and return to the panel.</p>")
}

func (s *Server) pingAdapted(w http.ResponseWriter, r *http.Request, baseURL string) {
	header := http.Header{}
	header.Set("Accept", "application/json")
	resp, err := s.OpenAI.Send(r.Context(), http.MethodGet, strings.TrimRight(baseURL, "/"), nil, header)
	if err != nil {
		writeAPIError(w, http.StatusBadGateway, err.Error())
		return
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 500 {
		writeAPIError(w, http.StatusBadGateway, "the provider returned "+resp.Status)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "status": resp.StatusCode})
}
