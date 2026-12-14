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

const field =
  "h-10 w-full rounded-lg border border-gray-200 bg-white px-3 text-sm outline-none focus:border-brand-400 dark:border-gray-700 dark:bg-white/5 dark:text-white";
const area =
  "w-full rounded-lg border border-gray-200 bg-white px-3 py-2 font-mono text-sm outline-none focus:border-brand-400 dark:border-gray-700 dark:bg-white/5 dark:text-white";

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
    <div className="rounded-lg border border-gray-200 p-3 dark:border-gray-700">
      <label className="flex items-start gap-2 text-sm font-medium text-gray-900 dark:text-white">
        <input type="checkbox" checked={checked} onChange={(event) => onChange(event.target.checked)} className="mt-0.5" />
        {title}
        <span className={`rounded-full px-2 py-0.5 text-[11px] font-medium ${checked ? "bg-amber-50 text-amber-700 dark:bg-amber-500/10 dark:text-amber-300" : "bg-gray-100 text-gray-500 dark:bg-white/10"}`}>
          {checked ? "On" : "Off by default"}
        </span>
      </label>
      <p className="mt-1 pl-6 text-sm text-gray-600 dark:text-gray-300">{warning}</p>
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
      setNotice("Safety settings saved. Anything you turned on is bound to localhost unless you changed the bind address, and needs the panel password when that is on.");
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
    <div className="border-t border-gray-100 pt-4 dark:border-gray-800">
      <p className="text-xs tracking-wide text-gray-500 uppercase">Advanced / safety-gated</p>
      <p className="mt-1 text-sm text-gray-600 dark:text-gray-300">
        Everything here is <strong>off by default</strong>. Turn a feature on only if you understand it: these can intercept
        traffic, run local programs, or load third-party code. They bind to localhost unless you change it, and the panel
        password protects them when it is on — turn that on first if this router is reachable from another machine.
      </p>
      {!loaded && <p className="mt-2 text-sm text-gray-500">Server has not reported safety settings yet; showing the safe defaults (all off).</p>}
      {error && <p className="mt-2 text-sm text-error-500">{error}</p>}
      {notice && <p className="mt-2 text-sm text-success-600">{notice}</p>}
      <div className="mt-3 space-y-3">
        <Toggle
          title="MITM / TLS interception proxy"
          warning="Decrypts HTTPS traffic you route through it with a local CA, so you can inspect your own clients. Anyone who can use this proxy and trusts the CA can be read — keep it on localhost and remove the CA when done."
          checked={safety.mitm.enabled}
          onChange={(enabled) => set({ mitm: { ...safety.mitm, enabled } })}
        >
          <div className="grid gap-3 sm:grid-cols-2">
            <label className="block text-sm">Bind address<input value={safety.mitm.bind} onChange={(event) => set({ mitm: { ...safety.mitm, bind: event.target.value } })} className={`mt-1 ${field}`} /></label>
            <label className="block text-sm">Port<input type="number" min={1} max={65535} value={safety.mitm.port} onChange={(event) => set({ mitm: { ...safety.mitm, port: Number(event.target.value) } })} className={`mt-1 ${field}`} /></label>
          </div>
          {safety.mitm.bind !== "127.0.0.1" && safety.mitm.bind !== "localhost" && (
            <p className="text-sm text-error-500">Warning: this bind address exposes the interception proxy beyond this computer.</p>
          )}
          <div className="text-sm text-gray-600 dark:text-gray-300">
            <p className="font-medium text-gray-900 dark:text-white">Install the local CA (after saving)</p>
            <ol className="mt-1 list-decimal space-y-1 pl-5">
              <li>Download the CA certificate: <a href="/api/safety/mitm/ca" className="font-medium text-brand-600 hover:underline">CA certificate + install instructions (JSON)</a></li>
              <li>macOS: Keychain Access → System → import it → set “Always Trust”. Uninstall: delete “WowRouter Local CA” from Keychain.</li>
              <li>Windows: certmgr.msc → Trusted Root Certification Authorities → import. Uninstall: delete it from the same store.</li>
              <li>Linux: copy to /usr/local/share/ca-certificates/wowrouter-ca.crt and run update-ca-certificates. Uninstall: remove the file and re-run it.</li>
              <li>Point your client at the proxy above, inspect, then turn this off and uninstall the CA.</li>
            </ol>
          </div>
        </Toggle>

        <Toggle
          title="Traffic capture"
          warning="Records proxied requests and responses on this computer, including headers. Captured traffic can contain tokens — treat the Activity log as a secret and clear it when done."
          checked={safety.capture.enabled}
          onChange={(enabled) => set({ capture: { enabled } })}
        >
          <p className="text-sm text-gray-600 dark:text-gray-300">
            Captured traffic appears in <Link to="/activity" className="font-medium text-brand-600 hover:underline">Activity</Link>.
          </p>
        </Toggle>

        <Toggle
          title="Embedded service proxy / 1Proxy relay"
          warning="Reverse-proxies only the target hosts you allow-list below, so local dashboards can be opened from the panel. It is never an open proxy: hosts not listed are refused."
          checked={safety.serviceProxy.enabled}
          onChange={(enabled) => set({ serviceProxy: { ...safety.serviceProxy, enabled } })}
        >
          <label className="block text-sm">
            Allowed target hosts (one per line)
            <textarea value={lines(safety.serviceProxy.allowlist)} onChange={(event) => set({ serviceProxy: { ...safety.serviceProxy, allowlist: parseLines(event.target.value) } })} rows={3} placeholder={"127.0.0.1:3000\nlocalhost:11434"} className={`mt-1 ${area}`} />
          </label>
          <p className="text-sm text-gray-600 dark:text-gray-300">
            Open allow-listed services from <Link to="/providers/services" className="font-medium text-brand-600 hover:underline">Providers → Embedded services</Link>.
          </p>
        </Toggle>

        <Toggle
          title="Plugins"
          warning="Loads plugins only from the local folder you choose. A plugin runs with WowRouter's access, so review each manifest and permissions, and enable plugins one by one."
          checked={safety.plugins.enabled}
          onChange={(enabled) => set({ plugins: { ...safety.plugins, enabled } })}
        >
          <label className="block text-sm">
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
          warning="Auggie, Codex app-server, Devin CLI, and ZCode spawn a binary on a chat request. Off by default. Allow-list each absolute path. A binary on the shell allow-list is also accepted while shell launch is on. A panel password is required before this can be turned on."
          checked={safety.localCli.enabled}
          onChange={(enabled) => set({ localCli: { ...safety.localCli, enabled } })}
        >
          <label className="block text-sm">
            Allowed binaries (one absolute path per line)
            <textarea value={lines(safety.localCli.allowlist)} onChange={(event) => set({ localCli: { ...safety.localCli, allowlist: parseLines(event.target.value) } })} rows={3} placeholder={"/usr/local/bin/codex\n/usr/local/bin/auggie"} className={`mt-1 ${area}`} />
          </label>
        </Toggle>
        <Toggle
          title="Shell launch (CLI / ACP / conductor agents)"
          warning="Lets WowRouter start local agent programs. Only binaries on your allow-list can run, and the server issues a one-time token for the exact command before it runs. A panel password is required before this can be turned on."
          checked={safety.shell.enabled}
          onChange={(enabled) => set({ shell: { ...safety.shell, enabled } })}
        >
          <label className="block text-sm">
            Allowed binaries (one absolute path per line)
            <textarea value={lines(safety.shell.allowlist)} onChange={(event) => set({ shell: { ...safety.shell, allowlist: parseLines(event.target.value) } })} rows={3} placeholder={"/usr/local/bin/codex\n/usr/local/bin/devin"} className={`mt-1 ${area}`} />
          </label>
        </Toggle>

        <Toggle
          title="Radar / leaderboard / gamification"
          warning="Usage stats and rankings stay on this computer by default. Sharing anything off this machine is a separate opt-in below."
          checked={safety.radar.enabled}
          onChange={(enabled) => set({ radar: { ...safety.radar, enabled, share: enabled ? safety.radar.share : false } })}
        >
          <label className="flex items-start gap-2 text-sm text-gray-700 dark:text-gray-200">
            <input type="checkbox" checked={safety.radar.share} onChange={(event) => set({ radar: { ...safety.radar, share: event.target.checked } })} className="mt-0.5" />
            Share anonymised stats off this machine (separate opt-in; off unless you tick this)
          </label>
        </Toggle>
      </div>
      <button type="button" onClick={onSave} disabled={busy} className="mt-3 rounded-lg bg-brand-500 px-3 py-2 text-sm font-medium text-white hover:bg-brand-600 disabled:opacity-60">
        Save safety settings
      </button>
    </div>
  );
}
