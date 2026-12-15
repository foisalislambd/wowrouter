import { PanelPageHeader } from "@/components/layout/panel-page-header";
import { DangerButton, EmptyState, ErrorNote, useToast } from "@/components/ui/feedback";
import { keyTabs, PageTabs } from "@/components/ui/page-tabs";
import { createKey, createKeyTemplate, deleteKey, deleteKeyTemplate, listKeys, listKeyTemplates, type CreatedKey, type KeyPolicy, type KeyTemplate, type RouterKey } from "@/lib/api";
import { Check, Copy } from "lucide-react";
import { useEffect, useState, type FormEvent } from "react";

export default function KeysPage() {
  const [keys, setKeys] = useState<RouterKey[]>([]);
  const [name, setName] = useState("");
  const [budget, setBudget] = useState("");
  const [scopes, setScopes] = useState("");
  const [models, setModels] = useState("");
  const [providers, setProviders] = useState("");
  const [rpm, setRpm] = useState("");
  const [tpm, setTpm] = useState("");
  const [expires, setExpires] = useState("");
  const [templates, setTemplates] = useState<KeyTemplate[]>([]);
  const [templateId, setTemplateId] = useState("");
  const [created, setCreated] = useState<CreatedKey | null>(null);
  const [copied, setCopied] = useState(false);
  const [error, setError] = useState("");
  const toast = useToast();

  useEffect(() => {
    listKeys()
      .then((result) => setKeys(result.keys))
      .catch((err: Error) => setError(err.message));
    listKeyTemplates()
      .then((result) => setTemplates(result.templates))
      .catch(() => undefined);
  }, []);

  async function onCreate(event: FormEvent) {
    event.preventDefault();
    setError("");
    try {
      const monthly = budget.trim() === "" ? undefined : Number(budget);
      if (monthly !== undefined && (!Number.isFinite(monthly) || monthly <= 0)) {
        setError("Monthly budget must be greater than zero, or leave it empty.");
        return;
      }
      const list = (value: string) => value.split(",").map((item) => item.trim()).filter(Boolean);
      const policy: Partial<KeyPolicy> = {
        monthlyBudgetUsd: monthly,
        scopes: list(scopes),
        allowedModels: list(models),
        allowedProviders: list(providers),
        rpmLimit: rpm.trim() ? Number(rpm) : undefined,
        tpmLimit: tpm.trim() ? Number(tpm) : undefined,
        expiresAt: expires ? new Date(expires).toISOString() : undefined,
      };
      const next = await createKey(name.trim(), policy, templateId || undefined);
      setCreated(next);
      setName("");
      setBudget("");
      setKeys((current) => [next, ...current]);
      toast("Router key created. Copy it now.");
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not create key");
    }
  }

  async function onDelete(id: string) {
    setError("");
    await deleteKey(id);
    setKeys((current) => current.filter((item) => item.id !== id));
  }

  async function copySecret() {
    if (!created) return;
    await navigator.clipboard.writeText(created.secret);
    setCopied(true);
    window.setTimeout(() => setCopied(false), 1500);
  }

  const limitBadges = (item: RouterKey) => [
    ...(item.scopes ?? []).map((scope) => `scope: ${scope}`),
    ...(item.allowedModels ?? []).map((model) => `model: ${model}`),
    ...(item.allowedProviders ?? []).map((provider) => `provider: ${provider}`),
    ...(item.rpmLimit ? [`${item.rpmLimit} rpm`] : []),
    ...(item.tpmLimit ? [`${item.tpmLimit} tpm`] : []),
    ...(item.expiresAt ? [`expires ${item.expiresAt.slice(0, 10)}`] : []),
  ];

  return (
    <div className="page-stack">
      <PanelPageHeader title="API keys" />
      <PageTabs tabs={keyTabs} />
      <ErrorNote>{error}</ErrorNote>
      {created && (
        <div className="panel-card panel-card-body border-brand-200 bg-brand-50 dark:border-brand-500/30 dark:bg-brand-500/10">
          <p className="text-sm font-medium text-gray-900 dark:text-white">Copy this key now — it won't be shown again.</p>
          <div className="mt-2 flex flex-wrap items-center gap-2">
            <code className="min-w-0 flex-1 rounded-lg bg-white px-3 py-2 font-mono text-xs break-all text-gray-900 dark:bg-gray-900 dark:text-white">
              {created.secret}
            </code>
            <button type="button" onClick={copySecret} className="btn-secondary inline-flex shrink-0 items-center gap-1.5">
              {copied ? <Check className="h-4 w-4" /> : <Copy className="h-4 w-4" />}
              {copied ? "Copied" : "Copy"}
            </button>
          </div>
        </div>
      )}

      <form onSubmit={onCreate} className="panel-card panel-card-body space-y-4">
        <div>
          <h2 className="section-title">Create key</h2>
          <p className="hint mt-1">Limits are optional — leave blank for no cap.</p>
        </div>
        <div className="form-grid grid gap-3 sm:grid-cols-2">
          <label className="label block">
            Name
            <input value={name} onChange={(event) => setName(event.target.value)} placeholder="For example Cursor" className="input mt-1.5 block w-full" />
          </label>
          <label className="label block">
            Monthly USD cap
            <input value={budget} onChange={(event) => setBudget(event.target.value)} inputMode="decimal" placeholder="Optional" className="input mt-1.5 block w-full" />
          </label>
          <label className="label block">
            Scopes
            <input value={scopes} onChange={(event) => setScopes(event.target.value)} placeholder="Comma separated" className="input mt-1.5 block w-full" />
            <span className="hint mt-1 block">chat, embeddings, media, audio, models, files, mcp, batches</span>
          </label>
          <label className="label block">
            Allowed models
            <input value={models} onChange={(event) => setModels(event.target.value)} placeholder="Comma separated" className="input mt-1.5 block w-full" />
            <span className="hint mt-1 block">Wildcards allowed, e.g. openai/*</span>
          </label>
          <label className="label block">
            Allowed providers
            <input value={providers} onChange={(event) => setProviders(event.target.value)} placeholder="Comma separated" className="input mt-1.5 block w-full" />
          </label>
          <label className="label block">
            Expires
            <input type="datetime-local" value={expires} onChange={(event) => setExpires(event.target.value)} title="Expiry date" className="input mt-1.5 block w-full" />
          </label>
          <label className="label block">
            Requests per minute
            <input value={rpm} onChange={(event) => setRpm(event.target.value)} inputMode="numeric" placeholder="Optional" className="input mt-1.5 block w-full" />
          </label>
          <label className="label block">
            Tokens per minute
            <input value={tpm} onChange={(event) => setTpm(event.target.value)} inputMode="numeric" placeholder="Optional" className="input mt-1.5 block w-full" />
          </label>
          <label className="label block">
            Template
            <select value={templateId} onChange={(event) => setTemplateId(event.target.value)} className="select mt-1.5 block w-full">
              <option value="">No template</option>
              {templates.map((template) => (
                <option key={template.id} value={template.id}>{template.name}</option>
              ))}
            </select>
          </label>
        </div>
        <div className="toolbar flex flex-wrap gap-2">
          <button type="submit" className="btn-primary">Create key</button>
          <button type="button" className="btn-secondary" onClick={async () => {
            const list = (value: string) => value.split(",").map((item) => item.trim()).filter(Boolean);
            try {
              const template = await createKeyTemplate(name.trim() || "Template", {
                monthlyBudgetUsd: budget.trim() ? Number(budget) : undefined,
                scopes: list(scopes), allowedModels: list(models), allowedProviders: list(providers),
                rpmLimit: rpm.trim() ? Number(rpm) : undefined, tpmLimit: tpm.trim() ? Number(tpm) : undefined,
                expiresAt: expires ? new Date(expires).toISOString() : undefined,
              });
              setTemplates((current) => [template, ...current]);
              setTemplateId(template.id);
              toast("Key template saved.");
            } catch (err) { setError(err instanceof Error ? err.message : "Could not save template"); }
          }}>Save as template</button>
          {templateId && (
            <button type="button" className="btn-ghost text-error-500" onClick={async () => {
              await deleteKeyTemplate(templateId);
              setTemplates((current) => current.filter((item) => item.id !== templateId));
              setTemplateId("");
            }}>Delete template</button>
          )}
        </div>
      </form>

      {keys.length === 0 ? (
        <EmptyState title="No router keys yet" body="Create one above and use it as the OpenAI API key in your client." />
      ) : (
        <div className="panel-card table-wrap overflow-x-auto">
          <table className="w-full min-w-[680px] text-left text-sm">
            <thead className="border-b border-gray-200 text-xs tracking-wide text-gray-500 uppercase dark:border-gray-800">
              <tr>
                <th className="px-4 py-3 font-medium">Key</th>
                <th className="px-4 py-3 font-medium">This month</th>
                <th className="px-4 py-3 font-medium">Limits</th>
                <th className="px-4 py-3"><span className="sr-only">Actions</span></th>
              </tr>
            </thead>
            <tbody>
              {keys.map((item) => {
                const badges = limitBadges(item);
                return (
                  <tr key={item.id} className="border-b border-gray-100 align-top last:border-0 hover:bg-gray-50 dark:border-gray-800 dark:hover:bg-white/5">
                    <td className="px-4 py-3">
                      <p className="font-medium break-words text-gray-900 dark:text-white">{item.name}</p>
                      <p className="mt-0.5 font-mono text-xs break-all text-gray-500">{item.prefix}</p>
                    </td>
                    <td className="px-4 py-3 whitespace-nowrap">
                      <span className="tabular-nums">${item.monthSpendUsd.toFixed(4)}</span>
                      <span className="badge ml-2">{item.monthlyBudgetUsd ? `cap $${item.monthlyBudgetUsd.toFixed(2)}` : "no cap"}</span>
                    </td>
                    <td className="px-4 py-3">
                      {badges.length ? (
                        <span className="flex max-w-md flex-wrap gap-1">
                          {badges.map((badge) => <span key={badge} className="badge break-all">{badge}</span>)}
                        </span>
                      ) : (
                        <span className="badge">no access limits</span>
                      )}
                    </td>
                    <td className="px-4 py-3 text-right whitespace-nowrap">
                      <DangerButton label="Revoke" title={`Revoke ${item.name}?`} body="Clients using this key stop working. This does not delete the provider key." onConfirm={() => onDelete(item.id)} />
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      )}
    </div>
  );
}
