package httpapi

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"airoute/server/internal/secret"
	"airoute/server/internal/store"
)

type routesBFixture struct {
	server    *Server
	db        *store.Store
	key       string
	hits      int
	path      string
	auth      string
	xiKey     string
	ctype     string
	body      []byte
	respond   func(w http.ResponseWriter)
	configure func(slug, apiKey string, models ...string)
}

// One shared fixture: opening the store seeds the whole catalog, which is
// slow on a loaded machine. Tests run sequentially and reset capture state.
var (
	sharedRoutesB     *routesBFixture
	sharedRoutesBOnce sync.Once
	sharedRoutesBErr  error
)

func newRoutesBFixture(t *testing.T) *routesBFixture {
	t.Helper()
	sharedRoutesBOnce.Do(func() {
		sharedRoutesB, sharedRoutesBErr = buildRoutesBFixture()
	})
	if sharedRoutesBErr != nil {
		t.Fatal(sharedRoutesBErr)
	}
	f := sharedRoutesB
	f.hits, f.path, f.auth, f.xiKey, f.ctype, f.body, f.respond = 0, "", "", "", "", nil, nil
	return f
}

func buildRoutesBFixture() (*routesBFixture, error) {
	f := &routesBFixture{}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.hits++
		f.path = r.URL.Path
		f.auth = r.Header.Get("Authorization")
		f.xiKey = r.Header.Get("xi-api-key")
		f.ctype = r.Header.Get("Content-Type")
		f.body, _ = io.ReadAll(r.Body)
		if f.respond != nil {
			f.respond(w)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	dir, err := os.MkdirTemp("", "routes-b-fixture")
	if err != nil {
		return nil, err
	}
	key, err := secret.LoadKey(dir)
	if err != nil {
		return nil, err
	}
	db, err := store.Open(filepath.Join(dir, "airoute.db"), key)
	if err != nil {
		return nil, err
	}
	f.db = db
	f.server = New(db, "", "127.0.0.1:8787", dir)
	created, err := db.CreateRouterKey("test")
	if err != nil {
		return nil, err
	}
	f.key = created.Secret
	f.configure = func(slug, apiKey string, models ...string) {
		base := upstream.URL + "/v1"
		enabled := true
		if _, err := db.UpdateProvider(slug, store.ProviderUpdate{BaseURL: &base, APIKey: &apiKey, Enabled: &enabled}); err != nil {
			panic(err)
		}
		for _, model := range models {
			if _, err := db.SetModelActive(slug, model, true); err != nil {
				panic(err)
			}
		}
	}
	return f, nil
}

func (f *routesBFixture) post(t *testing.T, path, contentType string, body []byte, auth bool) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(body))
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if auth {
		req.Header.Set("Authorization", "Bearer "+f.key)
	}
	rec := httptest.NewRecorder()
	f.server.Handler().ServeHTTP(rec, req)
	return rec
}

func multipartBody(t *testing.T, fields map[string]string, fileField, fileName string, fileBytes []byte) ([]byte, string) {
	t.Helper()
	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)
	for name, value := range fields {
		if err := writer.WriteField(name, value); err != nil {
			t.Fatal(err)
		}
	}
	if fileField != "" {
		part, err := writer.CreateFormFile(fileField, fileName)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := part.Write(fileBytes); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes(), writer.FormDataContentType()
}

func TestImageEditsMultipartForwards(t *testing.T) {
	f := newRoutesBFixture(t)
	f.configure("openai", "sk-img", "gpt-image-1")
	body, ctype := multipartBody(t,
		map[string]string{"model": "openai/gpt-image-1", "prompt": "make it blue"},
		"image", "in.png", []byte("PNGDATA"))
	rec := f.post(t, "/v1/images/edits", ctype, body, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d %s", rec.Code, rec.Body.String())
	}
	if f.path != "/v1/images/edits" || f.auth != "Bearer sk-img" {
		t.Fatalf("path %s auth %s", f.path, f.auth)
	}
	if !strings.Contains(string(f.body), "gpt-image-1") || strings.Contains(string(f.body), "openai/gpt-image-1") {
		t.Fatalf("model not rewritten: %s", f.body)
	}
	if !strings.Contains(string(f.body), "make it blue") || !strings.Contains(string(f.body), "PNGDATA") {
		t.Fatalf("prompt/image lost: %s", f.body)
	}
}

