package httpapi

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"strconv"

	"airoute/server/internal/store"
)

// Database backup endpoints. allowPanel (loopback Host/Origin checks plus the
// panel session when a password/OIDC is on) gates every /api/ route before
// these handlers run; RBAC, when present, additionally restricts operator
// accounts on /api/backups mutations. Restore and upload are the risky ones:
// they also require the panel password to be turned on, matching the safety
// model for other dangerous features. A restore is only staged here — it
// applies on the next server start, never under the running database.

func (s *Server) backupRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/backups", s.listBackups)
	mux.HandleFunc("POST /api/backups", s.createBackup)
	mux.HandleFunc("POST /api/backups/upload", s.uploadBackup)
	mux.HandleFunc("GET /api/backups/{id}/download", s.downloadBackup)
	mux.HandleFunc("POST /api/backups/{id}/restore", s.restoreBackup)
	mux.HandleFunc("DELETE /api/backups/{id}", s.deleteBackup)
}

func (s *Server) listBackups(w http.ResponseWriter, _ *http.Request) {
	backups, err := store.ListBackups(s.DataDir)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"backups":        backups,
		"restorePending": store.RestorePending(s.DataDir),
		"keep":           store.BackupKeep,
	})
}

func (s *Server) createBackup(w http.ResponseWriter, _ *http.Request) {
	backup, err := s.Store.CreateBackup(s.DataDir)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"backup": backup})
}

func (s *Server) downloadBackup(w http.ResponseWriter, r *http.Request) {
	info, err := store.BackupPath(s.DataDir, r.PathValue("id"))
	if err != nil {
		writeBackupError(w, err)
		return
	}
	file, err := os.Open(info.Path)
	if err != nil {
		writeBackupError(w, err)
		return
	}
	defer file.Close()
	stat, err := file.Stat()
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/vnd.sqlite3")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", info.ID+".db"))
	w.Header().Set("Content-Length", strconv.FormatInt(stat.Size(), 10))
	w.Header().Set("X-Backup-SHA256", info.SHA256)
	http.ServeContent(w, r, info.ID+".db", stat.ModTime(), file)
}

func (s *Server) restoreBackup(w http.ResponseWriter, r *http.Request) {
	if !s.requirePanelPasswordOn(w, "restore a backup") {
		return
	}
	var body struct {
		Confirm bool `json:"confirm"`
	}
	if err := readJSON(r, &body); err != nil || !body.Confirm {
		writeAPIError(w, http.StatusBadRequest, "send {\"confirm\":true} to stage this restore; it replaces the database on the next restart")
		return
	}
	backup, err := store.StageRestore(s.DataDir, r.PathValue("id"))
	if err != nil {
		writeBackupError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"backup":          backup,
		"restorePending":  true,
		"restartRequired": true,
		"message":         "Restore staged. Restart WowRouter to apply it; the current database is kept as airoute.db.pre-restore-*.",
	})
}

// uploadBackup accepts a raw SQLite file as the request body (any
// X-Filename header is ignored; the snapshot id is generated server-side),
// validates header + integrity, and stores it as a snapshot. It does not
// restore anything by itself.
func (s *Server) uploadBackup(w http.ResponseWriter, r *http.Request) {
	if !s.requirePanelPasswordOn(w, "upload a backup") {
		return
	}
	if r.ContentLength > store.MaxBackupUpload {
		writeAPIError(w, http.StatusRequestEntityTooLarge, "uploaded backup is larger than 512 MB")
		return
	}
	defer r.Body.Close()
	backup, err := store.ImportBackup(s.DataDir, r.Body, store.MaxBackupUpload)
	if err != nil {
		if errors.Is(err, store.ErrBackupTooLarge) {
			writeAPIError(w, http.StatusRequestEntityTooLarge, err.Error())
			return
		}
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"backup": backup})
}

func (s *Server) deleteBackup(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := store.DeleteBackup(s.DataDir, id); err != nil {
		writeBackupError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": id})
}

// requirePanelPasswordOn refuses risky backup actions while no panel
// password is set, even from loopback.
func (s *Server) requirePanelPasswordOn(w http.ResponseWriter, action string) bool {
	on, err := s.Store.PanelAuthEnabled()
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return false
	}
	if !on {
		writeAPIError(w, http.StatusBadRequest,
			"turn on the panel password in Settings before you "+action)
		return false
	}
	return true
}

func writeBackupError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrInvalidBackupID):
		writeAPIError(w, http.StatusBadRequest, "invalid backup id")
	case errors.Is(err, store.ErrNotFound), errors.Is(err, os.ErrNotExist):
		writeAPIError(w, http.StatusNotFound, "backup not found")
	case errors.Is(err, store.ErrBackupCorrupt):
		writeAPIError(w, http.StatusUnprocessableEntity, err.Error())
	default:
		writeAPIError(w, http.StatusInternalServerError, err.Error())
	}
}
