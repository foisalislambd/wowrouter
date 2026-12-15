import {
  defaultSafety,
  listPlugins,
  saveSafety,
  setPluginEnabled,
  type PluginInfo,
  type SafetySettings,
} from "@/lib/api";
import { useEffect, useState, type ReactNode } from "react";
import { Link } from "react-router-dom";

const field = "input w-full";
const area = "textarea w-full font-mono text-xs";

function Toggle({
  title,
  warning,
  checked,
  onChange,
  children,
}: {
  title: string;
  warning: string;
  checked: boolean;
  onChange: (next: boolean) => void;
  children?: ReactNode;
}) {
  return (
    <div className="rounded-xl border border-gray-200 p-3 dark:border-gray-800">
      <label className="flex items-start gap-2 text-sm font-medium text-gray-900 dark:text-white">
        <input type="checkbox" checked={checked} onChange={(event) => onChange(event.target.checked)} className="mt-0.5 size-4 shrink-0 accent-brand-500" />
        {title}
        <span className={`badge ${checked ? "bg-amber-50 text-amber-700 dark:bg-amber-500/10 dark:text-amber-300" : ""}`}>
          {checked ? "On" : "Off by default"}
        </span>
      </label>
      <p className="hint mt-1 pl-6">{warning}</p>
      {checked && children && <div className="mt-3 space-y-3 pl-6">{children}</div>}
    </div>
  );
}

const lines = (value: string[]) => value.join("\n");
const parseLines = (value: string) => value.split("\n").map((item) => item.trim()).filter(Boolean);

/**
 * Safety-gated features (MITM, capture, service proxy, plugins, shell, radar).
 * All off by default; enabling one is an explicit Settings action. The server
 * additionally requires the panel password when it is on, and binds localhost
 * unless the user changes the bind address here.
 */
