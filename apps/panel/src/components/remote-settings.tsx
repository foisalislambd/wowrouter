import {
  exportSyncBundle,
  getRemoteStatus,
  importSyncBundle,
  startTunnel,
  stopTunnel,
  type RemoteStatus,
} from "@/lib/api";
import { useEffect, useState } from "react";

const field =
  "h-10 w-full rounded-lg border border-gray-200 bg-white px-3 text-sm outline-none focus:border-brand-400 dark:border-gray-700 dark:bg-white/5 dark:text-white";
const button =
  "rounded-lg bg-brand-500 px-3 py-2 text-sm font-medium text-white hover:bg-brand-600 disabled:opacity-60";
const ghost =
  "rounded-lg border border-gray-200 px-3 py-2 text-sm font-medium text-gray-700 hover:bg-gray-50 disabled:opacity-60 dark:border-gray-700 dark:text-gray-200 dark:hover:bg-white/5";

/**
 * Remote use: non-loopback bind state, tunnels (cloudflared / tailscale /
 * ngrok) and encrypted config sync. Everything is off by default; the
 * server refuses tunnel and sync actions until a panel password is set.
 */
export function RemoteSettingsSection() {
  const [status, setStatus] = useState<RemoteStatus | undefined>(undefined);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const [busy, setBusy] = useState(false);
  const [passphrase, setPassphrase] = useState("");

  const refresh = () => {
    getRemoteStatus()
      .then(setStatus)
      .catch((err: unknown) => setError(err instanceof Error ? err.message : String(err)));
  };
  useEffect(refresh, []);

  const act = async (run: () => Promise<string>) => {
    setBusy(true);
    setError("");
    setNotice("");
    try {
      setNotice(await run());
      refresh();
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  };

  const onExport = () =>
    act(async () => {
      const { bundle, note } = await exportSyncBundle(passphrase);
      const blob = new Blob([JSON.stringify(bundle, null, 2)], { type: "application/json" });
      const link = document.createElement("a");
      link.href = URL.createObjectURL(blob);
      link.download = "wowrouter-sync.json";
      link.click();
      URL.revokeObjectURL(link.href);
      return `Sync bundle downloaded. ${note}`;
    });

  const onImport = (file: File) =>
    act(async () => {
      const bundle: unknown = JSON.parse(await file.text());
      const report = await importSyncBundle(passphrase, bundle);
      return `Imported: ${JSON.stringify(report)}`;
    });

  return (
    <div className="border-t border-gray-100 pt-4 dark:border-gray-800">
      <p className="text-xs tracking-wide text-gray-500 uppercase">Remote use</p>
      <p className="mt-1 text-sm text-gray-600 dark:text-gray-300">
        Off by default. A tunnel publishes this panel and API to anyone with the URL — keep the panel
        password on, use router API keys for clients, and stop the tunnel when you are done. Tailscale
        serve stays inside your tailnet; cloudflared and ngrok quick tunnels are public.
      </p>
      {status && (
        <p className="mt-2 text-sm text-gray-600 dark:text-gray-300">
          Listening on <span className="font-mono">{status.addr}</span> ({status.bind}) · panel password{" "}
          {status.panelPassword ? "on" : "off"} · {status.routerKeys} router key(s). For a LAN bind, restart
          with <span className="font-mono">-allow-remote --addr 0.0.0.0:8787</span> (password + key required).
        </p>
      )}
      {error && <p className="mt-2 text-sm text-error-500">{error}</p>}
      {notice && <p className="mt-2 text-sm text-gray-700 dark:text-gray-200">{notice}</p>}
      <div className="mt-3 space-y-2">
        {(status?.tunnels ?? []).map((tunnel) => (
          <div
            key={tunnel.provider}
            className="flex flex-wrap items-center gap-2 rounded-lg border border-gray-200 p-3 dark:border-gray-700"
          >
            <span className="text-sm font-medium text-gray-900 dark:text-white">{tunnel.provider}</span>
            <span className="text-sm text-gray-600 dark:text-gray-300">
              {tunnel.installed ? "installed" : "not installed"} · {tunnel.running ? "running" : "stopped"}
              {tunnel.url ? (
                <>
                  {" · "}
                  <a className="text-brand-500 underline" href={tunnel.url} target="_blank" rel="noreferrer">
                    {tunnel.url}
                  </a>
                </>
              ) : null}
              {tunnel.detail && !tunnel.running ? ` · ${tunnel.detail}` : ""}
            </span>
            <span className="ml-auto flex gap-2">
              <button
                type="button"
                className={button}
                disabled={busy || !tunnel.installed || tunnel.running}
                onClick={() =>
                  act(async () => {
                    const started = await startTunnel(tunnel.provider);
                    return started.url
                      ? `${tunnel.provider} tunnel: ${started.url}`
                      : `${tunnel.provider} started, no public URL seen yet. ${started.detail ?? ""}`;
                  })
                }
              >
                Start
              </button>
              <button
                type="button"
                className={ghost}
                disabled={busy || !tunnel.running}
                onClick={() =>
                  act(async () => {
                    await stopTunnel(tunnel.provider);
                    return `${tunnel.provider} tunnel stopped.`;
                  })
                }
              >
                Stop
              </button>
            </span>
          </div>
        ))}
      </div>
      <div className="mt-4 space-y-2">
        <p className="text-sm font-medium text-gray-900 dark:text-white">Config sync</p>
        <p className="text-sm text-gray-600 dark:text-gray-300">
          Export an encrypted bundle (settings, combos, provider on/off and base URLs, skills, bookmarks,
          webhook URLs) and import it on another machine. Provider keys, OAuth tokens, router keys and
          webhook secrets are never included.
        </p>
        <input
          type="password"
          value={passphrase}
          onChange={(event) => setPassphrase(event.target.value)}
          placeholder="Sync passphrase (8+ characters)"
          className={field}
        />
        <div className="flex flex-wrap gap-2">
          <button type="button" className={button} disabled={busy || passphrase.length < 8} onClick={onExport}>
            Export bundle
          </button>
          <label className={`${ghost} cursor-pointer`}>
            Import bundle
            <input
              type="file"
              accept="application/json"
              className="hidden"
              disabled={busy || passphrase.length < 8}
              onChange={(event) => {
                const file = event.target.files?.[0];
                if (file) void onImport(file);
                event.target.value = "";
              }}
            />
          </label>
        </div>
      </div>
    </div>
  );
}
