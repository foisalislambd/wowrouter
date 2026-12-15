package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"airoute/server/internal/catalog"
	"airoute/server/internal/guardrails"
	"airoute/server/internal/provider/exec"
	"airoute/server/internal/provider/openai"
	"airoute/server/internal/remote"
	"airoute/server/internal/resilience"
	"airoute/server/internal/routeplan"
	"airoute/server/internal/safety"
	"airoute/server/internal/sse"
	"airoute/server/internal/store"
)

type Server struct {
	Store         *Store
	OpenAI        *openai.Client
	WebDir        string
	Addr          string
	DataDir       string
	Stop          func()
	loginMu       sync.Mutex
	loginAttempts map[string][]time.Time
	oauthMu       sync.Mutex
	oauthPending  map[string]oauthPending
	started       time.Time
	consoleMu     sync.Mutex
	consoleLog    []string
	rpmMu         sync.Mutex
	rpmHits       map[string][]time.Time
	breakers      *resilience.Breaker
	breakersOnce  sync.Once
	safetyMu      sync.Mutex
	safetyProxy   *safety.Proxy
	safetyCA      *safety.CA
	confirmMu     sync.Mutex
	shellGrants   map[string]shellGrant
	remoteMu      sync.Mutex
	remoteTunnels *remote.Manager
	// jevAsk overrides the TypeSafe System One call. Tests set it; production leaves it nil.
	jevAsk func(ctx context.Context, state string, criteria map[string]string) (*jevChoiceAnswer, bool)
	// responses holds created Responses API objects in memory (routes_a.go).
	responsesMu   sync.Mutex
	responses     map[string]storedResponse
	responseOrder []string
	// Admission controller and metrics state, held on the Server
	// (formerly package-level sync.Maps keyed by Server pointer,
	// which pinned every Server ever created).
	admissionMu sync.Mutex
	admission   *routeplan.Admission
	metricsMu   sync.Mutex
	reqMetrics  *metricsState
	// Idempotency in-flight dedupe, per Server (a process-global map
	// made two servers in one process block each other's keys).
	idempotencyMu       sync.Mutex
	idempotencyInFlight map[string]idempotencyClaim
	idempotencySeq      uint64
}

// Store is the persistence surface the HTTP layer needs.
type Store = store.Store

func New(db *store.Store, webDir, addr, dataDir string) *Server {
	server := &Server{
		Store:         db,
		OpenAI:        openai.NewClient(),
		WebDir:        webDir,
		Addr:          addr,
		DataDir:       dataDir,
		loginAttempts: map[string][]time.Time{},
		started:       time.Now(),
		breakers:      resilience.New(),
	}
	if guards, err := db.Guards(); err == nil {
		_ = server.applyUpstreamProxy(guards.UpstreamProxy)
	}
	return server
}

