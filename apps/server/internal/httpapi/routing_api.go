package httpapi

// Routing settings API: admission lanes, session affinity, account/session
// pools, STRICT_ZERO_COST, and model-capability overrides.
//
// All routes live under /api/, so the panel password / OIDC middleware
// (allowPanel, applied in Server.Handler) protects them whenever panel
// auth is on — the same pattern as safety_api.go. Lead wiring: call
// s.routingRoutes(mux) next to s.safetyRoutes(mux) in server.go.
//
// JSON contract (readJSON rejects unknown fields):
//
//	GET  /api/routing/settings
//	     -> {"settings": RoutingSettings, "strictZeroCostEnv": bool,
//	         "effectiveStrictZeroCost": bool}
//	PUT  /api/routing/settings
//	     body {"strictZeroCost": bool, "sessionAffinity": bool,
//	           "affinityTtlSeconds": int, "defaultSessionPool": string,
//	           "rules": [Rule]}   (pools/admission/overrides untouched)
//	     -> same as GET
//	GET  /api/routing/admission
//	     -> {"admission": AdmissionConfig, "stats": {"running": {lane: n},
//	         "queued": {lane: n}}}
//	PUT  /api/routing/admission   body AdmissionConfig -> same as GET
//	GET  /api/routing/pools       -> {"pools": [Pool]}
//	PUT  /api/routing/pools/{name}
//	     body {"kind": "account"|"session", "members": [string],
//	           "strategy": "round-robin"|"least-used", "unhealthy": [string]}
//	     -> {"pools": [Pool]}
//	DELETE /api/routing/pools/{name} -> {"pools": [Pool]}
//	POST /api/routing/pools/{name}/select -> {"pool": name, "member": id}
//	     409 when the pool is missing or has no healthy member.
//	GET  /api/routing/capability-overrides
//	     -> {"overrides": {modelId: CapabilityOverride}}
//	PUT  /api/routing/capability-overrides/{modelId...}
//	     body CapabilityOverride {context?, reasoning?, inputPrice?,
//	           outputPrice?, tools?, vision?} -> same as GET
//	DELETE /api/routing/capability-overrides/{modelId...} -> same as GET
//
// RoutingSettings / Pool / CapabilityOverride shapes are defined in
// store/routing.go; AdmissionConfig and Rule in routeplan.
//
// Client headers for the chat path (lead wires these in proxyChat):
//   - X-WowRouter-Lane: interactive | batch | background (default
//     interactive). Pass AdmissionLane(r) to AcquireAdmission and call the
//     returned release func when the request finishes.
//   - X-WowRouter-Session: sticky session id; falls back to the body's
//     "user" field. Pass RoutingSessionID(r, bodyUser) as
//     RankOptions.SessionID to Store.ResolvePlanFor.

import (
	"context"
	"errors"
	"net/http"
	"time"

	"airoute/server/internal/routeplan"
	"airoute/server/internal/store"
)

func (s *Server) routingRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/routing/settings", s.routingSettings)
	mux.HandleFunc("PUT /api/routing/settings", s.saveRoutingSettings)
	mux.HandleFunc("GET /api/routing/admission", s.routingAdmission)
	mux.HandleFunc("PUT /api/routing/admission", s.saveRoutingAdmission)
	mux.HandleFunc("GET /api/routing/pools", s.listRoutingPools)
	mux.HandleFunc("PUT /api/routing/pools/{name}", s.saveRoutingPool)
	mux.HandleFunc("DELETE /api/routing/pools/{name}", s.deleteRoutingPool)
	mux.HandleFunc("POST /api/routing/pools/{name}/select", s.selectRoutingPool)
	mux.HandleFunc("GET /api/routing/capability-overrides", s.listCapabilityOverrides)
	mux.HandleFunc("PUT /api/routing/capability-overrides/{model...}", s.saveCapabilityOverride)
	mux.HandleFunc("DELETE /api/routing/capability-overrides/{model...}", s.deleteCapabilityOverride)
}

func (s *Server) admissionController() *routeplan.Admission {
	s.admissionMu.Lock()
	defer s.admissionMu.Unlock()
	if s.admission == nil {
		s.admission = routeplan.NewAdmission(routeplan.DefaultAdmissionConfig())
	}
	return s.admission
}

// AdmissionLane reads the X-WowRouter-Lane header (default interactive).
func AdmissionLane(r *http.Request) string {
	return routeplan.NormalizeLane(r.Header.Get("X-WowRouter-Lane"))
}

// RoutingSessionID reads X-WowRouter-Session, falling back to body "user".
func RoutingSessionID(r *http.Request, bodyUser string) string {
	return routeplan.SessionID(r.Header.Get("X-WowRouter-Session"), bodyUser)
}

// AcquireAdmission waits for a slot in the lane when admission is enabled
// in settings, applying the configured queue wait as a timeout. It returns
// a release func the caller must call when the request finishes. When
// admission is off it returns immediately with a no-op release.
func (s *Server) AcquireAdmission(ctx context.Context, lane string) (func(), error) {
	cfg, err := s.Store.RoutingSettings()
	if err != nil {
		return nil, err
	}
	controller := s.admissionController()
	if controller.Config() != cfg.Admission {
		controller.Configure(cfg.Admission)
	}
	if !cfg.Admission.Enabled {
		return func() {}, nil
	}
	if cfg.Admission.QueueWaitMS > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Duration(cfg.Admission.QueueWaitMS)*time.Millisecond)
		defer cancel()
	}
	return controller.Acquire(ctx, lane)
}

