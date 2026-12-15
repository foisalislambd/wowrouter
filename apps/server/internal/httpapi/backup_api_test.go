package httpapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"airoute/server/internal/secret"
	"airoute/server/internal/store"
)

func TestBackupAPI(t *testing.T) {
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
	handler := New(db, "", "127.0.0.1:8787", dir).Handler()

	var session *http.Cookie
	do := func(method, path string, body []byte) *httptest.ResponseRecorder {
		var req *http.Request
		if body != nil {
			req = httptest.NewRequest(method, path, bytes.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
		} else {
			req = httptest.NewRequest(method, path, nil)
		}
		req.Host = "127.0.0.1"
		req.RemoteAddr = "127.0.0.1:1234"
		if session != nil {
			req.AddCookie(session)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	// Empty list, then create a snapshot (no password needed to create).
	rec := do(http.MethodGet, "/api/backups", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"backups":[]`) ||
		!strings.Contains(rec.Body.String(), `"restorePending":false`) {
		t.Fatalf("empty list = %d %s", rec.Code, rec.Body.String())
	}
	rec = do(http.MethodPost, "/api/backups", nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create = %d %s", rec.Code, rec.Body.String())
	}
	var created struct {
		Backup store.BackupInfo `json:"backup"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil || !store.ValidBackupID(created.Backup.ID) {
		t.Fatalf("create body = %s (%v)", rec.Body.String(), err)
	}
	if strings.Contains(rec.Body.String(), dir) {
		t.Fatalf("create response leaks the data dir path: %s", rec.Body.String())
	}
	id := created.Backup.ID

	// List shows it; download streams the SQLite file as an attachment.
	rec = do(http.MethodGet, "/api/backups", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), id) {
		t.Fatalf("list = %d %s", rec.Code, rec.Body.String())
	}
	rec = do(http.MethodGet, "/api/backups/"+id+"/download", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("download = %d %s", rec.Code, rec.Body.String())
	}
	if !strings.HasPrefix(rec.Body.String(), "SQLite format 3\x00") {
		t.Fatal("download is not a SQLite file")
	}
	if disposition := rec.Header().Get("Content-Disposition"); !strings.Contains(disposition, id+".db") {
		t.Fatalf("download disposition = %q", disposition)
	}
	snapshot := rec.Body.Bytes()

	// Bad ids and missing backups.
	if rec := do(http.MethodGet, "/api/backups/not-a-backup/download", nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("download bad id = %d, want 400", rec.Code)
	}
	if rec := do(http.MethodDelete, "/api/backups/wowrouter-20200101T000000Z-000000", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("delete missing = %d, want 404", rec.Code)
	}

	// Restore needs confirm AND the panel password on.
	if rec := do(http.MethodPost, "/api/backups/"+id+"/restore", []byte(`{}`)); rec.Code != http.StatusBadRequest {
		t.Fatalf("restore without confirm/password = %d %s, want 400", rec.Code, rec.Body.String())
	}
	rec = do(http.MethodPost, "/api/backups/"+id+"/restore", []byte(`{"confirm":true}`))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "panel password") {
		t.Fatalf("restore with password off = %d %s, want 400 naming the panel password", rec.Code, rec.Body.String())
	}
	if store.RestorePending(dir) {
		t.Fatal("restore must not stage while the panel password is off")
	}
	rec = do(http.MethodPost, "/api/backups/upload", snapshot)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "panel password") {
		t.Fatalf("upload with password off = %d %s, want 400", rec.Code, rec.Body.String())
	}

	// Turn the password on: unauthenticated calls are refused, a signed-in
	// session can restore and upload.
	if err := db.ConfigurePanelAuth(true, "backup-test-password", ""); err != nil {
		t.Fatal(err)
	}
	if rec := do(http.MethodGet, "/api/backups", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("list without session = %d, want 401", rec.Code)
	}
	rec = do(http.MethodPost, "/api/session", []byte(`{"password":"backup-test-password"}`))
	if rec.Code != http.StatusOK {
		t.Fatalf("login = %d %s", rec.Code, rec.Body.String())
	}
	for _, cookie := range rec.Result().Cookies() {
		session = cookie
	}
	if session == nil {
		t.Fatal("login set no session cookie")
	}

	if rec := do(http.MethodPost, "/api/backups/"+id+"/restore", []byte(`{}`)); rec.Code != http.StatusBadRequest {
		t.Fatalf("restore without confirm = %d, want 400", rec.Code)
	}
	rec = do(http.MethodPost, "/api/backups/"+id+"/restore", []byte(`{"confirm":true}`))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"restartRequired":true`) {
		t.Fatalf("restore = %d %s", rec.Code, rec.Body.String())
	}
	if !store.RestorePending(dir) {
		t.Fatal("restore should be staged after confirm")
	}
	rec = do(http.MethodGet, "/api/backups", nil)
	if !strings.Contains(rec.Body.String(), `"restorePending":true`) {
		t.Fatalf("list after stage = %s", rec.Body.String())
	}

	// Upload stores a validated snapshot; garbage is a 400.
	rec = do(http.MethodPost, "/api/backups/upload", snapshot)
	if rec.Code != http.StatusCreated || !strings.Contains(rec.Body.String(), `"kind":"upload"`) {
		t.Fatalf("upload = %d %s", rec.Code, rec.Body.String())
	}
	var uploaded struct {
		Backup store.BackupInfo `json:"backup"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &uploaded); err != nil {
		t.Fatal(err)
	}
	if rec := do(http.MethodPost, "/api/backups/upload", []byte("definitely not sqlite")); rec.Code != http.StatusBadRequest {
		t.Fatalf("upload garbage = %d %s, want 400", rec.Code, rec.Body.String())
	}

	// Delete works and the file is gone.
	if rec := do(http.MethodDelete, "/api/backups/"+uploaded.Backup.ID, nil); rec.Code != http.StatusOK {
		t.Fatalf("delete = %d %s", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(filepath.Join(dir, "backups", uploaded.Backup.ID+".db")); !os.IsNotExist(err) {
		t.Fatalf("deleted backup file still present: %v", err)
	}
}