func (s *Server) Handler() http.Handler {
	// Deterministic PWA manifest type; Go's builtin table and some OS
	// mime tables lack .webmanifest.
	_ = mime.AddExtensionType(".webmanifest", "application/manifest+json")
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", s.health)
	mux.HandleFunc("GET /metrics", s.metrics)
	mux.HandleFunc("GET /livez", s.livez)
	mux.HandleFunc("GET /readyz", s.readyz)
	mux.HandleFunc("POST /api/shutdown", s.shutdown)
	mux.HandleFunc("GET /api/overview", s.overview)
	mux.HandleFunc("GET /api/dashboard", s.dashboard)
	mux.HandleFunc("GET /api/providers/{slug}/health", s.providerHealth)
	mux.HandleFunc("GET /api/providers", s.listProviders)
	mux.HandleFunc("GET /api/providers/{slug}", s.getProvider)
	mux.HandleFunc("PUT /api/providers/{slug}", s.updateProvider)
	mux.HandleFunc("GET /api/providers/{slug}/accounts", s.listAccounts)
	mux.HandleFunc("POST /api/providers/{slug}/accounts", s.createAccount)
	mux.HandleFunc("PUT /api/providers/{slug}/accounts/{id}", s.updateAccount)
	mux.HandleFunc("DELETE /api/providers/{slug}/accounts/{id}", s.deleteAccount)
	mux.HandleFunc("POST /api/providers/{slug}/test", s.testProvider)
	mux.HandleFunc("GET /api/providers/{slug}/local-status", s.localStatus)
	mux.HandleFunc("POST /api/providers/{slug}/oauth/device", s.oauthDevice)
	mux.HandleFunc("POST /api/providers/{slug}/oauth/poll", s.oauthPoll)
	mux.HandleFunc("POST /api/providers/{slug}/oauth/start", s.oauthPKCE)
	mux.HandleFunc("POST /api/providers/{slug}/oauth/exchange", s.oauthExchange)
	mux.HandleFunc("GET /api/provider-nodes", s.listProviderNodes)
	mux.HandleFunc("POST /api/provider-nodes", s.createProviderNode)
	mux.HandleFunc("GET /api/provider-nodes/{id}", s.getProviderNode)
	mux.HandleFunc("PUT /api/provider-nodes/{id}", s.updateProviderNode)
	mux.HandleFunc("DELETE /api/provider-nodes/{id}", s.deleteProviderNode)
	mux.HandleFunc("POST /api/provider-nodes/{id}/test", s.testProviderNode)
	mux.HandleFunc("POST /api/provider-nodes/{id}/models/discover", s.discoverProviderNodeModels)
	mux.HandleFunc("POST /api/providers/zed/discover", s.zedDiscoverHandler)
	mux.HandleFunc("POST /api/providers/zed/import", s.zedImportHandler)
	mux.HandleFunc("GET /oauth/callback", s.oauthCallback)
	mux.HandleFunc("POST /v1/embeddings", s.gatewayEmbeddings)
	mux.HandleFunc("POST /v1/audio/transcriptions", s.gatewayAudio)
	mux.HandleFunc("POST /v1/audio/translations", s.gatewayAudioTranslations)
	mux.HandleFunc("POST /v1/audio/speech", s.gatewaySpeech)
	mux.HandleFunc("POST /v1/rerank", s.gatewayRerank)
	mux.HandleFunc("POST /api/providers/{slug}/models/load", s.loadProviderModels)
	mux.HandleFunc("GET /api/providers/{slug}/models", s.listModels)
	mux.HandleFunc("PUT /api/providers/{slug}/models/{model...}", s.setModelActive)
	mux.HandleFunc("GET /api/keys", s.listKeys)
	mux.HandleFunc("POST /api/keys", s.createKey)
	mux.HandleFunc("DELETE /api/keys/{id}", s.deleteKey)
	mux.HandleFunc("PUT /api/keys/{id}", s.updateKey)
	mux.HandleFunc("GET /api/key-templates", s.listKeyTemplates)
	mux.HandleFunc("POST /api/key-templates", s.createKeyTemplate)
	mux.HandleFunc("DELETE /api/key-templates/{id}", s.deleteKeyTemplate)
	mux.HandleFunc("GET /api/models", s.listActiveModels)
	mux.HandleFunc("GET /api/activity", s.activity)
	mux.HandleFunc("GET /api/activity/{id}", s.activityItem)
	mux.HandleFunc("DELETE /api/activity", s.clearActivity)
	mux.HandleFunc("GET /api/usage", s.usage)
	mux.HandleFunc("GET /api/session", s.getSession)
	mux.HandleFunc("POST /api/session", s.login)
	mux.HandleFunc("DELETE /api/session", s.logout)
	mux.HandleFunc("GET /api/settings", s.settings)
	mux.HandleFunc("PUT /api/settings/auth", s.savePanelAuth)
	mux.HandleFunc("GET /api/clients", s.clients)
	mux.HandleFunc("GET /api/clients/setup", s.clientSetup)
	mux.HandleFunc("POST /api/clients/setup", s.clientSetup)
	mux.HandleFunc("POST /api/clients/setup/restore", s.clientRestore)
	mux.HandleFunc("GET /api/oidc/start", s.oidcStart)
	mux.HandleFunc("GET /api/oidc/callback", s.oidcCallback)
	mux.HandleFunc("PUT /api/settings/oidc", s.saveOIDC)
	mux.HandleFunc("PUT /api/settings/features", s.saveFeatures)
	mux.HandleFunc("GET /api/memories", s.listMemories)
	mux.HandleFunc("POST /api/memories", s.addMemory)
	mux.HandleFunc("DELETE /api/memories/{id}", s.deleteMemory)
	mux.HandleFunc("GET /api/desktop", s.getDesktop)
	mux.HandleFunc("PUT /api/desktop", s.saveDesktop)
	mux.HandleFunc("GET /api/fallbacks", s.listFallbacks)
	mux.HandleFunc("POST /api/fallbacks", s.saveFallback)
	mux.HandleFunc("DELETE /api/fallbacks/{id}", s.deleteFallback)
	mux.HandleFunc("POST /api/playground/chat", s.playground)
	mux.HandleFunc("POST /api/playground/media", s.playgroundMedia)
	mux.HandleFunc("POST /api/playground/decision", s.playgroundDecision)
	mux.HandleFunc("GET /v1/models", s.gatewayModels)
	mux.HandleFunc("POST /v1/models/query", s.queryModels)
	mux.HandleFunc("POST /v1/chat/completions", s.gatewayChat)
	mux.HandleFunc("POST /v1/messages", s.gatewayMessages)
	mux.HandleFunc("POST /v1/messages/count_tokens", s.countTokens)
	mux.HandleFunc("POST /v1/responses", s.gatewayResponses)
	mux.HandleFunc("GET /v1/responses/{id}", s.getResponse)
	mux.HandleFunc("DELETE /v1/responses/{id}", s.deleteResponse)
	mux.HandleFunc("POST /v1/responses/{id}/cancel", s.cancelResponse)
	mux.HandleFunc("GET /v1/responses/{id}/input_items", s.responseInputItems)
	mux.HandleFunc("POST /v1/completions", s.gatewayCompletions)
	mux.HandleFunc("POST /v1/moderations", s.gatewayModerations)
	mux.HandleFunc("POST /v1/search", s.gatewaySearch)
	mux.HandleFunc("GET /v1/models/{id...}", s.gatewayModel)
	mux.HandleFunc("/v1/providers/{p}", s.providerPassthrough)
	mux.HandleFunc("/v1/providers/{p}/{path...}", s.providerPassthrough)
	mux.HandleFunc("POST /v1/files", s.uploadFile)
	mux.HandleFunc("GET /v1/files", s.listFiles)
	mux.HandleFunc("GET /v1/files/{id}/content", s.getFile)
	mux.HandleFunc("GET /v1/files/{id}", s.getFile)
	mux.HandleFunc("DELETE /v1/files/{id}", s.deleteFile)
	mux.HandleFunc("POST /v1/batches", s.createBatch)
	mux.HandleFunc("GET /v1/batches", s.listBatches)
	mux.HandleFunc("GET /v1/batches/{id}", s.getBatch)
	mux.HandleFunc("POST /v1/batches/{id}/cancel", s.cancelBatch)
	mux.HandleFunc("POST /mcp", s.mcp)
	mux.HandleFunc("GET /.well-known/agent-card.json", s.agentCard)
	mux.HandleFunc("POST /a2a", s.a2a)
	mux.HandleFunc("POST /v1/systemone", s.gatewayDecision)
	mux.HandleFunc("POST /v1/images/generations", s.gatewayImages)
	mux.HandleFunc("POST /v1/images/edits", s.gatewayImageEdits)
	mux.HandleFunc("POST /v1/images/upscale", s.gatewayImageUpscale)
	mux.HandleFunc("POST /v1/ocr", s.gatewayOCR)
	mux.HandleFunc("POST /v1/music/generations", s.gatewayMusicGenerations)
	mux.HandleFunc("GET /v1/music/models", s.gatewayMusicModels)
	mux.HandleFunc("POST /v1/videos/generations", s.gatewayVideos)
	s.parityRoutes(mux)
	s.safetyRoutes(mux)
	s.routingRoutes(mux)
	s.compressionPlanRoutes(mux)
	s.cacheRoutes(mux)
	s.guardrailRoutes(mux)
	s.remoteRoutes(mux)
	s.routesC(mux)
	s.securityRoutes(mux)
	s.backupRoutes(mux)
	mux.HandleFunc("/", s.spa)
	return s.observeRequests(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.allowPanel(w, r) {
			return
		}
		mux.ServeHTTP(w, r)
	}))
}

