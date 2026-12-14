import { ConfirmDialog, useToast } from "@/components/ui/feedback";
import { useCallback, useEffect, useRef, useState } from "react";

type BackupInfo = {
  id: string;
  createdAt: string;
  sizeBytes: number;
  sha256: string;
  kind: string;
};

type BackupList = {
  backups: BackupInfo[];
  restorePending: boolean;
  keep: number;
};

// Local fetch following lib/api.ts: JSON errors surface as {error}, and a 401
// asks the app shell to show the sign-in page again.
async function backupRequest<T>(path: string, init?: RequestInit): Promise<T> {
  const response = await fetch(path, {
    ...init,
    headers: { "Content-Type": "application/json", ...init?.headers },
  });
  const data = (await response.json().catch(() => ({}))) as { error?: string };
  if (!response.ok) {
    if (response.status === 401) window.dispatchEvent(new Event("wowrouter-auth"));
    throw new Error(data.error || response.statusText);
  }
  return data as T;
}

function formatSize(bytes: number) {
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
}

/**
 * Database snapshots: create, download, upload, delete, and staged restore.
 * A restore never swaps the live database — it applies on the next restart,
 * and the server requires the panel password to be on for restore/upload.
 * Snapshots hold the database only, not the secret key file, so encrypted
 * provider keys stay readable only in this data folder.
 */
