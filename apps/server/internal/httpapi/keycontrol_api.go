package httpapi

import (
	"errors"
	"net/http"

	"airoute/server/internal/store"
)

// authorizeScope authenticates a router key and enforces its scope policy.
func (s *Server) authorizeScope(w http.ResponseWriter, r *http.Request, scope string) (string, bool) {
	keyID, ok := s.authorize(w, r)
	if !ok {
		return "", false
	}
	if err := s.Store.CheckKeyScope(keyID, scope); err != nil {
		writeKeyPolicyError(w, err)
		return "", false
	}
	return keyID, true
}

func writeKeyPolicyError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrKeyExpired):
		writeOpenAIError(w, http.StatusUnauthorized, err.Error(), "authentication_error", "key_expired")
	case errors.Is(err, store.ErrKeyScope):
		writeOpenAIError(w, http.StatusForbidden, err.Error(), "permission_error", "insufficient_scope")
	case errors.Is(err, store.ErrKeyModelNotAllowed):
		writeOpenAIError(w, http.StatusForbidden, err.Error(), "permission_error", "model_not_allowed")
	case errors.Is(err, store.ErrKeyProviderNotAllowed):
		writeOpenAIError(w, http.StatusForbidden, err.Error(), "permission_error", "provider_not_allowed")
	case errors.Is(err, store.ErrBudget), errors.Is(err, store.ErrTeamBudget):
		writeOpenAIError(w, http.StatusTooManyRequests, err.Error(), "insufficient_quota", "budget_exceeded")
	case errors.Is(err, store.ErrKeyRateLimit):
		w.Header().Set("Retry-After", "60")
		writeOpenAIError(w, http.StatusTooManyRequests, err.Error(), "rate_limit_error", "rate_limit_exceeded")
	default:
		writeOpenAIError(w, http.StatusInternalServerError, err.Error(), "server_error", "internal_error")
	}
}

// keyPolicyStatus maps a key-policy error to HTTP status + error code.
func keyPolicyStatus(err error) (int, string) {
	switch {
	case errors.Is(err, store.ErrKeyRateLimit):
		return http.StatusTooManyRequests, "rate_limit_exceeded"
	case errors.Is(err, store.ErrBudget), errors.Is(err, store.ErrTeamBudget):
		return http.StatusTooManyRequests, "budget_exceeded"
	case errors.Is(err, store.ErrKeyProviderNotAllowed):
		return http.StatusForbidden, "provider_not_allowed"
	case errors.Is(err, store.ErrKeyExpired):
		return http.StatusUnauthorized, "key_expired"
	default:
		return http.StatusForbidden, "model_not_allowed"
	}
}

// checkKeyModelProvider enforces the full per-key policy for one
// model/provider pair: model and provider allow-lists, RPM/TPM, and the
// monthly key/team budgets. Every gateway route that spends provider
// quota must call this (or checkKeyProvider) before dispatch; scope and
// expiry alone (authorizeScope) are not enough. keyID "" is the panel
// playground, which has no key policy.
func (s *Server) checkKeyModelProvider(keyID, model, provider string) error {
	if err := s.checkKeyAllowList(keyID, model, provider); err != nil {
		return err
	}
	return s.checkKeyLimits(keyID)
}

// checkKeyAllowList is the allow-list half of checkKeyModelProvider,
// without RPM/TPM/budget. Routes that must check two model spellings
// (asked + resolved) or check early and again late use this for the
// extra check: checkKeyLimits reserves an RPM slot, so running it
// twice in one request would count the request twice (and reject the
// first request outright when the limit is 1).
func (s *Server) checkKeyAllowList(keyID, model, provider string) error {
	if keyID == "" {
		return nil
	}
	policy, err := s.Store.KeyPolicyFor(keyID)
	if err != nil {
		return err
	}
	if model != "" && !policy.ModelAllowed(model) {
		return store.ErrKeyModelNotAllowed
	}
	if provider != "" && !policy.ProviderAllowed(provider) {
		return store.ErrKeyProviderNotAllowed
	}
	return nil
}