func (s *Server) health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "service": "wowrouter"})
}

func (s *Server) shutdown(w http.ResponseWriter, _ *http.Request) {
	if s.Stop == nil {
		writeAPIError(w, http.StatusInternalServerError, "shutdown is not available")
		return
	}
	w.WriteHeader(http.StatusNoContent)
	if flusher, ok := w.(http.Flusher); ok {
		flusher.Flush()
	}
	go s.Stop()
}

func (s *Server) overview(w http.ResponseWriter, _ *http.Request) {
	providers, active, keys, err := s.Store.Overview()
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"providers":    providers,
		"activeModels": active,
		"routerKeys":   keys,
		"endpoint":     "http://" + s.Addr + "/v1",
		"dataDir":      "",
	})
}

func (s *Server) listProviders(w http.ResponseWriter, r *http.Request) {
	limit := 24
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = n
		}
	}
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	page, err := s.Store.ListProvidersPage(r.URL.Query().Get("q"), r.URL.Query().Get("category"), limit, offset, r.URL.Query().Get("state"))
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"providers":  page.Providers,
		"categories": page.Categories,
		"total":      page.Total,
		"limit":      page.Limit,
		"offset":     page.Offset,
	})
}

func (s *Server) getProvider(w http.ResponseWriter, r *http.Request) {
	item, err := s.Store.GetProvider(r.PathValue("slug"))
	if errors.Is(err, store.ErrNotFound) {
		writeAPIError(w, http.StatusNotFound, "provider not found")
		return
	}
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) updateProvider(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	if _, ok := catalog.BySlug(slug); !ok {
		writeAPIError(w, http.StatusNotFound, "provider not found")
		return
	}
	var body struct {
		APIKey          *string            `json:"apiKey"`
		BaseURL         *string            `json:"baseUrl"`
		Enabled         *bool              `json:"enabled"`
		AccountStrategy *string            `json:"accountStrategy"`
		CustomHeaders   *map[string]string `json:"customHeaders"`
	}
	if err := readJSON(r, &body); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if body.BaseURL != nil {
		if slug == "gcore" {
			if msg := gcoreHostProblem(*body.BaseURL); msg != "" {
				writeAPIError(w, http.StatusBadRequest, msg)
				return
			}
		}
		if err := validateBaseURL(*body.BaseURL); err != nil {
			writeAPIError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	item, err := s.Store.UpdateProvider(slug, store.ProviderUpdate{
		APIKey:          body.APIKey,
		BaseURL:         body.BaseURL,
		Enabled:         body.Enabled,
		AccountStrategy: body.AccountStrategy,
		CustomHeaders:   body.CustomHeaders,
	})
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) testProvider(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	var body struct {
		APIKey    *string `json:"apiKey"`
		BaseURL   *string `json:"baseUrl"`
		AccountID *string `json:"accountId"`
		Prompt    *string `json:"prompt"`
		Model     *string `json:"model"`
	}
	if err := readJSON(r, &body); err != nil && !errors.Is(err, io.EOF) {
		writeAPIError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	baseURL, apiKey, protocol, _, err := s.Store.ProviderSecret(slug)
	if errors.Is(err, store.ErrNotFound) {
		writeAPIError(w, http.StatusNotFound, "provider not found")
		return
	}
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if slug == "gcore" {
		candidate := baseURL
		if body.BaseURL != nil {
			candidate = *body.BaseURL
		}
		if msg := gcoreHostProblem(candidate); msg != "" {
			writeAPIError(w, http.StatusBadRequest, msg)
			return
		}
	}
	if body.BaseURL != nil && strings.TrimSpace(*body.BaseURL) != "" {
		if err := validateBaseURL(*body.BaseURL); err != nil {
			writeAPIError(w, http.StatusBadRequest, err.Error())
			return
		}
		baseURL = strings.TrimRight(strings.TrimSpace(*body.BaseURL), "/")
	}
	if body.AccountID != nil && strings.TrimSpace(*body.AccountID) != "" && (body.APIKey == nil || strings.TrimSpace(*body.APIKey) == "") {
		apiKey, err = s.Store.AccountSecret(slug, strings.TrimSpace(*body.AccountID))
		if errors.Is(err, store.ErrNotFound) {
			writeAPIError(w, http.StatusNotFound, "account not found")
			return
		}
		if err != nil {
			writeAPIError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	if body.APIKey != nil && strings.TrimSpace(*body.APIKey) != "" {
		apiKey = strings.TrimSpace(*body.APIKey)
	}
	apiKey = providerCredential(slug, apiKey)
	if apiKey == "" && !s.providerKeyOptional(slug) {
		writeAPIError(w, http.StatusBadRequest, credentialMissingMessage(slug))
		return
	}
	if protocol == catalog.ProtocolMedia {
		writeAPIError(w, http.StatusBadRequest, "this is a media-generation provider with no chat model. Test it by generating an image: POST /v1/images/generations")
		return
	}
	if protocol == catalog.ProtocolExecutor {
		upstream := "auto"
		count := 0
		if def, known := catalog.BySlug(slug); known {
			count = len(def.Models)
			if count > 0 && def.Models[0].UpstreamID != "" {
				upstream = def.Models[0].UpstreamID
			}
		}
		if body.Model != nil && strings.TrimSpace(*body.Model) != "" {
			upstream = strings.TrimSpace(*body.Model)
		}
		prompt := "Reply with ok"
		if body.Prompt != nil && strings.TrimSpace(*body.Prompt) != "" {
			prompt = strings.TrimSpace(*body.Prompt)
		}
		chatBody, _ := json.Marshal(map[string]any{"messages": []map[string]string{{"role": "user", "content": prompt}}})
		result, err := exec.Chat(exec.WithProviderBaseURL(s.withLocalCLI(r.Context()), baseURL), slug, upstream, apiKey, chatBody)
		if result.UpdatedSecret != "" && body.AccountID != nil && strings.TrimSpace(*body.AccountID) != "" {
			updated := result.UpdatedSecret
			_, _ = s.Store.UpdateAccount(slug, strings.TrimSpace(*body.AccountID), store.AccountInput{APIKey: &updated})
		}
		if err != nil {
			writeAPIError(w, http.StatusBadGateway, err.Error())
			return
		}
		reply := result.Text
		if len(reply) > 180 {
			reply = reply[:180]
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "upstreamModels": count, "reply": reply})
		return
	}
	if protocol != catalog.ProtocolOpenAIChat {
		if catalog.Adapted(protocol) {
			s.pingAdapted(w, r, baseURL)
			return
		}
		writeAPIError(w, http.StatusBadRequest, "this provider protocol is not supported yet")
		return
	}
	count, err := s.OpenAI.Ping(r.Context(), baseURL, apiKey, catalog.UsesSessionCookie(slug))
	if err != nil {
		writeAPIError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "upstreamModels": count})
}

// localStatus reports whether a local CLI/app provider binary is present,
// with install/login guidance from the executor registry.
func (s *Server) localStatus(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	for _, info := range exec.LocalProviders() {
		if info.Slug != slug {
			continue
		}
		path, found := exec.DetectLocal(slug)
		detail := info.Install + " " + info.Login
		if info.Binary == "" {
			// No local program (oauth/media/import): nothing to detect.
			writeJSON(w, http.StatusOK, map[string]any{
				"installed": true, "detail": detail, "auth": info.Auth,
			})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"installed": found, "path": path, "detail": detail, "auth": info.Auth,
		})
		return
	}
	if slug == "zed" {
		writeJSON(w, http.StatusOK, map[string]any{
			"installed": exec.ZedInstalled(),
			"detail":    "Import reads Zed keychain credentials on this computer.",
		})
		return
	}
	writeAPIError(w, http.StatusNotFound, "not a local provider")
}

func (s *Server) listActiveModels(w http.ResponseWriter, _ *http.Request) {
	items, err := s.Store.ListActiveModels()
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if chains, err := s.Store.ListFallbacks(); err == nil {
		for _, chain := range chains {
			if len(chain.Models) < 2 {
				continue
			}
			items = append(items, store.Model{
				ID:           chain.ModelID,
				ProviderSlug: "fallback",
				UpstreamID:   chain.ID,
				DisplayName:  chain.Name,
				Description:  strings.Join(chain.Models, " → "),
				Kind:         catalog.KindChat,
				Inputs:       "text",
				Outputs:      "text",
				Active:       true,
			})
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"models": items})
}

func (s *Server) listModels(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	page, err := s.Store.ListModelsPage(r.PathValue("slug"), r.URL.Query().Get("q"), limit, offset)
	if errors.Is(err, store.ErrNotFound) {
		writeAPIError(w, http.StatusNotFound, "provider not found")
		return
	}
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"models": page.Models,
		"total":  page.Total,
		"limit":  page.Limit,
		"offset": page.Offset,
	})
}

