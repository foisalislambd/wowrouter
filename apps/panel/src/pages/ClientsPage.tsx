import { PanelPageHeader } from "@/components/layout/panel-page-header";
import { CopyButton } from "@/components/ui/feedback";
import { getClients, listClientTargets, restoreClientConfig, writeClientConfig, type ClientSnippet, type ClientTarget } from "@/lib/api";
import { Check, Copy } from "lucide-react";
import { useEffect, useState } from "react";

export default function ClientsPage() {
  const [baseUrl, setBaseUrl] = useState("");
  const [clients, setClients] = useState<ClientSnippet[]>([]);
  const [copied, setCopied] = useState("");
  const [error, setError] = useState("");
  const [targets, setTargets] = useState<ClientTarget[]>([]);
  const [routerKey, setRouterKey] = useState("");
  const [confirmWrite, setConfirmWrite] = useState(false);
  const [notice, setNotice] = useState("");
  const [targetsLoading, setTargetsLoading] = useState(true);

  useEffect(() => {
    getClients()
      .then((result) => {
        setBaseUrl(result.baseUrl);
        setClients(result.clients);
      })
      .catch((err: Error) => setError(err.message));
    listClientTargets()
      .then((result) => setTargets(result.clients))
      .catch((err: Error) => setError(err.message))
      .finally(() => setTargetsLoading(false));
  }, []);

  async function writeTarget(id: string) {
    setError("");
    setNotice("");
    try {
      const result = await writeClientConfig(id, routerKey.trim(), confirmWrite);
      setNotice(`Wrote ${result.path}${result.backup ? `. Backup: ${result.backup}` : ""}`);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not write the config");
    }
  }

  async function restoreTarget(id: string) {
    setError("");
    setNotice("");
    if (!window.confirm("Restore the newest backup over the current config?")) return;
    try {
      const result = await restoreClientConfig(id, true);
      setNotice(`Restored ${result.path} from ${result.backup}`);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not restore the config");
    }
  }

  async function copy(id: string, text: string) {
    await navigator.clipboard.writeText(text);
    setCopied(id);
    window.setTimeout(() => setCopied(""), 1500);
  }

  return (
    <div className="page-stack">
      <PanelPageHeader
        title="Clients"
        actions={baseUrl ? <CopyButton text={baseUrl} label="Copy base URL" /> : undefined}
      />
      {error && <p className="text-sm text-error-500" role="alert">{error}</p>}
      {notice && <p className="text-sm text-success-600" role="status">{notice}</p>}
      <section className="panel-card panel-card-body space-y-3">
        <h2 className="section-title">Write a config on this computer</h2>
        <p className="hint">Backs up first; refuses invalid JSON/TOML. Confirm below to write.</p>
        <label className="label" htmlFor="client-router-key">Router key</label>
        <input
          id="client-router-key"
          value={routerKey}
          onChange={(event) => setRouterKey(event.target.value)}
          placeholder="Router key, sk-airoute-…"
          className="input font-mono"
        />
        <label className="flex min-h-10 cursor-pointer items-center gap-2 text-sm text-gray-800 dark:text-gray-100">
          <input type="checkbox" checked={confirmWrite} onChange={(event) => setConfirmWrite(event.target.checked)} />
          I confirm this may overwrite the client config
        </label>
        <div className="grid gap-3">
          {targetsLoading ? (
            <p className="empty-state" role="status">Loading client configs…</p>
          ) : targets.length === 0 ? (
            <p className="empty-state">No writable client configs found.</p>
          ) : null}
          {targets.map((target) => (
            <div key={target.id} className="rounded-xl border border-gray-100 p-3 transition hover:border-gray-200 dark:border-gray-800 dark:hover:border-gray-700">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div>
                  <p className="text-sm font-medium text-gray-900 dark:text-white">{target.name}</p>
                  <p className="font-mono text-xs break-all text-gray-500">{target.path}</p>
                </div>
                <div className="flex gap-2">
                  <button type="button" onClick={() => writeTarget(target.id)} className="btn-primary">
                    Write
                  </button>
                  <button type="button" onClick={() => restoreTarget(target.id)} className="btn-secondary">
                    Restore
                  </button>
                </div>
              </div>
              <p className="hint mt-2">{target.summary}</p>
            </div>
          ))}
        </div>
      </section>
      <h2 className="section-title">Config snippets</h2>
      <div className="grid gap-4">
        {clients.length === 0 && !error && (
          <div className="panel-card"><p className="empty-state">Loading clients…</p></div>
        )}
        {clients.map((client) => (
          <section key={client.id} className="panel-card panel-card-body">
            <div className="flex flex-wrap items-start justify-between gap-3">
              <div>
                <h3 className="section-title">{client.name}</h3>
                <p className="hint mt-1 max-w-2xl">{client.summary}</p>
              </div>
              <button
                type="button"
                onClick={() => copy(client.id, client.config)}
                className="btn-secondary"
              >
                {copied === client.id ? <Check className="h-4 w-4" /> : <Copy className="h-4 w-4" />}
                {copied === client.id ? "Copied" : "Copy"}
              </button>
            </div>
            <pre className="mt-3 max-h-72 overflow-auto rounded-lg bg-gray-50 p-3 font-mono text-xs leading-5 break-all whitespace-pre-wrap text-gray-800 sm:break-normal sm:whitespace-pre dark:bg-white/5 dark:text-gray-100">{client.config}</pre>
          </section>
        ))}
      </div>
    </div>
  );
}