func (s *Server) routingConfig(w http.ResponseWriter) (store.RoutingSettings, bool) {
	cfg, err := s.Store.RoutingSettings()
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return cfg, false
	}
	return cfg, true
}

func writeRoutingSettings(w http.ResponseWriter, cfg store.RoutingSettings) {
	writeJSON(w, http.StatusOK, map[string]any{
		"settings":                cfg,
		"strictZeroCostEnv":       store.StrictZeroCostEnv(),
		"effectiveStrictZeroCost": cfg.EffectiveStrictZeroCost(),
	})
}

func (s *Server) routingSettings(w http.ResponseWriter, _ *http.Request) {
	if cfg, ok := s.routingConfig(w); ok {
		writeRoutingSettings(w, cfg)
	}
}

type routingSettingsBody struct {
	StrictZeroCost     bool             `json:"strictZeroCost"`
	SessionAffinity    bool             `json:"sessionAffinity"`
	AffinityTTLSeconds int              `json:"affinityTtlSeconds"`
	DefaultSessionPool string           `json:"defaultSessionPool"`
	Rules              []routeplan.Rule `json:"rules"`
}

func (s *Server) saveRoutingSettings(w http.ResponseWriter, r *http.Request) {
	var body routingSettingsBody
	if err := readJSON(r, &body); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	saved, err := s.Store.UpdateRoutingSettings(func(cfg *store.RoutingSettings) error {
		cfg.StrictZeroCost = body.StrictZeroCost
		cfg.SessionAffinity = body.SessionAffinity
		cfg.AffinityTTLSeconds = body.AffinityTTLSeconds
		cfg.DefaultSessionPool = body.DefaultSessionPool
		cfg.Rules = body.Rules
		return nil
	})
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeRoutingSettings(w, saved)
}

func (s *Server) writeAdmission(w http.ResponseWriter, cfg store.RoutingSettings) {
	controller := s.admissionController()
	controller.Configure(cfg.Admission)
	writeJSON(w, http.StatusOK, map[string]any{
		"admission": cfg.Admission,
		"stats":     controller.Stats(),
	})
}

func (s *Server) routingAdmission(w http.ResponseWriter, _ *http.Request) {
	if cfg, ok := s.routingConfig(w); ok {
		s.writeAdmission(w, cfg)
	}
}

func (s *Server) saveRoutingAdmission(w http.ResponseWriter, r *http.Request) {
	var body routeplan.AdmissionConfig
	if err := readJSON(r, &body); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	saved, err := s.Store.UpdateRoutingSettings(func(cfg *store.RoutingSettings) error {
		cfg.Admission = body
		return nil
	})
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.writeAdmission(w, saved)
}

func (s *Server) listRoutingPools(w http.ResponseWriter, _ *http.Request) {
	if cfg, ok := s.routingConfig(w); ok {
		writeJSON(w, http.StatusOK, map[string]any{"pools": cfg.Pools})
	}
}

type routingPoolBody struct {
	Kind      string   `json:"kind"`
	Members   []string `json:"members"`
	Strategy  string   `json:"strategy"`
	Unhealthy []string `json:"unhealthy"`
}

func (s *Server) saveRoutingPool(w http.ResponseWriter, r *http.Request) {
	var body routingPoolBody
	if err := readJSON(r, &body); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	cfg, err := s.Store.UpsertPool(store.Pool{
		Name: r.PathValue("name"), Kind: body.Kind, Members: body.Members,
		Strategy: body.Strategy, Unhealthy: body.Unhealthy,
	})
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"pools": cfg.Pools})
}

func (s *Server) deleteRoutingPool(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.Store.DeletePool(r.PathValue("name"))
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"pools": cfg.Pools})
}

func (s *Server) selectRoutingPool(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	member, err := s.Store.SelectPoolMember(name)
	if errors.Is(err, store.ErrPoolUnavailable) {
		writeAPIError(w, http.StatusConflict, err.Error())
		return
	}
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"pool": name, "member": member})
}

func (s *Server) listCapabilityOverrides(w http.ResponseWriter, _ *http.Request) {
	if cfg, ok := s.routingConfig(w); ok {
		writeJSON(w, http.StatusOK, map[string]any{"overrides": cfg.CapabilityOverrides})
	}
}

func (s *Server) saveCapabilityOverride(w http.ResponseWriter, r *http.Request) {
	var body store.CapabilityOverride
	if err := readJSON(r, &body); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	cfg, err := s.Store.SetCapabilityOverride(r.PathValue("model"), body)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"overrides": cfg.CapabilityOverrides})
}

func (s *Server) deleteCapabilityOverride(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.Store.DeleteCapabilityOverride(r.PathValue("model"))
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"overrides": cfg.CapabilityOverrides})
}