func (s *Server) setModelActive(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Active bool `json:"active"`
	}
	if err := readJSON(r, &body); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	item, err := s.Store.SetModelActive(r.PathValue("slug"), r.PathValue("model"), body.Active)
	if errors.Is(err, store.ErrNotFound) {
		writeAPIError(w, http.StatusNotFound, "model not found")
		return
	}
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) listKeys(w http.ResponseWriter, _ *http.Request) {
	items, err := s.Store.ListRouterKeys()
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"keys": items})
}

func (s *Server) createKey(w http.ResponseWriter, r *http.Request) {
	var body keyBody
	if err := readJSON(r, &body); err != nil && !errors.Is(err, io.EOF) {
		writeAPIError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	created, err := s.Store.CreateRouterKeyWithPolicy(body.Name, body.KeyPolicy, body.TemplateID)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) deleteKey(w http.ResponseWriter, r *http.Request) {
	if err := s.Store.DeleteRouterKey(r.PathValue("id")); errors.Is(err, store.ErrNotFound) {
		writeAPIError(w, http.StatusNotFound, "key not found")
		return
	} else if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) activity(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	items, total, err := s.Store.SearchLogs(r.URL.Query().Get("q"), r.URL.Query().Get("status"), limit, offset)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"activity": items, "total": total})
}