func TestImageEditsJSONAndValidation(t *testing.T) {
	f := newRoutesBFixture(t)
	f.configure("openai", "sk-img", "gpt-image-1", "gpt-6-luna")
	rec := f.post(t, "/v1/images/edits", "application/json",
		[]byte(`{"model":"openai/gpt-image-1","prompt":"edit","image":"data:image/png;base64,AAA"}`), true)
	if rec.Code != http.StatusOK || f.path != "/v1/images/edits" {
		t.Fatalf("status %d path %s %s", rec.Code, f.path, rec.Body.String())
	}
	var sent map[string]any
	if json.Unmarshal(f.body, &sent) != nil || sent["model"] != "gpt-image-1" {
		t.Fatalf("sent %s", f.body)
	}
	hits := f.hits
	rec = f.post(t, "/v1/images/edits", "application/json",
		[]byte(`{"model":"openai/gpt-image-1","prompt":"edit"}`), true)
	if rec.Code != http.StatusBadRequest || f.hits != hits {
		t.Fatalf("missing image: status %d hits %d", rec.Code, f.hits)
	}
	rec = f.post(t, "/v1/images/edits", "application/json",
		[]byte(`{"model":"openai/gpt-6-luna","prompt":"edit","image":"data:image/png;base64,AAA"}`), true)
	if rec.Code != http.StatusBadRequest || f.hits != hits {
		t.Fatalf("chat model: status %d hits %d %s", rec.Code, f.hits, rec.Body.String())
	}
	rec = f.post(t, "/v1/images/edits", "application/json",
		[]byte(`{"model":"openai/nope-1","prompt":"edit","image":"x"}`), true)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown model: status %d %s", rec.Code, rec.Body.String())
	}
}

func TestImageUpscaleForwards(t *testing.T) {
	f := newRoutesBFixture(t)
	f.configure("openai", "sk-img", "gpt-image-1")
	body, ctype := multipartBody(t,
		map[string]string{"model": "openai/gpt-image-1", "scale": "2"},
		"image", "in.png", []byte("PNGDATA"))
	rec := f.post(t, "/v1/images/upscale", ctype, body, true)
	if rec.Code != http.StatusOK || f.path != "/v1/images/upscale" {
		t.Fatalf("status %d path %s %s", rec.Code, f.path, rec.Body.String())
	}
	if !strings.Contains(string(f.body), "PNGDATA") {
		t.Fatalf("image lost: %s", f.body)
	}
}

func TestAudioTranslationsForwards(t *testing.T) {
	f := newRoutesBFixture(t)
	f.configure("openai", "sk-aud", "gpt-6-luna")
	body, ctype := multipartBody(t,
		map[string]string{"model": "gpt-6-luna"},
		"file", "in.mp3", []byte("MP3DATA"))
	rec := f.post(t, "/v1/audio/translations", ctype, body, true)
	if rec.Code != http.StatusOK || f.path != "/v1/audio/translations" || f.auth != "Bearer sk-aud" {
		t.Fatalf("status %d path %s auth %s %s", rec.Code, f.path, f.auth, rec.Body.String())
	}
}

func TestOCRMistralForwards(t *testing.T) {
	f := newRoutesBFixture(t)
	f.configure("mistral", "sk-ocr")
	rec := f.post(t, "/v1/ocr", "application/json",
		[]byte(`{"model":"mistral/mistral-ocr-latest","image_url":"https://example.com/a.png","include_image_base64":true}`), true)
	if rec.Code != http.StatusOK || f.path != "/v1/ocr" || f.auth != "Bearer sk-ocr" {
		t.Fatalf("status %d path %s auth %s %s", rec.Code, f.path, f.auth, rec.Body.String())
	}
	var sent struct {
		Model    string `json:"model"`
		Document struct {
			Type     string `json:"type"`
			ImageURL string `json:"image_url"`
		} `json:"document"`
		IncludeImageBase64 bool `json:"include_image_base64"`
	}
	if json.Unmarshal(f.body, &sent) != nil || sent.Model != "mistral-ocr-latest" ||
		sent.Document.Type != "image_url" || sent.Document.ImageURL != "https://example.com/a.png" ||
		!sent.IncludeImageBase64 {
		t.Fatalf("sent %s", f.body)
	}
	// Bare base64 becomes a data URI; PDFs become document_url.
	rec = f.post(t, "/v1/ocr", "application/json",
		[]byte(`{"model":"mistral/mistral-ocr-latest","image":"QUJD"}`), true)
	if rec.Code != http.StatusOK || !strings.Contains(string(f.body), "data:image/png;base64,QUJD") {
		t.Fatalf("base64: status %d sent %s", rec.Code, f.body)
	}
	rec = f.post(t, "/v1/ocr", "application/json",
		[]byte(`{"model":"mistral/mistral-ocr-latest","image_url":"https://example.com/a.pdf"}`), true)
	if rec.Code != http.StatusOK || !strings.Contains(string(f.body), `"document_url"`) {
		t.Fatalf("pdf: status %d sent %s", rec.Code, f.body)
	}
	hits := f.hits
	rec = f.post(t, "/v1/ocr", "application/json",
		[]byte(`{"model":"mistral/mistral-ocr-latest"}`), true)
	if rec.Code != http.StatusBadRequest || f.hits != hits {
		t.Fatalf("missing image: status %d", rec.Code)
	}
	rec = f.post(t, "/v1/ocr", "application/json",
		[]byte(`{"model":"mistral/mistral-large-latest","image_url":"https://example.com/a.png"}`), true)
	if rec.Code != http.StatusBadRequest || f.hits != hits {
		t.Fatalf("chat model: status %d %s", rec.Code, rec.Body.String())
	}
}