export function BackupSettings() {
  const [backups, setBackups] = useState<BackupInfo[]>([]);
  const [restorePending, setRestorePending] = useState(false);
  const [keep, setKeep] = useState(20);
  const [loaded, setLoaded] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const [restoreTarget, setRestoreTarget] = useState<BackupInfo | null>(null);
  const [deleteTarget, setDeleteTarget] = useState<BackupInfo | null>(null);
  const fileRef = useRef<HTMLInputElement>(null);
  const toast = useToast();

  const reload = useCallback(async () => {
    const result = await backupRequest<BackupList>("/api/backups");
    setBackups(result.backups || []);
    setRestorePending(Boolean(result.restorePending));
    if (result.keep) setKeep(result.keep);
    setLoaded(true);
  }, []);

  useEffect(() => {
    reload().catch((err: Error) => setError(err.message));
  }, [reload]);

  async function run(action: () => Promise<string>) {
    setBusy(true);
    setError("");
    setNotice("");
    try {
      const message = await action();
      await reload();
      setNotice(message);
      toast(message);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Backup action failed");
    } finally {
      setBusy(false);
    }
  }

  function onCreate() {
    void run(async () => {
      const result = await backupRequest<{ backup: BackupInfo }>("/api/backups", { method: "POST" });
      return `Snapshot created (${formatSize(result.backup.sizeBytes)}).`;
    });
  }

  async function onDownload(backup: BackupInfo) {
    setError("");
    try {
      const response = await fetch(`/api/backups/${encodeURIComponent(backup.id)}/download`);
      if (!response.ok) {
        const data = (await response.json().catch(() => ({}))) as { error?: string };
        if (response.status === 401) window.dispatchEvent(new Event("wowrouter-auth"));
        throw new Error(data.error || response.statusText);
      }
      const url = URL.createObjectURL(await response.blob());
      const link = document.createElement("a");
      link.href = url;
      link.download = `${backup.id}.db`;
      link.click();
      URL.revokeObjectURL(url);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Download failed");
    }
  }

  function onRestore() {
    const target = restoreTarget;
    if (!target) return;
    setRestoreTarget(null);
    void run(async () => {
      const result = await backupRequest<{ message: string }>(
        `/api/backups/${encodeURIComponent(target.id)}/restore`,
        { method: "POST", body: JSON.stringify({ confirm: true }) },
      );
      return result.message || "Restore staged. Restart WowRouter to apply it.";
    });
  }

  function onDelete() {
    const target = deleteTarget;
    if (!target) return;
    setDeleteTarget(null);
    void run(async () => {
      await backupRequest(`/api/backups/${encodeURIComponent(target.id)}`, { method: "DELETE" });
      return "Snapshot deleted.";
    });
  }

  function onUpload(file: File) {
    void run(async () => {
      const result = await backupRequest<{ backup: BackupInfo }>("/api/backups/upload", {
        method: "POST",
        headers: { "Content-Type": "application/vnd.sqlite3" },
        body: file,
      });
      return `Uploaded as a snapshot (${formatSize(result.backup.sizeBytes)}). Use Restore on it to stage it.`;
    });
  }

  const button =
    "rounded-lg border border-gray-200 px-3 py-1.5 text-sm dark:border-gray-700 dark:text-gray-200 disabled:opacity-60";

  return (
    <div className="border-t border-gray-100 pt-4 dark:border-gray-800">
      <p className="text-xs tracking-wide text-gray-500 uppercase">Backups</p>
      <p className="mt-1 text-sm text-gray-600 dark:text-gray-300">
        Snapshots of the router database (providers, keys, settings, logs), kept in the data folder.
        The newest {keep} are kept. A snapshot does not include the secret key file, so encrypted
        provider keys stay readable only with this data folder. Restoring replaces the database on
        the <strong>next restart</strong> and needs the panel password turned on; the replaced
        database is kept as <span className="font-mono text-xs">airoute.db.pre-restore-*</span>.
      </p>
      {restorePending && (
        <p className="mt-2 rounded-lg bg-amber-50 px-3 py-2 text-sm text-amber-700 dark:bg-amber-500/10 dark:text-amber-300">
          A restore is staged and will replace the database on the next restart.
        </p>
      )}
      {error && <p className="mt-2 text-sm text-error-500">{error}</p>}
      {notice && <p className="mt-2 text-sm text-success-600">{notice}</p>}
      <div className="mt-3 flex flex-wrap gap-2">
        <button
          type="button"
          onClick={onCreate}
          disabled={busy}
          className="rounded-lg bg-brand-500 px-3 py-2 text-sm font-medium text-white hover:bg-brand-600 disabled:opacity-60"
        >
          Create snapshot
        </button>
        <button type="button" onClick={() => fileRef.current?.click()} disabled={busy} className={button}>
          Upload restore file…
        </button>
        <input
          ref={fileRef}
          type="file"
          accept=".db,application/vnd.sqlite3"
          className="hidden"
          onChange={(event) => {
            const file = event.target.files?.[0];
            event.target.value = "";
            if (file) onUpload(file);
          }}
        />
      </div>
      <div className="mt-3 space-y-2">
        {loaded && backups.length === 0 && (
          <p className="text-sm text-gray-500">No snapshots yet.</p>
        )}
        {backups.map((backup) => (
          <div
            key={backup.id}
            className="flex flex-wrap items-center justify-between gap-3 rounded-lg border border-gray-200 px-3 py-2 dark:border-gray-700"
          >
            <div className="min-w-0 text-sm">
              <p className="font-medium text-gray-900 dark:text-white">
                {new Date(backup.createdAt).toLocaleString()} · {formatSize(backup.sizeBytes)}
                {backup.kind === "upload" ? " · uploaded" : ""}
              </p>
              <p className="truncate font-mono text-xs text-gray-500">
                {backup.id} · sha256 {backup.sha256.slice(0, 12)}…
              </p>
            </div>
            <div className="flex flex-wrap gap-2">
              <button type="button" onClick={() => void onDownload(backup)} disabled={busy} className={button}>
                Download
              </button>
              <button type="button" onClick={() => setRestoreTarget(backup)} disabled={busy} className={button}>
                Restore…
              </button>
              <button
                type="button"
                onClick={() => setDeleteTarget(backup)}
                disabled={busy}
                className="rounded-lg border border-error-200 px-3 py-1.5 text-sm text-error-500 hover:bg-error-50 disabled:opacity-60 dark:border-error-500/30 dark:hover:bg-error-500/10"
              >
                Delete
              </button>
            </div>
          </div>
        ))}
      </div>
      <ConfirmDialog
        open={restoreTarget !== null}
        title="Restore this snapshot?"
        body="The restore is staged now and replaces the whole database on the next restart. Changes made after the snapshot will be gone; the current database is kept as airoute.db.pre-restore-* in the data folder."
        confirmLabel="Stage restore"
        busy={busy}
        onClose={() => setRestoreTarget(null)}
        onConfirm={onRestore}
      />
      <ConfirmDialog
        open={deleteTarget !== null}
        title="Delete this snapshot?"
        body="This permanently deletes the snapshot file. A restore already staged from it still applies on the next restart."
        confirmLabel="Delete snapshot"
        busy={busy}
        onClose={() => setDeleteTarget(null)}
        onConfirm={onDelete}
      />
    </div>
  );
}