func (s *Server) gatewayModels(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.authorizeScope(w, r, "models"); !ok {
		return
	}
	items, err := s.Store.ListActiveModels()
	if err != nil {
		writeOpenAIError(w, http.StatusInternalServerError, err.Error(), "server_error", "internal_error")
		return
	}
	query := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	kind := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("kind")))
	minContext, _ := strconv.Atoi(r.URL.Query().Get("min_context"))
	var reasoning *bool
	if raw := strings.TrimSpace(r.URL.Query().Get("reasoning")); raw != "" {
		value := raw == "1" || strings.EqualFold(raw, "true")
		reasoning = &value
	}
	data := make([]map[string]any, 0, len(items)+8)
	for _, id := range []string{"auto", "auto/cheap", "auto/fast", "auto/coding"} {
		if modelVisible(id, "wowrouter", "chat", false, 0, query, kind, minContext, reasoning) {
			data = append(data, map[string]any{"id": id, "object": "model", "created": 0, "owned_by": "wowrouter"})
		}
	}
	if chains, err := s.Store.ListFallbacks(); err == nil {
		for _, chain := range chains {
			if modelVisible(chain.ModelID, "fallback", "chat", false, 0, query, kind, minContext, reasoning) {
				data = append(data, map[string]any{"id": chain.ModelID, "object": "model", "created": 0, "owned_by": "fallback"})
			}
		}
	}
	for _, item := range items {
		if !modelVisible(item.ID, item.ProviderSlug, item.Kind, item.Reasoning, item.ContextWindow, query, kind, minContext, reasoning) {
			continue
		}
		data = append(data, map[string]any{
			"id":       item.ID,
			"object":   "model",
			"created":  0,
			"owned_by": item.ProviderSlug,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"object": "list", "data": data})
}

func modelVisible(id, owner, kind string, reasoning bool, context int, query, wantKind string, minContext int, wantReasoning *bool) bool {
	if query != "" && !strings.Contains(strings.ToLower(id+" "+owner), query) {
		return false
	}
	if wantKind != "" && kind != wantKind && !(wantKind == "chat" && kind == "") {
		return false
	}
	if minContext > 0 && context < minContext {
		return false
	}
	if wantReasoning != nil && reasoning != *wantReasoning {
		return false
	}
	return true
}

func (s *Server) gatewayChat(w http.ResponseWriter, r *http.Request) {
	keyID, ok := s.authorizeScope(w, r, "chat")
	if !ok {
		return
	}
	s.proxyChat(w, r, "gateway", keyID)
}

func (s *Server) playground(w http.ResponseWriter, r *http.Request) {
	s.proxyChat(w, r, "playground", "")
}

func (s *Server) authorize(w http.ResponseWriter, r *http.Request) (string, bool) {
	token := bearerToken(r)
	if token == "" {
		writeOpenAIError(w, http.StatusUnauthorized, "Missing API key. Create one in the WowRouter panel and send it as a Bearer token.", "authentication_error", "invalid_api_key")
		return "", false
	}
	id, err := s.Store.AuthenticateRouterKey(token)
	if errors.Is(err, store.ErrKeyExpired) {
		writeOpenAIError(w, http.StatusUnauthorized, err.Error(), "authentication_error", "key_expired")
		return "", false
	}
	if errors.Is(err, store.ErrNotFound) {
		writeOpenAIError(w, http.StatusUnauthorized, "Incorrect API key.", "authentication_error", "invalid_api_key")
		return "", false
	}
	if err != nil {
		writeOpenAIError(w, http.StatusInternalServerError, err.Error(), "server_error", "internal_error")
		return "", false
	}
	return id, true
}

