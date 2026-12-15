package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"airoute/server/internal/secret"
	"airoute/server/internal/store"
)

// fakeUpstream is a scriptable OpenAI-compatible upstream. Replies depend on
// the model and on markers in the prompt, so synthesizer/judge calls are
// recognizable without real credentials.
type fakeUpstream struct {
	mu         sync.Mutex
	calls      []string // "model|last-user-content"
	fail       map[string]bool
	failLeft   map[string]int
	failStatus map[string]int
	delay      map[string]time.Duration
	judgeReply string
	cur, max   atomic.Int32
}

func (f *fakeUpstream) handler(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Model    string `json:"model"`
		Stream   bool   `json:"stream"`
		Messages []struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		} `json:"messages"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	var all strings.Builder
	lastUser := ""
	for _, message := range body.Messages {
		all.WriteString(message.Content)
		all.WriteString("\n")
		if message.Role == "user" {
			lastUser = message.Content
		}
	}
	f.mu.Lock()
	f.calls = append(f.calls, body.Model+"|"+lastUser)
	fail := f.fail[body.Model]
	if f.failLeft[body.Model] > 0 {
		f.failLeft[body.Model]--
		fail = true
	}
	code := f.failStatus[body.Model]
	delay := f.delay[body.Model]
	judgeReply := f.judgeReply
	f.mu.Unlock()

	cur := f.cur.Add(1)
	for {
		max := f.max.Load()
		if cur <= max || f.max.CompareAndSwap(max, cur) {
			break
		}
	}
	if delay > 0 {
		time.Sleep(delay)
	}
	f.cur.Add(-1)

	if fail {
		if code == 0 {
			code = http.StatusInternalServerError
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_, _ = w.Write([]byte(`{"error":{"message":"boom"}}`))
		return
	}
	text := "answer from " + body.Model
	switch {
	case strings.Contains(all.String(), "PANEL RESPONSES"):
		text = "merged answer"
	case strings.Contains(all.String(), "=== CANDIDATES ==="):
		if judgeReply != "" {
			text = judgeReply
		} else {
			text = `{"scores":[{"candidate":1,"score":4},{"candidate":2,"score":9}]}`
		}
	case body.Model == "gpt-4o-mini" && strings.Contains(all.String(), "You draft."):
		text = "draft text"
	case strings.Contains(lastUser, "Rewrite this draft:"):
		text = "final: " + lastUser
	}
	if body.Stream {
		w.Header().Set("Content-Type", "text/event-stream")
		chunk, _ := json.Marshal(map[string]any{
			"model":   body.Model,
			"choices": []any{map[string]any{"index": 0, "delta": map[string]any{"content": text}}},
		})
		_, _ = w.Write([]byte("data: " + string(chunk) + "\n\ndata: [DONE]\n\n"))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"object": "chat.completion",
		"model":  body.Model,
		"choices": []any{map[string]any{
			"index":         0,
			"message":       map[string]any{"role": "assistant", "content": text},
			"finish_reason": "stop",
		}},
		"usage": map[string]any{"prompt_tokens": 10, "completion_tokens": 5, "total_tokens": 15},
	})
}

func (f *fakeUpstream) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

type strategyFixture struct {
	server *Server
	db     *store.Store
	secret string
	fake   *fakeUpstream
	models map[string]string // upstream id -> public model id
}

func newStrategyFixture(t *testing.T) *strategyFixture {
	t.Helper()
	fake := &fakeUpstream{fail: map[string]bool{}, delay: map[string]time.Duration{}}
	upstream := httptest.NewServer(http.HandlerFunc(fake.handler))
	t.Cleanup(upstream.Close)
	dir := t.TempDir()
	key, err := secret.LoadKey(dir)
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(filepath.Join(dir, "airoute.db"), key)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	enabled := true
	base := upstream.URL
	apiKey := "test-key"
	if _, err := db.UpdateProvider("openai", store.ProviderUpdate{BaseURL: &base, APIKey: &apiKey, Enabled: &enabled}); err != nil {
		t.Fatal(err)
	}
	models := map[string]string{}
	for _, upstreamID := range []string{"gpt-4o-mini", "gpt-4o", "gpt-6-luna", "gpt-5.6-luna", "gpt-5.6-terra"} {
		model, err := db.SetModelActive("openai", upstreamID, true)
		if err != nil {
			t.Fatal(err)
		}
		models[upstreamID] = model.ID
	}
	created, err := db.CreateRouterKey("test")
	if err != nil {
		t.Fatal(err)
	}
	return &strategyFixture{
		server: New(db, "", "127.0.0.1:8787", dir),
		db:     db,
		secret: created.Secret,
		fake:   fake,
		models: models,
	}
}

func (f *strategyFixture) save(t *testing.T, name, strategy string, upstreamIDs []string, config store.ComboConfig) string {
	t.Helper()
	models := make([]string, 0, len(upstreamIDs))
	for _, id := range upstreamIDs {
		models = append(models, f.models[id])
	}
	if config.SynthesizerModel != "" {
		config.SynthesizerModel = f.models[config.SynthesizerModel]
	}
	if config.JudgeModel != "" {
		config.JudgeModel = f.models[config.JudgeModel]
	}
	saved, err := f.db.SaveFallbackConfig(name, models, strategy, nil, &config)
	if err != nil {
		t.Fatal(err)
	}
	return saved.ModelID
}

func (f *strategyFixture) chat(model string, stream bool) *httptest.ResponseRecorder {
	body := `{"model":"` + model + `","messages":[{"role":"user","content":"write a poem"}]}`
	if stream {
		body = `{"model":"` + model + `","stream":true,"messages":[{"role":"user","content":"write a poem"}]}`
	}
	return postChat(f.server, f.secret, body)
}

func (f *strategyFixture) routeNotes(t *testing.T) []string {
	t.Helper()
	logs, _, err := f.db.SearchLogs("", "", 50, 0)
	if err != nil {
		t.Fatal(err)
	}
	notes := make([]string, 0, len(logs))
	for _, log := range logs {
		notes = append(notes, log.RouteNote)
	}
	return notes
}

func TestFusionSynthesizesPanel(t *testing.T) {
	f := newStrategyFixture(t)
	model := f.save(t, "Team", "fusion", []string{"gpt-4o-mini", "gpt-4o"},
		store.ComboConfig{SynthesizerModel: "gpt-6-luna"})
	rec := f.chat(model, false)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "merged answer") {
		t.Fatalf("fusion %d %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("X-WowRouter-Fusion-Panel"); got != "2/2" {
		t.Fatalf("panel header = %q", got)
	}
	if got := rec.Header().Get("X-WowRouter-Strategy"); got != "fusion" {
		t.Fatalf("strategy header = %q", got)
	}
	if f.fake.callCount() != 3 {
		t.Fatalf("upstream calls = %d, want panel 2 + synthesizer 1", f.fake.callCount())
	}
	notes := strings.Join(f.routeNotes(t), "\n")
	for _, want := range []string{"fusion panel 1/2", "fusion panel 2/2", "fusion synthesizer", "parent fallback/team"} {
		if !strings.Contains(notes, want) {
			t.Fatalf("activity notes missing %q:\n%s", want, notes)
		}
	}
}

func TestFusionStreaming(t *testing.T) {
	f := newStrategyFixture(t)
	model := f.save(t, "Team", "fusion", []string{"gpt-4o-mini", "gpt-4o"},
		store.ComboConfig{SynthesizerModel: "gpt-6-luna"})
	rec := f.chat(model, true)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "merged answer") ||
		!strings.Contains(rec.Body.String(), "[DONE]") {
		t.Fatalf("fusion stream %d %s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "text/event-stream") {
		t.Fatalf("content type = %q", ct)
	}
}

func TestFusionSingleSurvivorAnswersDirectly(t *testing.T) {
	f := newStrategyFixture(t)
	f.fake.fail["gpt-4o"] = true
	model := f.save(t, "Team", "fusion", []string{"gpt-4o-mini", "gpt-4o"}, store.ComboConfig{})
	rec := f.chat(model, false)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "answer from gpt-4o-mini") {
		t.Fatalf("fusion survivor %d %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("X-WowRouter-Fusion-Panel"); got != "1/2" {
		t.Fatalf("panel header = %q", got)
	}
	if f.fake.callCount() != 2 {
		t.Fatalf("upstream calls = %d, want 2 panel calls and no synthesizer", f.fake.callCount())
	}
}

func TestPipelineTemplates(t *testing.T) {
	f := newStrategyFixture(t)
	model := f.save(t, "Chain", "pipeline", []string{"gpt-4o-mini", "gpt-4o"}, store.ComboConfig{
		StepTemplates: []string{"You draft.", "Rewrite this draft: {{previous}} (original: {{input}})"},
	})
	rec := f.chat(model, false)
	want := "final: Rewrite this draft: draft text (original: write a poem)"
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), want) {
		t.Fatalf("pipeline %d %s, want %q", rec.Code, rec.Body.String(), want)
	}
	notes := strings.Join(f.routeNotes(t), "\n")
	for _, want := range []string{"pipeline step 1/2", "pipeline step 2/2", "parent fallback/chain"} {
		if !strings.Contains(notes, want) {
			t.Fatalf("activity notes missing %q:\n%s", want, notes)
		}
	}
}

func TestPipelineStreamingFinalStep(t *testing.T) {
	f := newStrategyFixture(t)
	model := f.save(t, "Chain", "pipeline", []string{"gpt-4o-mini", "gpt-4o"}, store.ComboConfig{
		StepTemplates: []string{"You draft.", "Rewrite this draft: {{previous}}"},
	})
	rec := f.chat(model, true)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "final: Rewrite this draft: draft text") ||
		!strings.Contains(rec.Body.String(), "[DONE]") {
		t.Fatalf("pipeline stream %d %s", rec.Code, rec.Body.String())
	}
}

func TestPipelineStepFailureIsExplicit(t *testing.T) {
	f := newStrategyFixture(t)
	f.fake.fail["gpt-4o-mini"] = true
	model := f.save(t, "Chain", "pipeline", []string{"gpt-4o-mini", "gpt-4o"}, store.ComboConfig{})
	rec := f.chat(model, false)
	if rec.Code < 400 || !strings.Contains(rec.Body.String(), "Pipeline step 1") {
		t.Fatalf("pipeline failure %d %s", rec.Code, rec.Body.String())
	}
	if f.fake.callCount() != 1 {
		t.Fatalf("upstream calls = %d, want only the failed first step", f.fake.callCount())
	}
}

func TestJevPicksBestCandidate(t *testing.T) {
	f := newStrategyFixture(t)
	model := f.save(t, "Judge", "judge", []string{"gpt-4o-mini", "gpt-4o"},
		store.ComboConfig{JudgeModel: "gpt-6-luna"})
	rec := f.chat(model, false)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "answer from gpt-4o") {
		t.Fatalf("judge %d %s", rec.Code, rec.Body.String())
	}
	scores := rec.Header().Get("X-WowRouter-Jev-Scores")
	if !strings.Contains(scores, f.models["gpt-4o-mini"]) || !strings.Contains(scores, `"score":9`) {
		t.Fatalf("judge scores header = %q", scores)
	}
	if !strings.Contains(rec.Body.String(), `"wowrouter"`) || !strings.Contains(rec.Body.String(), `"scores"`) {
		t.Fatalf("judge metadata missing: %s", rec.Body.String())
	}
	notes := strings.Join(f.routeNotes(t), "\n")
	for _, want := range []string{"judge candidate 1/2", "judge candidate 2/2", "judge →", "parent fallback/judge"} {
		if !strings.Contains(notes, want) {
			t.Fatalf("activity notes missing %q:\n%s", want, notes)
		}
	}
}

func TestJevJudgeParseFallback(t *testing.T) {
	f := newStrategyFixture(t)
	f.fake.judgeReply = "both look fine to me"
	model := f.save(t, "Judge", "judge", []string{"gpt-4o-mini", "gpt-4o"},
		store.ComboConfig{JudgeModel: "gpt-6-luna"})
	rec := f.chat(model, false)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "answer from gpt-4o-mini") {
		t.Fatalf("judge fallback %d %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("X-WowRouter-Jev-Fallback"); got != "judge_unparseable" {
		t.Fatalf("fallback header = %q", got)
	}
	if got := rec.Header().Get("X-WowRouter-Jev-Scores"); got != "[]" {
		t.Fatalf("scores header = %q", got)
	}
}

func TestJevStreaming(t *testing.T) {
	f := newStrategyFixture(t)
	model := f.save(t, "Judge", "judge", []string{"gpt-4o-mini", "gpt-4o"},
		store.ComboConfig{JudgeModel: "gpt-6-luna"})
	rec := f.chat(model, true)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "answer from gpt-4o") ||
		!strings.Contains(rec.Body.String(), "[DONE]") {
		t.Fatalf("judge stream %d %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("X-WowRouter-Jev-Scores") == "" {
		t.Fatal("judge scores header missing on stream")
	}
}

func TestFusionParallelLimit(t *testing.T) {
	f := newStrategyFixture(t)
	panel := []string{"gpt-4o-mini", "gpt-4o", "gpt-5.6-luna", "gpt-5.6-terra"}
	for _, id := range panel {
		f.fake.delay[id] = 150 * time.Millisecond
	}
	model := f.save(t, "Team", "fusion", panel, store.ComboConfig{
		SynthesizerModel: "gpt-6-luna", MaxParallel: 2,
	})
	rec := f.chat(model, false)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "merged answer") {
		t.Fatalf("fusion parallel %d %s", rec.Code, rec.Body.String())
	}
	if got := f.fake.max.Load(); got > 2 {
		t.Fatalf("max concurrent upstream calls = %d, want <= 2", got)
	}
}

func TestFusionTimeoutDropsStraggler(t *testing.T) {
	f := newStrategyFixture(t)
	f.fake.delay["gpt-5.6-luna"] = 1500 * time.Millisecond
	model := f.save(t, "Team", "fusion", []string{"gpt-4o-mini", "gpt-4o", "gpt-5.6-luna"},
		store.ComboConfig{SynthesizerModel: "gpt-6-luna", TimeoutMS: 300})
	started := time.Now()
	rec := f.chat(model, false)
	if elapsed := time.Since(started); elapsed > 1200*time.Millisecond {
		t.Fatalf("fusion took %s, straggler was not dropped", elapsed)
	}
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "merged answer") {
		t.Fatalf("fusion timeout %d %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("X-WowRouter-Fusion-Panel"); got != "2/3" {
		t.Fatalf("panel header = %q", got)
	}
}

func TestComboConfigAPI(t *testing.T) {
	f := newStrategyFixture(t)
	body := `{"name":"Team","strategy":"fusion","models":["` + f.models["gpt-4o-mini"] + `","` + f.models["gpt-4o"] +
		`"],"config":{"synthesizerModel":"` + f.models["gpt-6-luna"] + `","timeoutMs":5000,"maxParallel":2,"stepTemplates":["a","b"]}}`
	req := httptest.NewRequest(http.MethodPost, "/api/fallbacks", strings.NewReader(body))
	req.Host = "127.0.0.1"
	rec := httptest.NewRecorder()
	f.server.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"synthesizerModel"`) ||
		!strings.Contains(rec.Body.String(), `"timeoutMs":5000`) {
		t.Fatalf("save fallback %d %s", rec.Code, rec.Body.String())
	}
	listReq := httptest.NewRequest(http.MethodGet, "/api/fallbacks", nil)
	listReq.Host = "127.0.0.1"
	listRec := httptest.NewRecorder()
	f.server.Handler().ServeHTTP(listRec, listReq)
	if listRec.Code != http.StatusOK || !strings.Contains(listRec.Body.String(), `"maxParallel":2`) ||
		!strings.Contains(listRec.Body.String(), `"strategy":"fusion"`) {
		t.Fatalf("list fallbacks %d %s", listRec.Code, listRec.Body.String())
	}
	bad := `{"name":"Bad","strategy":"judge","models":["` + f.models["gpt-4o-mini"] + `","` + f.models["gpt-4o"] +
		`"],"config":{"maxParallel":99}}`
	badReq := httptest.NewRequest(http.MethodPost, "/api/fallbacks", strings.NewReader(bad))
	badReq.Host = "127.0.0.1"
	badRec := httptest.NewRecorder()
	f.server.Handler().ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("invalid config accepted: %d %s", badRec.Code, badRec.Body.String())
	}
}

func TestParseJevScores(t *testing.T) {
	scores, ok := parseJevScores("Here you go:\n```json\n{\"scores\":[{\"candidate\":2,\"score\":12},{\"candidate\":1,\"score\":3}]}\n```", 2)
	if !ok || scores[0] != 3 || scores[1] != 10 {
		t.Fatalf("scores = %v ok=%v", scores, ok)
	}
	if _, ok := parseJevScores(`{"scores":[{"candidate":1,"score":3}]}`, 2); ok {
		t.Fatal("missing candidate accepted")
	}
	if _, ok := parseJevScores("no json", 2); ok {
		t.Fatal("garbage accepted")
	}
}

func TestExtractCapturedTextShapes(t *testing.T) {
	cases := map[string]string{
		`{"choices":[{"message":{"content":"openai"}}]}`:                              "openai",
		`{"choices":[{"message":{"content":[{"type":"text","text":"parts"}]}}]}`:      "parts",
		`{"content":[{"type":"text","text":"anthropic"}]}`:                            "anthropic",
		`{"candidates":[{"content":{"parts":[{"text":"gemini"}]}}]}`:                  "gemini",
		"data: {\"choices\":[{\"delta\":{\"content\":\"sse\"}}]}\n\ndata: [DONE]\n\n": "sse",
	}
	for payload, want := range cases {
		if got := extractCapturedText([]byte(payload)); got != want {
			t.Fatalf("extract %s = %q, want %q", payload, got, want)
		}
	}
}

func TestPipelineStepBodyTemplates(t *testing.T) {
	body := []byte(`{"model":"fallback/chain","messages":[{"role":"user","content":"write a poem"}]}`)
	first := pipelineStepBody(body, "Draft about {{input}}", "write a poem", "", true)
	if !strings.Contains(string(first), "Draft about write a poem") || !strings.Contains(string(first), `"role":"system"`) {
		t.Fatalf("first step body = %s", first)
	}
	next := pipelineStepBody(body, "", "write a poem", "draft text", false)
	if !strings.Contains(string(next), "draft text") || strings.Contains(string(next), "write a poem") {
		t.Fatalf("transform body = %s", next)
	}
	if got := renderTemplate("{{previous}} + {{input}}", "in", "prev"); got != "prev + in" {
		t.Fatalf("render = %q", got)
	}
}
