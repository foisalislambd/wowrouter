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

  return (
    <div>
      <PanelPageHeader title="API keys" />
      <PageTabs tabs={keyTabs} />
      <ErrorNote>{error}</ErrorNote>
      {created && (
        <div className="panel-card mb-4 border-brand-200 bg-brand-50 p-4 dark:border-brand-500/30 dark:bg-brand-500/10">
          <p className="text-sm font-medium text-gray-900 dark:text-white">Copy this key now. It will not be shown again.</p>
          <div className="mt-2 flex flex-wrap items-center gap-2">
            <code className="rounded-lg bg-white px-3 py-2 font-mono text-xs text-gray-900 dark:bg-gray-900 dark:text-white">
              {created.secret}
            </code>
            <button type="button" onClick={copySecret} className="inline-flex items-center gap-1 rounded-lg border border-gray-200 bg-white px-3 py-2 text-sm dark:border-gray-700 dark:bg-gray-900">
              {copied ? <Check className="h-4 w-4" /> : <Copy className="h-4 w-4" />}
              {copied ? "Copied" : "Copy"}
            </button>
          </div>
        </div>
      )}

      <form onSubmit={onCreate} className="panel-card panel-card-body flex flex-col gap-3 sm:flex-row">
        <input
          value={name}
          onChange={(event) => setName(event.target.value)}
          placeholder="Key name, for example Cursor"
          className="h-10 flex-1 rounded-lg border border-gray-200 bg-white px-3 text-sm outline-none focus:border-brand-400 dark:border-gray-700 dark:bg-white/5 dark:text-white"
        />
        <input
          value={budget}
          onChange={(event) => setBudget(event.target.value)}
          inputMode="decimal"
          placeholder="Monthly USD cap, optional"
          className="h-10 w-full rounded-lg border border-gray-200 bg-white px-3 text-sm outline-none focus:border-brand-400 sm:w-56 dark:border-gray-700 dark:bg-white/5 dark:text-white"
        />
        <button type="submit" className="rounded-lg bg-brand-500 px-4 py-2 text-sm font-medium text-white hover:bg-brand-600">
          Create key
        </button>
        <div className="flex w-full flex-wrap gap-3">
          {[
            ["Scopes, comma separated (chat, embeddings, media, audio, models, files, mcp, batches)", scopes, setScopes],
            ["Allowed models, comma separated (openai/* allowed)", models, setModels],
            ["Allowed providers, comma separated", providers, setProviders],
            ["Requests per minute", rpm, setRpm],
            ["Tokens per minute", tpm, setTpm],
          ].map(([placeholder, value, setter]) => (
            <input
              key={placeholder as string}
              value={value as string}
              onChange={(event) => (setter as (v: string) => void)(event.target.value)}
              placeholder={placeholder as string}
              className="h-10 min-w-56 flex-1 rounded-lg border border-gray-200 bg-white px-3 text-sm outline-none focus:border-brand-400 dark:border-gray-700 dark:bg-white/5 dark:text-white"
            />
          ))}
          <input type="datetime-local" value={expires} onChange={(event) => setExpires(event.target.value)} title="Expiry date" className="h-10 rounded-lg border border-gray-200 bg-white px-3 text-sm outline-none dark:border-gray-700 dark:bg-white/5 dark:text-white" />
          <select value={templateId} onChange={(event) => setTemplateId(event.target.value)} className="h-10 rounded-lg border border-gray-200 bg-white px-3 text-sm outline-none dark:border-gray-700 dark:bg-white/5 dark:text-white">
            <option value="">No template</option>
            {templates.map((template) => (
              <option key={template.id} value={template.id}>{template.name}</option>
            ))}
          </select>
          <button type="button" className="h-10 rounded-lg border border-gray-200 px-3 text-sm dark:border-gray-700" onClick={async () => {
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
            <button type="button" className="h-10 rounded-lg border border-gray-200 px-3 text-sm dark:border-gray-700" onClick={async () => {
              await deleteKeyTemplate(templateId);
              setTemplates((current) => current.filter((item) => item.id !== templateId));
              setTemplateId("");
            }}>Delete template</button>
          )}
        </div>
      </form>

      <div className="panel-card mt-4 overflow-hidden">
        {keys.length === 0 ? (
          <EmptyState title="No router keys yet" body="Create a key and paste it as the OpenAI API key in your coding agent. Leave the base URL as the endpoint on Overview." />
        ) : (
          <ul>
            {keys.map((item) => (
              <li key={item.id} className="flex items-center justify-between gap-3 border-b border-gray-100 px-4 py-3 last:border-0 dark:border-gray-800">
                <div>
                  <p className="text-sm font-medium text-gray-900 dark:text-white">{item.name}</p>
                  <p className="font-mono text-xs text-gray-500">{item.prefix}</p>
                  <p className="text-xs text-gray-500">
                    {item.monthlyBudgetUsd
                      ? `$${item.monthSpendUsd.toFixed(4)} of $${item.monthlyBudgetUsd.toFixed(2)} this month`
                      : `$${item.monthSpendUsd.toFixed(4)} this month · no cap`}
                  </p>
                  <p className="text-xs text-gray-500">
                    {[
                      item.scopes?.length ? `scopes: ${item.scopes.join(", ")}` : "",
                      item.allowedModels?.length ? `models: ${item.allowedModels.join(", ")}` : "",
                      item.allowedProviders?.length ? `providers: ${item.allowedProviders.join(", ")}` : "",
                      item.rpmLimit ? `${item.rpmLimit} rpm` : "",
                      item.tpmLimit ? `${item.tpmLimit} tpm` : "",
                      item.expiresAt ? `expires ${item.expiresAt.slice(0, 10)}` : "",
                    ].filter(Boolean).join(" · ") || "no access limits"}
                  </p>
                </div>
                <DangerButton label="Revoke" title={`Revoke ${item.name}?`} body="Clients using this key stop working. This does not delete the provider key." onConfirm={() => onDelete(item.id)} />
              </li>
            ))}
          </ul>
        )}
      </div>
    </div>
  );
}
