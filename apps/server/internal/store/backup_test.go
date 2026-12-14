package store

import (
	"bytes"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"airoute/server/internal/secret"
)

// One shared store: Open syncs the whole catalog, so keep it to a single
// database and run the backup lifecycle against it in order.
func TestBackupLifecycle(t *testing.T) {
	dir := t.TempDir()
	key, err := secret.LoadKey(dir)
	if err != nil {
		t.Fatal(err)
	}
	s, err := Open(filepath.Join(dir, "airoute.db"), key)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	// Create + list + verify.
	first, err := s.CreateBackup(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !ValidBackupID(first.ID) || first.Kind != "snapshot" || first.SizeBytes == 0 || len(first.SHA256) != 64 {
		t.Fatalf("bad backup info: %+v", first)
	}
	if stat, err := os.Stat(filepath.Join(dir, "backups")); err != nil || stat.Mode().Perm() != 0o700 {
		t.Fatalf("backups dir mode = %v, %v; want 0700", stat.Mode().Perm(), err)
	}
	if stat, err := os.Stat(first.Path); err != nil || stat.Mode().Perm() != 0o600 {
		t.Fatalf("backup file mode = %v, %v; want 0600", stat.Mode().Perm(), err)
	}
	if _, err := os.Stat(filepath.Join(dir, "backups", first.ID+".json")); err != nil {
		t.Fatalf("manifest missing: %v", err)
	}
	list, err := ListBackups(dir)
	if err != nil || len(list) != 1 || list[0].ID != first.ID {
		t.Fatalf("list = %+v, %v", list, err)
	}
	if _, err := VerifyBackup(dir, first.ID); err != nil {
		t.Fatalf("verify fresh backup: %v", err)
	}

	// Tamper detection: flip a byte in a second snapshot.
	second, err := s.CreateBackup(dir)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(second.Path)
	if err != nil {
		t.Fatal(err)
	}
	raw[len(raw)/2] ^= 0xff
	if err := os.WriteFile(second.Path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyBackup(dir, second.ID); !errors.Is(err, ErrBackupCorrupt) {
		t.Fatalf("verify tampered = %v, want ErrBackupCorrupt", err)
	}
	if _, err := StageRestore(dir, second.ID); !errors.Is(err, ErrBackupCorrupt) {
		t.Fatalf("stage tampered = %v, want ErrBackupCorrupt", err)
	}
	if RestorePending(dir) {
		t.Fatal("tampered backup must not stage a restore")
	}
	if err := DeleteBackup(dir, second.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := BackupPath(dir, second.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted backup lookup = %v, want ErrNotFound", err)
	}

	// Traversal and malformed ids are rejected before touching disk.
	for _, id := range []string{
		"", "..", "../airoute", "..%2fairoute", "wowrouter-20261214T131631Z/../../airoute",
		"/etc/passwd", "airoute", "wowrouter-20261214T131631Z.db",
		"wowrouter-20261214T131631Z-XYZ123", "wowrouter-2026",
	} {
		if _, err := BackupPath(dir, id); !errors.Is(err, ErrInvalidBackupID) {
			t.Errorf("BackupPath(%q) = %v, want ErrInvalidBackupID", id, err)
		}
		if err := DeleteBackup(dir, id); !errors.Is(err, ErrInvalidBackupID) {
			t.Errorf("DeleteBackup(%q) = %v, want ErrInvalidBackupID", id, err)
		}
		if _, err := StageRestore(dir, id); !errors.Is(err, ErrInvalidBackupID) {
			t.Errorf("StageRestore(%q) = %v, want ErrInvalidBackupID", id, err)
		}
	}

	// Upload: a real snapshot imports as kind=upload, garbage is refused.
	snapshot, err := os.ReadFile(first.Path)
	if err != nil {
		t.Fatal(err)
	}
	uploaded, err := ImportBackup(dir, bytes.NewReader(snapshot), MaxBackupUpload)
	if err != nil {
		t.Fatal(err)
	}
	if uploaded.Kind != "upload" || uploaded.SHA256 != first.SHA256 {
		t.Fatalf("uploaded = %+v", uploaded)
	}
	if _, err := ImportBackup(dir, strings.NewReader("not a database at all"), MaxBackupUpload); !errors.Is(err, ErrBackupCorrupt) {
		t.Fatalf("import garbage = %v, want ErrBackupCorrupt", err)
	}
	if _, err := ImportBackup(dir, bytes.NewReader(snapshot), 16); err == nil {
		t.Fatal("import over the size cap must fail")
	}
	if err := DeleteBackup(dir, uploaded.ID); err != nil {
		t.Fatal(err)
	}

	// Stage a restore of the first snapshot.
	if _, err := StageRestore(dir, first.ID); err != nil {
		t.Fatal(err)
	}
	if !RestorePending(dir) {
		t.Fatal("restore should be pending after staging")
	}
	pending, err := os.ReadFile(filepath.Join(dir, pendingDBName))
	if err != nil || !bytes.Equal(pending, snapshot) {
		t.Fatalf("pending copy mismatch: %v", err)
	}

	// Retention: 25 fake snapshots dated after the real ones, so both the
	// staged first snapshot and the next real create fall outside the keep
	// window; pruning must still spare the staged source and the
	// just-created snapshot.
	base := time.Now().UTC().Add(time.Hour)
	for i := 0; i < 25; i++ {
		when := base.Add(time.Duration(i) * time.Minute)
		id := fmt.Sprintf("wowrouter-%s-%06x", when.Format(backupIDTimeForm), i)
		fake := BackupInfo{ID: id, CreatedAt: when.Format(time.RFC3339), SizeBytes: 4, SHA256: strings.Repeat("0", 64), Kind: "snapshot"}
		if err := os.WriteFile(filepath.Join(dir, "backups", id+".db"), []byte("fake"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := writeManifest(filepath.Join(dir, "backups"), fake); err != nil {
			t.Fatal(err)
		}
	}
	third, err := s.CreateBackup(dir)
	if err != nil {
		t.Fatal(err)
	}
	list, err = ListBackups(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != BackupKeep+2 { // keep window + staged source + just-created
		t.Fatalf("retention kept %d backups, want %d", len(list), BackupKeep+2)
	}
	ids := map[string]bool{}
	for _, backup := range list {
		ids[backup.ID] = true
	}
	if !ids[third.ID] {
		t.Fatal("retention deleted the just-created backup")
	}
	if !ids[first.ID] {
		t.Fatal("retention deleted the staged restore source")
	}
	for i := 1; i < len(list); i++ {
		if list[i-1].CreatedAt < list[i].CreatedAt {
			t.Fatalf("list not newest first at %d: %s < %s", i, list[i-1].CreatedAt, list[i].CreatedAt)
		}
	}
}

func TestBackupApplyPendingRestore(t *testing.T) {
	// A minimal real SQLite file, not a full store.Open (catalog sync is
	// slow and irrelevant to the file swap).
	dir := t.TempDir()
	livePath := filepath.Join(dir, "airoute.db")
	raw, err := sql.Open("sqlite", livePath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`CREATE TABLE t (v TEXT); INSERT INTO t VALUES ('snapshot')`); err != nil {
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
	snapshot, err := os.ReadFile(livePath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ensureBackupDir(dir); err != nil {
		t.Fatal(err)
	}
	id := "wowrouter-20261214T131631Z-a1b2c3"
	backupPath := filepath.Join(dir, "backups", id+".db")
	if err := os.WriteFile(backupPath, snapshot, 0o600); err != nil {
		t.Fatal(err)
	}
	sum, size, err := hashFile(backupPath)
	if err != nil {
		t.Fatal(err)
	}
	backup := BackupInfo{ID: id, CreatedAt: "2026-12-14T13:16:31Z", SizeBytes: size, SHA256: sum, Kind: "snapshot", Path: backupPath}
	if err := writeManifest(filepath.Join(dir, "backups"), backup); err != nil {
		t.Fatal(err)
	}
	// Diverge the live database from the snapshot.
	if err := os.WriteFile(livePath, append(append([]byte{}, snapshot...), 0), 0o600); err != nil {
		t.Fatal(err)
	}

	// No marker: nothing applied, no error.
	if applied, err := ApplyPendingRestore(dir); applied || err != nil {
		t.Fatalf("apply with nothing staged = %v, %v", applied, err)
	}

	// Stage, add stale WAL sidecars, then apply as startup would.
	if _, err := StageRestore(dir, backup.ID); err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"-wal", "-shm"} {
		if err := os.WriteFile(filepath.Join(dir, "airoute.db"+suffix), []byte("stale"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	applied, err := ApplyPendingRestore(dir)
	if err != nil || !applied {
		t.Fatalf("apply staged = %v, %v", applied, err)
	}
	if RestorePending(dir) {
		t.Fatal("marker should be gone after apply")
	}
	restored, err := os.ReadFile(livePath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(restored, snapshot) {
		t.Fatal("airoute.db is not the restored snapshot")
	}
	kept, err := filepath.Glob(filepath.Join(dir, "airoute.db.pre-restore-*"))
	if err != nil || len(kept) != 1 {
		t.Fatalf("pre-restore copies = %v, %v; want exactly one kept", kept, err)
	}
	for _, suffix := range []string{"-wal", "-shm"} {
		if _, err := os.Stat(filepath.Join(dir, "airoute.db"+suffix)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("stale sidecar %s survived restore", suffix)
		}
	}

	// Corrupt pending: error, original kept, pending left for inspection.
	if err := os.WriteFile(filepath.Join(dir, pendingDBName), []byte("garbage, not sqlite"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, pendingMarkName), []byte(`{"sourceId":"x"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	applied, err = ApplyPendingRestore(dir)
	if applied || err == nil {
		t.Fatalf("apply corrupt = %v, %v; want error and no apply", applied, err)
	}
	after, err := os.ReadFile(livePath)
	if err != nil || !bytes.Equal(after, snapshot) {
		t.Fatal("corrupt pending must not touch the live database")
	}
	if _, err := os.Stat(filepath.Join(dir, pendingDBName)); err != nil {
		t.Fatal("corrupt pending file should be left in place")
	}
}