func (s *Server) proxyChat(w http.ResponseWriter, r *http.Request, source, keyID string) {
	started := time.Now()
	body, err := readBody(r, 20<<20)
	if err != nil {
		s.failChat(w, source, keyID, "", http.StatusBadRequest, "invalid_request_error", "invalid_body", err.Error(), started)
		return
	}
	var meta struct {
		Model string `json:"model"`
	}
	if err := json.Unmarshal(body, &meta); err != nil || strings.TrimSpace(meta.Model) == "" {
		s.failChat(w, source, keyID, meta.Model, http.StatusBadRequest, "invalid_request_error", "model_required", "The model field is required.", started)
		return
	}
	rawBody := body

	// Idempotency first, on the raw client body: a replay must not
	// consume an admission slot or budget, and a byte-identical retry
	// must match even if decorate settings changed since the original.
	releaseIdempotency, handled := s.beginIdempotency(w, r, source, keyID, meta.Model, rawBody, started)
	if handled {
		return
	}
	defer releaseIdempotency()

	// Admission lane (X-WowRouter-Lane): queue-wait timeout is a 429,
	// other admission failures a 503. Released when the request ends.
	releaseAdmission, ok := s.acquireAdmissionOrFail(w, r, source, keyID, meta.Model, started)
	if !ok {
		return
	}
	defer releaseAdmission()

	opts := rankOptionsFor(r, body)
	plan, err := s.Store.ResolvePlanFor(meta.Model, opts)
	if errors.Is(err, store.ErrNotFound) {
		message := "The model `" + meta.Model + "` does not exist."
		s.failChat(w, source, keyID, meta.Model, http.StatusNotFound, "invalid_request_error", "model_not_found", message, started)
		return
	}
	if errors.Is(err, store.ErrFallbackEmpty) || errors.Is(err, store.ErrNoAutoCandidates) || errors.Is(err, store.ErrStrictZeroCost) {
		s.failChat(w, source, keyID, meta.Model, http.StatusBadRequest, "invalid_request_error", "model_not_found", err.Error(), started)
		return
	}
	if err != nil {
		s.failChat(w, source, keyID, meta.Model, http.StatusInternalServerError, "server_error", "internal_error", err.Error(), started)
		return
	}
	// Key allow-lists, including the combo synthesizer/judge routes.
	if status, code, message := s.filterPlanForKey(keyID, meta.Model, &plan); status != 0 {
		typ := "permission_error"
		if status >= 500 {
			typ = "server_error"
		}
		s.failChat(w, source, keyID, meta.Model, status, typ, code, message, started)
		return
	}
	if keyID != "" {
		if err := s.Store.RejectIfKeyRateLimited(keyID); err != nil {
			s.failChat(w, source, keyID, meta.Model, http.StatusTooManyRequests, "rate_limit_error", "rate_limit_exceeded", err.Error(), started)
			return
		}
	}
	if err := s.Store.RejectIfOverBudget(keyID); errors.Is(err, store.ErrBudget) {
		s.failChat(w, source, keyID, meta.Model, http.StatusTooManyRequests, "insufficient_quota", "budget_exceeded", err.Error(), started)
		return
	} else if err != nil {
		s.failChat(w, source, keyID, meta.Model, http.StatusInternalServerError, "server_error", "internal_error", err.Error(), started)
		return
	}
	if err := s.Store.RejectIfTeamBudget(keyID); errors.Is(err, store.ErrTeamBudget) {
		s.failChat(w, source, keyID, meta.Model, http.StatusTooManyRequests, "insufficient_quota", "budget_exceeded", err.Error(), started)
		return
	} else if err != nil {
		s.failChat(w, source, keyID, meta.Model, http.StatusInternalServerError, "server_error", "internal_error", err.Error(), started)
		return
	}
	// MCP budget guard (see budgetGuardAction): block rejects, degrade
	// prefers the cheapest route, alert only labels the response.
	switch s.budgetGuardAction() {
	case "block":
		w.Header().Set("X-WowRouter-Budget-Guard", "blocked")
		s.failChat(w, source, keyID, meta.Model, http.StatusTooManyRequests, "insufficient_quota", "budget_guard", "The session budget guard limit for today has been reached.", started)
		return
	case "degrade":
		w.Header().Set("X-WowRouter-Budget-Guard", "degraded")
		if !routeplan.IsMultiModel(plan.Strategy) {
			sortRoutesCheapestFirst(plan.Routes)
		}
	case "alert":
		w.Header().Set("X-WowRouter-Budget-Guard", "alert")
	}
	if status, message, stop := s.chaosGate(keyID); stop {
		s.failChat(w, source, keyID, meta.Model, status, "server_error", "chaos", message, started)
		return
	}
	// Tee-capture the final response for affinity/idempotency. The
	// guardrail writer (when masking is on) buffers over the tee and
	// finalizeChat flushes it into the tee, so the stored replay is
	// the exact masked payload the client received. Streaming bodies
	// are not captured (they cannot be replayed).
	tee := newTeeCapture(w, !streamAsked(body))
	w = tee
	var guardrailCfg guardrails.Config
	var guardrailOK bool
	body, guardrailCfg, guardrailOK = s.applyGuardrails(w, r, source, keyID, plan.Asked, body, started)
	if !guardrailOK {
		return
	}
	var finishGuardrail func()
	if wrapped, gw := guardrailResponseWriter(w, guardrailCfg); gw != nil {
		w = wrapped
		finishGuardrail = func() { gw.finish(tee, guardrailCfg) }
	}
	defer s.finalizeChat(r, keyID, rawBody, plan.SessionID, plan, tee, finishGuardrail)
	r = r.WithContext(withDecision(r.Context(), routeDecision{Asked: plan.Asked, Strategy: plan.Strategy}))
	body = s.decorateChatFor(r, body, plan.Asked)
	if routeplan.IsMultiModel(plan.Strategy) {
		s.annotatePromptCache(w, plan, body)
		s.proxyMultiModel(w, r, source, keyID, plan, body, started)
		return
	}
	if hit, kind := s.cacheLookupForKey(r, keyID, plan.Asked, body); hit != nil {
		w.Header().Set("X-WowRouter-Cache", kind)
		_ = s.addRouteLog(r, store.LogInput{
			Source: source, RouterKeyID: keyID, ModelID: plan.Asked,
			StatusCode: http.StatusOK, LatencyMS: int(time.Since(started).Milliseconds()), RouteNote: "response cache",
		})
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(hit)
		return
	}
	routes, err := s.expandRoutes(plan.Routes)
	if err != nil {
		s.failChat(w, source, keyID, meta.Model, http.StatusInternalServerError, "server_error", "internal_error", err.Error(), started)
		return
	}
	// Exactly one prompt-cache annotation per dispatched request,
	// before any retry route runs.
	s.annotatePromptCache(w, plan, body)
	if len(routes) == 0 {
		s.failChat(w, source, keyID, meta.Model, http.StatusBadGateway, "server_error", "upstream_error", "Every account for this model is unavailable.", started)
		return
	}
	if len(routes) > 1 {
		s.tryChatRoutes(w, r, source, keyID, routes, body, started)
		return
	}
	route := routes[0]
	route.APIKey = providerCredential(route.Model.ProviderSlug, route.APIKey)
	if !routeReady(route) {
		message := routeBlockedMessage(meta.Model, route)
		s.failChat(w, source, keyID, route.Model.ID, http.StatusNotFound, "invalid_request_error", "model_not_found", message, started)
		return
	}
	s.dispatchChat(w, r, source, keyID, route, body, started, false)
}