export function SafetySettingsSection({ initial }: { initial?: SafetySettings }) {
  const [safety, setSafety] = useState<SafetySettings>(initial ?? defaultSafety);
  const [plugins, setPlugins] = useState<PluginInfo[] | null>(null);
  const [pluginsError, setPluginsError] = useState("");
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const [busy, setBusy] = useState(false);
  const [loaded, setLoaded] = useState(Boolean(initial));

  useEffect(() => {
    if (initial) {
      setSafety({ ...defaultSafety, ...initial });
      setLoaded(true);
    }
  }, [initial]);

  useEffect(() => {
    if (!safety.plugins.enabled) return;
    let cancel = false;
    listPlugins()
      .then((result) => { if (!cancel) { setPlugins(result.plugins); setPluginsError(""); } })
      .catch((err: Error) => { if (!cancel) setPluginsError(err.message); });
    return () => { cancel = true; };
  }, [safety.plugins.enabled, safety.plugins.folder]);

  async function onSave() {
    setBusy(true);
    setError("");
    setNotice("");
    try {
      const saved = await saveSafety(safety);
      if (saved.safety) setSafety({ ...defaultSafety, ...saved.safety });
      setNotice("Safety settings saved.");
    } catch (err) {
      setError(
        `Could not save safety settings: ${err instanceof Error ? err.message : "unknown error"}. These toggles stay off until the save succeeds.`,
      );
    } finally {
      setBusy(false);
    }
  }

  async function togglePlugin(plugin: PluginInfo) {
    setError("");
    try {
      const next = await setPluginEnabled(plugin.id, !plugin.enabled);
      setPlugins((current) => (current ?? []).map((item) => (item.id === next.id ? { ...item, enabled: next.enabled } : item)));
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not update plugin");
    }
  }

  const set = (patch: Partial<SafetySettings>) => setSafety((current) => ({ ...current, ...patch }));

  return (
    <div className="space-y-4">
      <h2 className="section-title">Safety</h2>
      <p className="hint">
        All <strong>off by default</strong>. These can intercept traffic, run local programs, or load third-party code — enable only if you understand them, localhost-bound, panel password on first if reachable elsewhere.
      </p>
      {!loaded && <p className="hint">Server has not reported safety settings yet; showing safe defaults (all off).</p>}
      {error && <p className="mt-2 text-sm text-error-500">{error}</p>}
      {notice && <p className="mt-2 text-sm text-success-600">{notice}</p>}
      <div className="space-y-2">
        <Toggle
          title="MITM / TLS interception proxy"
          warning="Decrypts HTTPS via a local CA to inspect your own clients. Anyone trusting the CA can be read — localhost only, remove CA when done."
          checked={safety.mitm.enabled}
          onChange={(enabled) => set({ mitm: { ...safety.mitm, enabled } })}
        >
          <div className="form-grid">
            <label className="label block">Bind address<input value={safety.mitm.bind} onChange={(event) => set({ mitm: { ...safety.mitm, bind: event.target.value } })} className={`mt-1 ${field}`} /></label>
            <label className="label block">Port<input type="number" min={1} max={65535} value={safety.mitm.port} onChange={(event) => set({ mitm: { ...safety.mitm, port: Number(event.target.value) } })} className={`mt-1 ${field}`} /></label>
          </div>
          {safety.mitm.bind !== "127.0.0.1" && safety.mitm.bind !== "localhost" && (
            <p className="text-sm text-error-500">Warning: this bind address exposes the interception proxy beyond this computer.</p>
          )}
          <details className="text-sm text-gray-600 dark:text-gray-300">
            <summary className="cursor-pointer font-medium text-gray-900 dark:text-white">Install the local CA (after saving)</summary>
            <ol className="mt-1 list-decimal space-y-1 pl-5">
              <li>Download the CA certificate: <a href="/api/safety/mitm/ca" className="font-medium text-brand-600 hover:underline">CA certificate + install instructions (JSON)</a></li>
              <li>macOS: Keychain Access → System → import it → set “Always Trust”. Uninstall: delete “WowRouter Local CA” from Keychain.</li>
              <li>Windows: certmgr.msc → Trusted Root Certification Authorities → import. Uninstall: delete it from the same store.</li>
              <li>Linux: copy to /usr/local/share/ca-certificates/wowrouter-ca.crt and run update-ca-certificates. Uninstall: remove the file and re-run it.</li>
              <li>Point your client at the proxy above, inspect, then turn this off and uninstall the CA.</li>
            </ol>
          </details>
        </Toggle>

        <Toggle
          title="Traffic capture"
          warning="Records requests/responses incl. headers. May contain tokens — treat Activity as secret, clear when done."
          checked={safety.capture.enabled}
          onChange={(enabled) => set({ capture: { enabled } })}
        >
          <p className="text-sm text-gray-600 dark:text-gray-300">
            Captured traffic appears in <Link to="/activity" className="font-medium text-brand-600 hover:underline">Activity</Link>.
          </p>
        </Toggle>

        <Toggle
          title="Embedded service proxy / 1Proxy relay"
          warning="Reverse-proxies only allow-listed hosts; unlisted hosts are refused. Never an open proxy."
          checked={safety.serviceProxy.enabled}
          onChange={(enabled) => set({ serviceProxy: { ...safety.serviceProxy, enabled } })}
        >
          <label className="label block">
            Allowed target hosts (one per line)
            <textarea value={lines(safety.serviceProxy.allowlist)} onChange={(event) => set({ serviceProxy: { ...safety.serviceProxy, allowlist: parseLines(event.target.value) } })} rows={3} placeholder={"127.0.0.1:3000\nlocalhost:11434"} className={`mt-1 ${area}`} />
          </label>
          <p className="text-sm text-gray-600 dark:text-gray-300">
            Open allow-listed services from <Link to="/providers/services" className="font-medium text-brand-600 hover:underline">Providers → Embedded services</Link>.
          </p>
        </Toggle>

        <Toggle
          title="Plugins"
          warning="Runs local-folder plugins with WowRouter's access. Review manifest/permissions; enable one by one."
          checked={safety.plugins.enabled}
          onChange={(enabled) => set({ plugins: { ...safety.plugins, enabled } })}
        >
          <label className="label block">
            Plugin folder (absolute path on this computer)
            <input value={safety.plugins.folder} onChange={(event) => set({ plugins: { ...safety.plugins, folder: event.target.value } })} placeholder="/home/you/wowrouter-plugins" className={`mt-1 ${field}`} />
          </label>
          {pluginsError && <p className="text-sm text-error-500">Could not list plugins: {pluginsError}</p>}
          {plugins && plugins.length === 0 && <p className="text-sm text-gray-500">No plugins found in that folder yet. Save settings, add a plugin folder with a manifest, then reopen this page.</p>}
          {(plugins ?? []).map((plugin) => (
            <div key={plugin.id} className="flex flex-wrap items-start justify-between gap-3 rounded-lg border border-gray-200 px-3 py-2 dark:border-gray-700">
              <div className="min-w-0 text-sm">
                <p className="font-medium text-gray-900 dark:text-white">{plugin.name}{plugin.version ? ` · ${plugin.version}` : ""}</p>
                {plugin.description && <p className="text-gray-600 dark:text-gray-300">{plugin.description}</p>}
                <p className="mt-1 text-xs text-gray-500">Permissions: {plugin.permissions.length ? plugin.permissions.join(", ") : "none declared"}</p>
              </div>
              <button type="button" onClick={() => togglePlugin(plugin)} className={`rounded-full px-3 py-1 text-xs font-medium ${plugin.enabled ? "bg-brand-500 text-white" : "bg-gray-100 text-gray-600 dark:bg-white/10 dark:text-gray-300"}`}>
                {plugin.enabled ? "Enabled" : "Enable"}
              </button>
            </div>
          ))}
        </Toggle>

        <Toggle
          title="Local CLI executors"
          warning="Auggie/Codex/Devin/ZCode spawn an allow-listed binary on chat requests. Panel password required."
          checked={safety.localCli.enabled}
          onChange={(enabled) => set({ localCli: { ...safety.localCli, enabled } })}
        >
          <label className="label block">
            Allowed binaries (one absolute path per line)
            <textarea value={lines(safety.localCli.allowlist)} onChange={(event) => set({ localCli: { ...safety.localCli, allowlist: parseLines(event.target.value) } })} rows={3} placeholder={"/usr/local/bin/codex\n/usr/local/bin/auggie"} className={`mt-1 ${area}`} />
          </label>
        </Toggle>
        <Toggle
          title="Shell launch (CLI / ACP / conductor agents)"
          warning="Starts allow-listed local agents, one-time token per command. Panel password required."
          checked={safety.shell.enabled}
          onChange={(enabled) => set({ shell: { ...safety.shell, enabled } })}
        >
          <label className="label block">
            Allowed binaries (one absolute path per line)
            <textarea value={lines(safety.shell.allowlist)} onChange={(event) => set({ shell: { ...safety.shell, allowlist: parseLines(event.target.value) } })} rows={3} placeholder={"/usr/local/bin/codex\n/usr/local/bin/devin"} className={`mt-1 ${area}`} />
          </label>
        </Toggle>

        <Toggle
          title="Radar / leaderboard / gamification"
          warning="Stats stay on this computer; sharing is a separate opt-in below."
          checked={safety.radar.enabled}
          onChange={(enabled) => set({ radar: { ...safety.radar, enabled, share: enabled ? safety.radar.share : false } })}
        >
          <label className="flex items-start gap-2 text-sm text-gray-700 dark:text-gray-200">
            <input type="checkbox" checked={safety.radar.share} onChange={(event) => set({ radar: { ...safety.radar, share: event.target.checked } })} className="mt-0.5 size-4 shrink-0 accent-brand-500" />
            Share anonymised stats off this machine (separate opt-in; off unless you tick this)
          </label>
        </Toggle>
      </div>
      <button type="button" onClick={onSave} disabled={busy} className="btn-primary">
        Save safety settings
      </button>
    </div>
  );
}
