package store

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Database backups: point-in-time SQLite snapshots of <dataDir>/airoute.db in
// <dataDir>/backups/, plus a staged-restore mechanism that swaps the database
// file on the next start (see ApplyPendingRestore). A snapshot holds the
// database only, not the secret key file, so provider keys inside it stay
// readable only with the same data directory's key.
//
// Retention is fixed: after a snapshot is created or uploaded, only the
// newest BackupKeep snapshots are kept. Pruning never deletes the snapshot
// that was just created, nor the source of a staged restore.

const (
	// BackupKeep is how many snapshots retention keeps after a create/upload.
	BackupKeep = 20
	// MaxBackupUpload caps an uploaded snapshot file.
	MaxBackupUpload = 512 << 20

	backupDirName    = "backups"
	pendingDBName    = "restore-pending.db"
	pendingMarkName  = "restore-pending.json"
	liveDBName       = "airoute.db"
	sqliteHeader     = "SQLite format 3\x00"
	backupIDTimeForm = "20060102T150405Z"
)

var (
	// ErrInvalidBackupID is returned for an id that is not a snapshot name.
	ErrInvalidBackupID = errors.New("invalid backup id")
	// ErrBackupCorrupt is returned when a snapshot fails verification.
	ErrBackupCorrupt = errors.New("backup failed verification")
	// ErrBackupTooLarge is returned when an upload exceeds the size cap.
	ErrBackupTooLarge = errors.New("uploaded backup is too large")
)

// backupIDPattern is the only accepted snapshot id shape: the filename base
// this package generates. Anything else (path separators, dots, traversal)
// is rejected before it touches the filesystem.
var backupIDPattern = regexp.MustCompile(`^wowrouter-\d{8}T\d{6}Z(-[0-9a-f]{6})?$`)

// BackupInfo describes one snapshot. Path is for server-side use only and is
// never serialised, so API responses do not leak absolute paths.
type BackupInfo struct {
	ID        string `json:"id"`
	CreatedAt string `json:"createdAt"`
	SizeBytes int64  `json:"sizeBytes"`
	SHA256    string `json:"sha256"`
	Kind      string `json:"kind"` // "snapshot" (taken here) or "upload"
	Path      string `json:"-"`
}

type restoreMarker struct {
	SourceID string `json:"sourceId"`
	StagedAt string `json:"stagedAt"`
	SHA256   string `json:"sha256"`
}

func ValidBackupID(id string) bool { return backupIDPattern.MatchString(id) }

func backupDir(dataDir string) string { return filepath.Join(dataDir, backupDirName) }

func ensureBackupDir(dataDir string) (string, error) {
	dir := backupDir(dataDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	// Tighten a pre-existing directory too: snapshots hold encrypted keys
	// and request logs.
	if err := os.Chmod(dir, 0o700); err != nil {
		return "", err
	}
	return dir, nil
}

func newBackupID(now time.Time) (string, error) {
	raw := make([]byte, 3)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return "wowrouter-" + now.UTC().Format(backupIDTimeForm) + "-" + hex.EncodeToString(raw), nil
}

// CreateBackup snapshots the live database with VACUUM INTO, which produces a
// consistent copy even while the server is writing. The snapshot lands in
// <dataDir>/backups/ with a JSON manifest sidecar, then retention prunes.
func (s *Store) CreateBackup(dataDir string) (BackupInfo, error) {
	dir, err := ensureBackupDir(dataDir)
	if err != nil {
		return BackupInfo{}, err
	}
	now := time.Now().UTC()
	id, err := newBackupID(now)
	if err != nil {
		return BackupInfo{}, err
	}
	tmp := filepath.Join(dir, ".tmp-"+id+".db")
	defer os.Remove(tmp)
	// VACUUM INTO takes a string literal, not a bound parameter; escape the
	// single quotes in the path.
	literal := "'" + strings.ReplaceAll(tmp, "'", "''") + "'"
	if _, err := s.db.Exec(`VACUUM INTO ` + literal); err != nil {
		return BackupInfo{}, fmt.Errorf("snapshot database: %w", err)
	}
	return finishBackup(dataDir, dir, tmp, id, now, "snapshot")
}

// ImportBackup stores an uploaded SQLite file as a snapshot after checking
// its header and integrity. The id is generated here; any client-supplied
// filename is ignored.
func ImportBackup(dataDir string, r io.Reader, limit int64) (BackupInfo, error) {
	if limit <= 0 || limit > MaxBackupUpload {
		limit = MaxBackupUpload
	}
	dir, err := ensureBackupDir(dataDir)
	if err != nil {
		return BackupInfo{}, err
	}
	now := time.Now().UTC()
	id, err := newBackupID(now)
	if err != nil {
		return BackupInfo{}, err
	}
	tmp := filepath.Join(dir, ".tmp-"+id+".db")
	defer os.Remove(tmp)
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return BackupInfo{}, err
	}
	written, copyErr := io.Copy(out, io.LimitReader(r, limit+1))
	closeErr := out.Close()
	if copyErr != nil {
		return BackupInfo{}, copyErr
	}
	if closeErr != nil {
		return BackupInfo{}, closeErr
	}
	if written > limit {
		return BackupInfo{}, fmt.Errorf("%w: larger than %d bytes", ErrBackupTooLarge, limit)
	}
	if written == 0 {
		return BackupInfo{}, fmt.Errorf("%w: uploaded file is empty", ErrBackupCorrupt)
	}
	if err := verifySQLiteFile(tmp); err != nil {
		return BackupInfo{}, err
	}
	return finishBackup(dataDir, dir, tmp, id, now, "upload")
}

