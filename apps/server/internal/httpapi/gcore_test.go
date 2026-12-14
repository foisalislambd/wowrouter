package httpapi

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"airoute/server/internal/secret"
	"airoute/server/internal/store"
)

func TestGcoreTestConnectionRequiresHost(t *testing.T) {
	dir := t.TempDir()
	key, err := secret.LoadKey(dir)
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(filepath.Join(dir, "airoute.db"), key)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	server := New(db, "", "127.0.0.1:8787", dir)
	req := httptest.NewRequest(http.MethodPost, "/api/providers/gcore/test", strings.NewReader(`{}`))
	req.Host = "127.0.0.1"
	rec := httptest.NewRecorder()
	server.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "Gcore console") {
		t.Fatalf("status %d body %s", rec.Code, rec.Body.String())
	}

	template := "https://model-<deployment>-<project>-<account>.ai.gcore.dev/v1"
	req = httptest.NewRequest(http.MethodPost, "/api/providers/gcore/test", strings.NewReader(`{"baseUrl":"`+template+`"}`))
	req.Host = "127.0.0.1"
	rec = httptest.NewRecorder()
	server.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "does not ship a default host") {
		t.Fatalf("template status %d body %s", rec.Code, rec.Body.String())
	}
}