func TestMusicElevenLabsForwards(t *testing.T) {
	f := newRoutesBFixture(t)
	f.configure("elevenlabs", "sk-music")
	f.respond = func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write([]byte("MP3BYTES"))
	}
	rec := f.post(t, "/v1/music/generations", "application/json",
		[]byte(`{"model":"elevenlabs/music_v1","prompt":"lofi piano","duration_seconds":30}`), true)
	if rec.Code != http.StatusOK || f.path != "/v1/music" || f.xiKey != "sk-music" {
		t.Fatalf("status %d path %s xi %s %s", rec.Code, f.path, f.xiKey, rec.Body.String())
	}
	var sent map[string]any
	if json.Unmarshal(f.body, &sent) != nil || sent["prompt"] != "lofi piano" ||
		sent["music_length_ms"] != float64(30000) {
		t.Fatalf("sent %s", f.body)
	}
	if _, hasModel := sent["model"]; hasModel {
		t.Fatalf("model field should be dropped for ElevenLabs: %s", f.body)
	}
	if rec.Body.String() != "MP3BYTES" || !strings.HasPrefix(rec.Header().Get("Content-Type"), "audio/") {
		t.Fatalf("audio passthrough: %q %s", rec.Body.String(), rec.Header().Get("Content-Type"))
	}
}

func TestMusicSunoRejectedAndModelsListed(t *testing.T) {
	f := newRoutesBFixture(t)
	f.configure("elevenlabs", "sk-music")
	f.configure("suno", "cookie-value", "chirp-v4")
	rec := f.post(t, "/v1/music/generations", "application/json",
		[]byte(`{"model":"suno/chirp-v4","prompt":"song"}`), true)
	if rec.Code != http.StatusBadRequest || f.hits != 0 {
		t.Fatalf("suno: status %d hits %d %s", rec.Code, f.hits, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "session-cookie") {
		t.Fatalf("suno error should explain: %s", rec.Body.String())
	}
	req := httptest.NewRequest(http.MethodGet, "/v1/music/models", nil)
	req.Header.Set("Authorization", "Bearer "+f.key)
	rec = httptest.NewRecorder()
	f.server.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("models status %d %s", rec.Code, rec.Body.String())
	}
	var listed struct {
		Data []struct {
			ID        string `json:"id"`
			Supported bool   `json:"supported"`
		} `json:"data"`
	}
	if json.Unmarshal(rec.Body.Bytes(), &listed) != nil {
		t.Fatalf("models body %s", rec.Body.String())
	}
	found := map[string]bool{}
	for _, item := range listed.Data {
		found[item.ID] = item.Supported
	}
	if supported, ok := found["elevenlabs/music_v1"]; !ok || !supported {
		t.Fatalf("elevenlabs music model missing/unsupported: %v", found)
	}
	if supported, ok := found["suno/chirp-v4"]; !ok || supported {
		t.Fatalf("suno model should be listed unsupported: %v", found)
	}
}

func TestRoutesBRequireAuth(t *testing.T) {
	f := newRoutesBFixture(t)
	for _, path := range []string{"/v1/images/edits", "/v1/images/upscale", "/v1/audio/translations", "/v1/ocr", "/v1/music/generations"} {
		rec := f.post(t, path, "application/json", []byte(`{"model":"x"}`), false)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s without key: status %d", path, rec.Code)
		}
	}
	req := httptest.NewRequest(http.MethodGet, "/v1/music/models", nil)
	rec := httptest.NewRecorder()
	f.server.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("music models without key: status %d", rec.Code)
	}
	if f.hits != 0 {
		t.Fatalf("upstream hit %d times without auth", f.hits)
	}
}