// finishBackup moves a verified temp file into place, writes its manifest,
// prunes old snapshots, and returns its info.
func finishBackup(dataDir, dir, tmp, id string, now time.Time, kind string) (BackupInfo, error) {
	final := filepath.Join(dir, id+".db")
	if err := os.Chmod(tmp, 0o600); err != nil {
		return BackupInfo{}, err
	}
	if err := os.Rename(tmp, final); err != nil {
		return BackupInfo{}, err
	}
	sum, size, err := hashFile(final)
	if err != nil {
		return BackupInfo{}, err
	}
	info := BackupInfo{
		ID:        id,
		CreatedAt: now.UTC().Format(time.RFC3339),
		SizeBytes: size,
		SHA256:    sum,
		Kind:      kind,
		Path:      final,
	}
	if err := writeManifest(dir, info); err != nil {
		return BackupInfo{}, err
	}
	// Retention failure must not fail the backup that just succeeded; the
	// next create prunes again.
	_ = pruneBackups(dataDir, BackupKeep, id)
	return info, nil
}

func writeManifest(dir string, info BackupInfo) error {
	raw, err := json.MarshalIndent(info, "", "  ")
	if err != nil {
		return err
	}
	tmp := filepath.Join(dir, ".tmp-"+info.ID+".json")
	if err := os.WriteFile(tmp, append(raw, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, info.ID+".json"))
}

// ListBackups returns snapshots newest first. Files without a manifest are
// still listed (hash computed, time from the filename) so a snapshot copied
// in by hand is usable.
func ListBackups(dataDir string) ([]BackupInfo, error) {
	dir := backupDir(dataDir)
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return []BackupInfo{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := []BackupInfo{}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || entry.Type()&os.ModeSymlink != 0 || !strings.HasSuffix(name, ".db") {
			continue
		}
		id := strings.TrimSuffix(name, ".db")
		if !ValidBackupID(id) {
			continue
		}
		info, err := readBackupInfo(dir, id)
		if err != nil {
			continue // vanished mid-listing; skip rather than fail the list
		}
		out = append(out, info)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt != out[j].CreatedAt {
			return out[i].CreatedAt > out[j].CreatedAt
		}
		return out[i].ID > out[j].ID
	})
	return out, nil
}

func readBackupInfo(dir, id string) (BackupInfo, error) {
	path := filepath.Join(dir, id+".db")
	// A symlinked snapshot could point anywhere on disk; snapshots are
	// regular files this package wrote, so refuse links outright.
	if link, err := os.Lstat(path); err == nil && link.Mode()&os.ModeSymlink != 0 {
		return BackupInfo{}, fmt.Errorf("%w: snapshot is a symbolic link", ErrBackupCorrupt)
	}
	stat, err := os.Stat(path)
	if err != nil {
		return BackupInfo{}, err
	}
	info := BackupInfo{ID: id, SizeBytes: stat.Size(), Kind: "snapshot", Path: path}
	if raw, err := os.ReadFile(filepath.Join(dir, id+".json")); err == nil {
		var manifest BackupInfo
		if json.Unmarshal(raw, &manifest) == nil && manifest.ID == id {
			info.CreatedAt = manifest.CreatedAt
			info.SHA256 = manifest.SHA256
			if manifest.Kind != "" {
				info.Kind = manifest.Kind
			}
		}
	}
	if info.CreatedAt == "" {
		if when, err := time.Parse(backupIDTimeForm, strings.TrimPrefix(id, "wowrouter-")[:len(backupIDTimeForm)]); err == nil {
			info.CreatedAt = when.UTC().Format(time.RFC3339)
		} else {
			info.CreatedAt = stat.ModTime().UTC().Format(time.RFC3339)
		}
	}
	if info.SHA256 == "" {
		sum, _, err := hashFile(path)
		if err != nil {
			return BackupInfo{}, err
		}
		info.SHA256 = sum
	}
	return info, nil
}

