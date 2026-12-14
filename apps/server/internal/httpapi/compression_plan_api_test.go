package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"airoute/server/internal/secret"
	"airoute/server/internal/store"
)

// The routes are registered directly here because Server.Handler wiring is
// the lead's step; the allowPanel wrapper mirrors Handler so the panel-auth
// behaviour of the /api/ prefix is exercised too.
func compressionPlanTestHandler(t *testing.T) (http.Handler, *Server) {
	t.Helper()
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
	server := New(db, "", "127.0.0.1:8787", dir)
	mux := http.NewServeMux()
	server.compressionPlanRoutes(mux)
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !server.allowPanel(w, r) {
			return
		}
		mux.ServeHTTP(w, r)
	})
	return handler, server
}

func compressionRequest(t *testing.T, handler http.Handler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	var req *http.Request
	if body != "" {
		req = jsonRequest(method, path, body)
	} else {
		req = httptest.NewRequest(method, path, nil)
		req.Host = "127.0.0.1"
		req.RemoteAddr = "127.0.0.1:1234"
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func TestCompressionPlansAPI(t *testing.T) {
	handler, server := compressionPlanTestHandler(t)

	rec := compressionRequest(t, handler, http.MethodGet, "/api/compression/plans", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"combos":{}`) {
		t.Fatalf("list = %d %s", rec.Code, rec.Body.String())
	}
	// Save a per-combo plan in compact string form and a default as object.
	rec = compressionRequest(t, handler, http.MethodPut, "/api/compression/plans",
		`{"combo":"fast","plan":"dedup>light"}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"fast"`) {
		t.Fatalf("save combo = %d %s", rec.Code, rec.Body.String())
	}
	rec = compressionRequest(t, handler, http.MethodPut, "/api/compression/plans",
		`{"combo":"default","plan":{"steps":[{"mode":"light"}],"minFidelity":0.8}}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("save default = %d %s", rec.Code, rec.Body.String())
	}
	plan, ok := server.compressionPlanFor("fast")
	if !ok || plan.String() != "dedup>light" {
		t.Fatalf("compressionPlanFor(fast) = %+v %v", plan, ok)
	}
	plan, ok = server.compressionPlanFor("unknown-combo")
	if !ok || plan.String() != "light" || plan.MinFidelity != 0.8 {
		t.Fatalf("compressionPlanFor(default) = %+v %v", plan, ok)
	}
	// Invalid plan is a 400, not a stored stub.
	rec = compressionRequest(t, handler, http.MethodPut, "/api/compression/plans",
		`{"combo":"bad","plan":"nope"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad plan = %d %s", rec.Code, rec.Body.String())
	}
	// Preview by combo and by inline plan.
	rec = compressionRequest(t, handler, http.MethodPost, "/api/compression/plans/preview",
		`{"text":"hello   world\nhello   world","combo":"fast"}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"hello world"`) {
		t.Fatalf("preview combo = %d %s", rec.Code, rec.Body.String())
	}
	// Gate rejection keeps the original and shows the attempt.
	destructive := strings.Repeat("The quarterly report covers revenue and growth in detail. ", 14) +
		"Final figure 1234567 dollars, see https://example.com/reports/q4."
	body, _ := json.Marshal(map[string]any{
		"text": destructive,
		"plan": map[string]any{"steps": []any{map[string]any{"mode": "ultra"}}, "minFidelity": 0.85},
	})
	rec = compressionRequest(t, handler, http.MethodPost, "/api/compression/plans/preview", string(body))
	var preview struct {
		Text          string `json:"text"`
		AttemptedText string `json:"attemptedText"`
		Report        struct {
			GatePassed bool   `json:"gatePassed"`
			GateReason string `json:"gateReason"`
		} `json:"report"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &preview); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusOK || preview.Text != destructive || preview.Report.GatePassed ||
		preview.AttemptedText == destructive || preview.Report.GateReason == "" {
		t.Fatalf("gated preview = %d %+v", rec.Code, preview)
	}
	// Delete, then 404 on repeat.
	rec = compressionRequest(t, handler, http.MethodDelete, "/api/compression/plans/fast", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("delete = %d %s", rec.Code, rec.Body.String())
	}
	rec = compressionRequest(t, handler, http.MethodDelete, "/api/compression/plans?combo=fast", "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("delete again = %d %s", rec.Code, rec.Body.String())
	}
}

func TestCompressionEvalAndCCRAPI(t *testing.T) {
	handler, _ := compressionPlanTestHandler(t)

	rec := compressionRequest(t, handler, http.MethodPost, "/api/compression/eval", `{}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("eval = %d %s", rec.Code, rec.Body.String())
	}
	var report struct {
		Total  int `json:"total"`
		Failed int `json:"failed"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &report); err != nil || report.Total != 5 || report.Failed != 0 {
		t.Fatalf("eval report = %+v err=%v body=%s", report, err, rec.Body.String())
	}
	rec = compressionRequest(t, handler, http.MethodPost, "/api/compression/eval",
		`{"cases":[{"name":"x","text":"hello   world","plan":"light","mustKeep":["hello"]}]}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"passed":1`) {
		t.Fatalf("eval supplied = %d %s", rec.Code, rec.Body.String())
	}

	// CCR round trip through the API.
	rec = compressionRequest(t, handler, http.MethodPost, "/api/compression/ccr",
		`{"text":"the original chunk","ttlSeconds":3600}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("ccr store = %d %s", rec.Code, rec.Body.String())
	}
	var stored struct {
		Hash  string `json:"hash"`
		Token string `json:"token"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &stored); err != nil || stored.Hash == "" ||
		stored.Token != "<<ccr:"+stored.Hash+">>" {
		t.Fatalf("ccr stored = %+v err=%v", stored, err)
	}
	rec = compressionRequest(t, handler, http.MethodGet, "/api/compression/ccr/"+stored.Hash, "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "the original chunk") {
		t.Fatalf("ccr get = %d %s", rec.Code, rec.Body.String())
	}
	rec = compressionRequest(t, handler, http.MethodDelete, "/api/compression/ccr/"+stored.Hash, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("ccr delete = %d %s", rec.Code, rec.Body.String())
	}
	rec = compressionRequest(t, handler, http.MethodGet, "/api/compression/ccr/"+stored.Hash, "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("ccr get after delete = %d %s", rec.Code, rec.Body.String())
	}
	rec = compressionRequest(t, handler, http.MethodDelete, "/api/compression/ccr", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "deletedExpired") {
		t.Fatalf("ccr cleanup = %d %s", rec.Code, rec.Body.String())
	}
}