func (s *Server) finishOpenAI(w http.ResponseWriter, r *http.Request, source, keyID string, route store.Route, body []byte, started time.Time, retry bool) bool {
	stampDecision(w, r, route, 0, 0)
	endpoint, upstreamBody, header, stream, responsesAPI, err := s.prepareOpenAI(r.Context(), route, body)
	if err != nil {
		if retry {
			_ = s.addRouteLog(r, store.LogInput{
				Source: source, RouterKeyID: keyID, ModelID: route.Model.ID,
				StatusCode: http.StatusBadRequest, LatencyMS: int(time.Since(started).Milliseconds()), ErrorMessage: err.Error(),
			})
			return false
		}
		s.failChat(w, source, keyID, route.Model.ID, http.StatusBadRequest, "invalid_request_error", "invalid_body", err.Error(), started)
		return true
	}
	request := providerRequest(http.MethodPost, endpoint, header, upstreamBody)
	resp, err := s.OpenAI.Send(r.Context(), http.MethodPost, endpoint, upstreamBody, header)
	if err != nil {
		_ = s.addRouteLog(r, store.LogInput{
			Source: source, RouterKeyID: keyID, ModelID: route.Model.ID,
			StatusCode: http.StatusBadGateway, LatencyMS: int(time.Since(started).Milliseconds()), ErrorMessage: err.Error(), Request: string(request),
		})
		s.observe(route, 0, true)
		if retry {
			return false
		}
		if source == "playground" {
			writePlaygroundFailure(w, http.StatusBadGateway, err.Error(), request)
			return true
		}
		writeOpenAIError(w, http.StatusBadGateway, err.Error(), "server_error", "upstream_error")
		return true
	}
	defer resp.Body.Close()
	s.noteQuota(route, resp.StatusCode, resp.Header)
	if resp.StatusCode >= 400 && retry {
		payload, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		message := upstreamErrorMessage(payload)
		_ = s.addRouteLog(r, store.LogInput{
			Source: source, RouterKeyID: keyID, ModelID: route.Model.ID,
			StatusCode: resp.StatusCode, LatencyMS: int(time.Since(started).Milliseconds()), ErrorMessage: message, Request: string(request),
		})
		return false
	}

	if responsesAPI && resp.StatusCode >= 200 && resp.StatusCode < 300 {
		payload, err := io.ReadAll(io.LimitReader(resp.Body, 20<<20))
		if err != nil {
			if retry {
				_ = s.addRouteLog(r, store.LogInput{
					Source: source, RouterKeyID: keyID, ModelID: route.Model.ID,
					StatusCode: http.StatusBadGateway, LatencyMS: int(time.Since(started).Milliseconds()), ErrorMessage: err.Error(), Request: string(request),
				})
				return false
			}
			s.failChat(w, source, keyID, route.Model.ID, http.StatusBadGateway, "server_error", "upstream_error", err.Error(), started)
			return true
		}
		text := openai.ResponsesText(payload)
		s.noteAccount(route)
		_ = s.addRouteLog(r, store.LogInput{
			Source: source, RouterKeyID: keyID, ModelID: route.Model.ID,
			StatusCode: resp.StatusCode, LatencyMS: int(time.Since(started).Milliseconds()), Request: string(request),
		})
		if stream || source == "playground" {
			writeChatChunk(w, route.Model.ID, text, request)
			return true
		}
		writeJSON(w, http.StatusOK, openAICompletion(route.Model.ID, text, 0, 0))
		return true
	}

	if stream && resp.StatusCode >= 200 && resp.StatusCode < 300 {
		format := streamFormat(route.Protocol)
		writeStreamHeaders(w, resp)
		if source == "playground" {
			writeRequestEvent(w, request)
		}
		_ = sse.Relay(w, resp.Body, format)
		prompt, completion := 0, 0
		message := ""
		if format != nil {
			prompt, completion = format.Usage()
			message = format.Err()
		}
		s.noteAccount(route)
		_ = s.addRouteLog(r, store.LogInput{
			Source: source, RouterKeyID: keyID, ModelID: route.Model.ID,
			StatusCode: resp.StatusCode, LatencyMS: int(time.Since(started).Milliseconds()),
			PromptTokens: prompt, CompletionTokens: completion, ErrorMessage: message, Request: string(request),
		})
		return true
	}

	payload, err := io.ReadAll(io.LimitReader(resp.Body, 20<<20))
	if err != nil {
		if retry {
			_ = s.addRouteLog(r, store.LogInput{
				Source: source, RouterKeyID: keyID, ModelID: route.Model.ID,
				StatusCode: http.StatusBadGateway, LatencyMS: int(time.Since(started).Milliseconds()), ErrorMessage: err.Error(), Request: string(request),
			})
			return false
		}
		s.failChat(w, source, keyID, route.Model.ID, http.StatusBadGateway, "server_error", "upstream_error", err.Error(), started)
		return true
	}
	prompt, completion := openai.UsageFromCompletion(payload)
	message := ""
	if resp.StatusCode >= 400 {
		message = upstreamErrorMessage(payload)
	}
	if resp.StatusCode < 400 {
		s.noteAccount(route)
		stampDecision(w, r, route, prompt, completion)
		s.rememberCacheForKey(r, keyID, askedModel(r, route), body, payload, resp.StatusCode, stream)
	}
	_ = s.addRouteLog(r, store.LogInput{
		Source: source, RouterKeyID: keyID, ModelID: route.Model.ID,
		StatusCode: resp.StatusCode, LatencyMS: int(time.Since(started).Milliseconds()),
		PromptTokens: prompt, CompletionTokens: completion, ErrorMessage: message, Request: string(request),
	})
	if source == "playground" && resp.StatusCode >= 400 {
		writePlaygroundFailure(w, resp.StatusCode, message, request)
		return true
	}
	if contentType := resp.Header.Get("Content-Type"); contentType != "" {
		w.Header().Set("Content-Type", contentType)
	} else {
		w.Header().Set("Content-Type", "application/json")
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(payload)
	return true
}

func (s *Server) failChat(w http.ResponseWriter, source, keyID, modelID string, status int, typ, code, message string, started time.Time) {
	_ = s.Store.AddLog(store.LogInput{
		Source: source, RouterKeyID: keyID, ModelID: modelID,
		StatusCode: status, LatencyMS: int(time.Since(started).Milliseconds()), ErrorMessage: message,
	})
	if source == "playground" {
		writeAPIError(w, status, message)
		return
	}
	writeOpenAIError(w, status, message, typ, code)
}

func (s *Server) spa(w http.ResponseWriter, r *http.Request) {
	if s.WebDir == "" {
		writeAPIError(w, http.StatusNotFound, "panel build not found; run npm run dev:panel or npm run build:panel")
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.NotFound(w, r)
		return
	}
	rel := strings.TrimPrefix(filepath.Clean("/"+r.URL.Path), string(filepath.Separator))
	if rel == "." || rel == "" {
		rel = "index.html"
	}
	file := filepath.Join(s.WebDir, rel)
	root, err := filepath.Abs(s.WebDir)
	if err != nil {
		http.Error(w, "panel unavailable", http.StatusInternalServerError)
		return
	}
	abs, err := filepath.Abs(file)
	if err != nil || (abs != root && !strings.HasPrefix(abs, root+string(os.PathSeparator))) {
		http.NotFound(w, r)
		return
	}
	if info, err := os.Stat(abs); err == nil && !info.IsDir() {
		http.ServeFile(w, r, abs)
		return
	}
	http.ServeFile(w, r, filepath.Join(root, "index.html"))
}

func streamFormat(protocol string) sse.Format {
	switch protocol {
	case catalog.ProtocolOpenAIChat:
		return &sse.OpenAIChat{}
	default:
		return nil
	}
}

func writeStreamHeaders(w http.ResponseWriter, resp *http.Response) {
	contentType := resp.Header.Get("Content-Type")
	if contentType == "" {
		contentType = "text/event-stream"
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(resp.StatusCode)
}

func upstreamErrorMessage(payload []byte) string {
	var parsed struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(payload, &parsed); err == nil && parsed.Error.Message != "" {
		return parsed.Error.Message
	}
	text := strings.TrimSpace(string(payload))
	if len(text) > 240 {
		text = text[:240]
	}
	return text
}

func providerCredential(slug, apiKey string) string {
	if apiKey != "" {
		return apiKey
	}
	provider, ok := catalog.BySlug(slug)
	if ok {
		return provider.AnonymousKey
	}
	return ""
}

func routeReady(route store.Route) bool {
	if !route.Model.Active || !route.ProviderOn {
		return false
	}
	return route.APIKey != "" || keyOptional(route)
}

func keyOptional(route store.Route) bool {
	if route.KeyOptional {
		return true
	}
	provider, ok := catalog.BySlug(route.Model.ProviderSlug)
	return ok && provider.KeyOptional
}

func routeBlockedMessage(requested string, route store.Route) string {
	if !route.Model.Active {
		return "The model `" + requested + "` is not active. Turn it on from the provider page."
	}
	if route.APIKey == "" && !keyOptional(route) {
		return "Save an API key for " + route.Model.ProviderSlug + " before calling this model."
	}
	return route.Model.ProviderSlug + " is disabled. Enable the provider before calling this model."
}

func validateBaseURL(raw string) error {
	trimmed := strings.TrimRight(strings.TrimSpace(raw), "/")
	switch trimmed {
	case "auggie://cli/stdio", "devin://acp/stdio", "zcode://app-server/stdio", "codex-app-server://cli/websocket":
		return nil
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.Host == "" || parsed.Scheme == "" || parsed.Hostname() == "" {
		return errors.New("base URL must be an absolute URL")
	}
	if strings.ContainsAny(trimmed, "<>") {
		return errors.New("base URL must be a real host, not a placeholder")
	}
	if parsed.Scheme == "https" {
		return nil
	}
	host := parsed.Hostname()
	if parsed.Scheme == "http" && (host == "127.0.0.1" || host == "localhost") {
		return nil
	}
	return errors.New("base URL must use https, or http on localhost")
}

const gcoreHostMessage = "Copy the deployment host from the Gcore console and paste it in Deployment host. It looks like https://model-DEPLOYMENT-PROJECT-ACCOUNT.ai.gcore.dev/v1. WowRouter does not ship a default host."

func gcoreHostProblem(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.ContainsAny(trimmed, "<>") {
		return gcoreHostMessage
	}
	return ""
}