// BackupPath resolves a snapshot id to its file after strict validation.
func BackupPath(dataDir, id string) (BackupInfo, error) {
	if !ValidBackupID(id) {
		return BackupInfo{}, ErrInvalidBackupID
	}
	info, err := readBackupInfo(backupDir(dataDir), id)
	if errors.Is(err, os.ErrNotExist) {
		return BackupInfo{}, ErrNotFound
	}
	return info, err
}

// VerifyBackup checks the manifest hash (when present), the SQLite header,
// and PRAGMA integrity_check on a read-only open.
func VerifyBackup(dataDir, id string) (BackupInfo, error) {
	info, err := BackupPath(dataDir, id)
	if err != nil {
		return BackupInfo{}, err
	}
	sum, size, err := hashFile(info.Path)
	if err != nil {
		return BackupInfo{}, err
	}
	// readBackupInfo fills SHA256 from the manifest when one exists; a
	// mismatch means the file changed after it was snapshotted. Check it
	// first so a tampered file is refused without an integrity scan.
	if info.SHA256 != "" && info.SHA256 != sum {
		return BackupInfo{}, fmt.Errorf("%w: sha256 mismatch for %s", ErrBackupCorrupt, id)
	}
	if err := verifySQLiteFile(info.Path); err != nil {
		return BackupInfo{}, err
	}
	info.SHA256 = sum
	info.SizeBytes = size
	return info, nil
}