// checkKeyProvider is checkKeyModelProvider for routes where the model
// is not knowable up front (provider passthrough, web search). A key
// with a model allow-list cannot use such a route at all, because the
// route cannot prove the eventual model is allowed.
func (s *Server) checkKeyProvider(keyID, provider string) error {
	if err := s.checkKeyProviderAllowList(keyID, provider); err != nil {
		return err
	}
	return s.checkKeyLimits(keyID)
}

// checkKeyProviderAllowList is the allow-list half of
// checkKeyProvider; see checkKeyAllowList for why it is separate.
func (s *Server) checkKeyProviderAllowList(keyID, provider string) error {
	if keyID == "" {
		return nil
	}
	policy, err := s.Store.KeyPolicyFor(keyID)
	if err != nil {
		return err
	}
	if len(policy.AllowedModels) > 0 {
		return store.ErrKeyModelNotAllowed
	}
	if provider != "" && !policy.ProviderAllowed(provider) {
		return store.ErrKeyProviderNotAllowed
	}
	return nil
}

// checkKeyLimits enforces RPM/TPM plus key and team budgets. It
// reserves an RPM slot: call it at most once per request.
func (s *Server) checkKeyLimits(keyID string) error {
	if keyID == "" {
		return nil
	}
	if err := s.Store.RejectIfKeyRateLimited(keyID); err != nil {
		return err
	}
	return s.checkKeyBudgets(keyID)
}

// checkKeyBudgets enforces key and team budgets without reserving an
// RPM slot, for routes that already rate-checked earlier.
func (s *Server) checkKeyBudgets(keyID string) error {
	if keyID == "" {
		return nil
	}
	if err := s.Store.RejectIfOverBudget(keyID); err != nil {
		return err
	}
	return s.Store.RejectIfTeamBudget(keyID)
}

type keyBody struct {
	Name       string `json:"name"`
	TemplateID string `json:"templateId"`
	store.KeyPolicy
}

func (s *Server) updateKey(w http.ResponseWriter, r *http.Request) {
	var body keyBody
	if err := readJSON(r, &body); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	item, err := s.Store.UpdateRouterKey(r.PathValue("id"), body.Name, body.KeyPolicy)
	if errors.Is(err, store.ErrNotFound) {
		writeAPIError(w, http.StatusNotFound, "key not found")
		return
	}
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) listKeyTemplates(w http.ResponseWriter, _ *http.Request) {
	items, err := s.Store.ListKeyTemplates()
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"templates": items, "scopes": store.KeyScopes})
}

func (s *Server) createKeyTemplate(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name string `json:"name"`
		store.KeyPolicy
	}
	if err := readJSON(r, &body); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	item, err := s.Store.CreateKeyTemplate(body.Name, body.KeyPolicy)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, item)
}

func (s *Server) deleteKeyTemplate(w http.ResponseWriter, r *http.Request) {
	if err := s.Store.DeleteKeyTemplate(r.PathValue("id")); errors.Is(err, store.ErrNotFound) {
		writeAPIError(w, http.StatusNotFound, "template not found")
		return
	} else if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// checkKeyProviderOnly enforces provider allow-list + rate limit for
// paths that do not name a single model (passthrough, search,
// moderations). A key restricted to specific models may not use
// passthrough at all, since it can reach any model on the provider.
func (s *Server) checkKeyProviderOnly(keyID, provider string, modelRestricted bool) error {
	if keyID == "" {
		return nil
	}
	policy, err := s.Store.KeyPolicyFor(keyID)
	if err != nil {
		return err
	}
	if modelRestricted && len(policy.AllowedModels) > 0 {
		return store.ErrKeyModelNotAllowed
	}
	if provider != "" && !policy.ProviderAllowed(provider) {
		return store.ErrKeyProviderNotAllowed
	}
	return s.Store.RejectIfKeyRateLimited(keyID)
}