func verifySQLiteFile(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	header := make([]byte, len(sqliteHeader))
	_, readErr := io.ReadFull(f, header)
	f.Close()
	if readErr != nil || string(header) != sqliteHeader {
		return fmt.Errorf("%w: not a SQLite database file", ErrBackupCorrupt)
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	u := url.URL{Scheme: "file", Path: "/" + filepath.ToSlash(abs)}
	db, err := sql.Open("sqlite", u.String()+"?mode=ro&_pragma=query_only(1)&_pragma=busy_timeout(5000)")
	if err != nil {
		return err
	}
	defer db.Close()
	rows, err := db.Query(`PRAGMA integrity_check`)
	if err != nil {
		return fmt.Errorf("%w: integrity check: %v", ErrBackupCorrupt, err)
	}
	defer rows.Close()
	checked := false
	for rows.Next() {
		var result string
		if err := rows.Scan(&result); err != nil {
			return err
		}
		checked = true
		if result != "ok" {
			return fmt.Errorf("%w: integrity check: %s", ErrBackupCorrupt, result)
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("%w: integrity check: %v", ErrBackupCorrupt, err)
	}
	if !checked {
		return fmt.Errorf("%w: integrity check returned nothing", ErrBackupCorrupt)
	}
	return nil
}

// StageRestore verifies a snapshot and copies it to restore-pending.db with
// a marker. The live database is untouched; the swap happens on next start
// (ApplyPendingRestore), so the caller must tell the user a restart is
// required. Staging again replaces the previously staged restore.
func StageRestore(dataDir, id string) (BackupInfo, error) {
	info, err := VerifyBackup(dataDir, id)
	if err != nil {
		return BackupInfo{}, err
	}
	pending := filepath.Join(dataDir, pendingDBName)
	tmp := pending + ".tmp"
	defer os.Remove(tmp)
	if err := copyFileSync(info.Path, tmp); err != nil {
		return BackupInfo{}, err
	}
	if err := os.Rename(tmp, pending); err != nil {
		return BackupInfo{}, err
	}
	marker := restoreMarker{SourceID: id, StagedAt: time.Now().UTC().Format(time.RFC3339), SHA256: info.SHA256}
	raw, err := json.MarshalIndent(marker, "", "  ")
	if err != nil {
		return BackupInfo{}, err
	}
	// The marker is written last: its presence is what arms the restore.
	if err := os.WriteFile(filepath.Join(dataDir, pendingMarkName), append(raw, '\n'), 0o600); err != nil {
		return BackupInfo{}, err
	}
	return info, nil
}

// RestorePending reports whether a restore is staged for the next start.
func RestorePending(dataDir string) bool {
	if _, err := os.Stat(filepath.Join(dataDir, pendingMarkName)); err != nil {
		return false
	}
	_, err := os.Stat(filepath.Join(dataDir, pendingDBName))
	return err == nil
}

func stagedSourceID(dataDir string) string {
	raw, err := os.ReadFile(filepath.Join(dataDir, pendingMarkName))
	if err != nil {
		return ""
	}
	var marker restoreMarker
	if json.Unmarshal(raw, &marker) != nil {
		return ""
	}
	return marker.SourceID
}

// DeleteBackup removes one snapshot and its manifest. A staged restore copy
// is independent, so deleting its source does not cancel the restore.
func DeleteBackup(dataDir, id string) error {
	info, err := BackupPath(dataDir, id)
	if err != nil {
		return err
	}
	if err := os.Remove(info.Path); err != nil {
		return err
	}
	_ = os.Remove(filepath.Join(backupDir(dataDir), id+".json"))
	return nil
}

// pruneBackups keeps the newest keep snapshots, plus protectID (the one just
// created) and the staged-restore source even if they fall outside the window.
func pruneBackups(dataDir string, keep int, protectID string) error {
	backups, err := ListBackups(dataDir)
	if err != nil {
		return err
	}
	staged := stagedSourceID(dataDir)
	var firstErr error
	for i, backup := range backups {
		if i < keep || backup.ID == protectID || backup.ID == staged {
			continue
		}
		if err := DeleteBackup(dataDir, backup.ID); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// ApplyPendingRestore swaps a staged restore into place. It must run before
// the database is opened. Behaviour:
//   - No marker: nothing to do (a stray restore-pending.db without a marker
//     is left alone and reported as an error so it is not silently ignored).
//   - Pending file fails verification: error, original database kept, pending
//     files left in place for inspection; delete them by hand to cancel.
//   - Success: the current airoute.db is renamed to
//     airoute.db.pre-restore-<timestamp> (kept, never deleted here), its
//     -wal/-shm sidecars are removed, the pending file becomes airoute.db,
//     and the marker is removed. If the swap fails midway, the original is
//     renamed back when possible.
func ApplyPendingRestore(dataDir string) (bool, error) {
	markerPath := filepath.Join(dataDir, pendingMarkName)
	pendingPath := filepath.Join(dataDir, pendingDBName)
	if _, err := os.Stat(markerPath); errors.Is(err, os.ErrNotExist) {
		if _, err := os.Stat(pendingPath); err == nil {
			return false, fmt.Errorf("%s exists without %s; restore not applied, files left in place", pendingDBName, pendingMarkName)
		}
		return false, nil
	} else if err != nil {
		return false, err
	}
	if err := verifySQLiteFile(pendingPath); err != nil {
		return false, fmt.Errorf("staged restore not applied: %w", err)
	}
	if want := stagedSHA(dataDir); want != "" {
		sum, _, err := hashFile(pendingPath)
		if err != nil {
			return false, err
		}
		if sum != want {
			return false, fmt.Errorf("staged restore not applied: %w: sha256 mismatch", ErrBackupCorrupt)
		}
	}

	livePath := filepath.Join(dataDir, liveDBName)
	keptPath := ""
	if _, err := os.Stat(livePath); err == nil {
		keptPath = livePath + ".pre-restore-" + time.Now().UTC().Format(backupIDTimeForm)
		for i := 1; ; i++ {
			if _, err := os.Stat(keptPath); errors.Is(err, os.ErrNotExist) {
				break
			}
			keptPath = fmt.Sprintf("%s.pre-restore-%s-%d", livePath, time.Now().UTC().Format(backupIDTimeForm), i)
		}
		if err := os.Rename(livePath, keptPath); err != nil {
			return false, fmt.Errorf("keep current database before restore: %w", err)
		}
	}
	// Sidecars belong to the replaced database; leaving them would replay
	// the old WAL into the restored file.
	_ = os.Remove(livePath + "-wal")
	_ = os.Remove(livePath + "-shm")
	if err := os.Rename(pendingPath, livePath); err != nil {
		if keptPath != "" {
			_ = os.Rename(keptPath, livePath) // best-effort rollback
		}
		return false, fmt.Errorf("install restored database: %w", err)
	}
	_ = os.Chmod(livePath, 0o600)
	if err := os.Remove(markerPath); err != nil {
		return true, fmt.Errorf("restore applied but marker not removed: %w", err)
	}
	return true, nil
}

func stagedSHA(dataDir string) string {
	raw, err := os.ReadFile(filepath.Join(dataDir, pendingMarkName))
	if err != nil {
		return ""
	}
	var marker restoreMarker
	if json.Unmarshal(raw, &marker) != nil {
		return ""
	}
	return marker.SHA256
}

func hashFile(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	size, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), size, nil
}

func copyFileSync(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Sync(); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
