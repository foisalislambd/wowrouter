import {
  getGuardrailOverride,
  getGuardrails,
  saveGuardrailOverride,
  saveGuardrails,
  testGuardrails,
  type GuardrailConfig,
  type GuardrailOverride,
} from "@/lib/api";
import { useEffect, useState } from "react";

const field = "input mt-1 w-full";
const area = "textarea mt-1 w-full font-mono text-xs";

type Scope = "global" | "keys" | "combos";

function Check({
  label,
  hint,
  checked,
  onChange,
}: {
  label: string;
  hint: string;
  checked: boolean;
  onChange: (next: boolean) => void;
}) {
  return (
    <label className="flex min-h-10 items-start gap-2 rounded-lg px-2 py-2 text-sm hover:bg-gray-50 dark:hover:bg-white/5">
      <input type="checkbox" checked={checked} onChange={(event) => onChange(event.target.checked)} className="mt-0.5 size-4 shrink-0 accent-brand-500" />
      <span>
        {label}
        <span className="hint block">{hint}</span>
      </span>
    </label>
  );
}

/**
 * Guardrails: PII masking, credential masking, prompt-injection detection.
 * Masking is opt-in; injection defaults to warn-only. Overrides can be saved
 * per router key or per combo; unset fields inherit the global settings.
 * Note: response masking buffers streamed replies until the upstream
 * finishes, so token-by-token streaming pauses while it is on.
 */
export function GuardrailSettingsSection() {
  const [scope, setScope] = useState<Scope>("global");
  const [scopeId, setScopeId] = useState("");
  const [config, setConfig] = useState<GuardrailConfig | null>(null);
  const [patterns, setPatterns] = useState("");
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const [busy, setBusy] = useState(false);
  const [previewText, setPreviewText] = useState("");
  const [preview, setPreview] = useState("");

  async function load(nextScope: Scope, id: string) {
    setError("");
    setNotice("");
    try {
      if (nextScope === "global") {
        const result = await getGuardrails();
        setConfig(result.settings);
        setPatterns((result.settings.customPatterns ?? []).join("\n"));
      } else if (id.trim()) {
        const result = await getGuardrailOverride(nextScope, id.trim());
        setConfig(result.resolved);
        setPatterns((result.resolved.customPatterns ?? []).join("\n"));
        setNotice(result.override ? "Showing the resolved settings (override saved)." : "No override yet; showing inherited settings.");
      }
    } catch (err) {
      setError((err as Error).message);
    }
  }

  useEffect(() => {
    void load("global", "");
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  async function onSave() {
    if (!config) return;
    setBusy(true);
    setError("");
    setNotice("");
    const next: GuardrailConfig = {
      ...config,
      customPatterns: patterns.split("\n").map((line) => line.trim()).filter(Boolean),
    };
    try {
      if (scope === "global") {
        const result = await saveGuardrails(next);
        setConfig(result.settings);
      } else {
        if (!scopeId.trim()) throw new Error(scope === "keys" ? "Enter a router key id first." : "Enter a combo name first.");
        const override: GuardrailOverride = { ...next };
        const result = await saveGuardrailOverride(scope, scopeId.trim(), override);
        setConfig(result.resolved);
      }
      setNotice("Guardrails saved.");
    } catch (err) {
      setError((err as Error).message);
    } finally {
      setBusy(false);
    }
  }

  async function onPreview() {
    setError("");
    try {
      const result = await testGuardrails(previewText);
      setPreview(result.masked);
    } catch (err) {
      setError((err as Error).message);
    }
  }

  if (!config) {
    return (
      <section className="space-y-3">
        <h2 className="section-title">Guardrails</h2>
        <p className="text-sm text-gray-600 dark:text-gray-300">{error || "Loading guardrail settings…"}</p>
      </section>
    );
  }

  const set = (patch: Partial<GuardrailConfig>) => setConfig({ ...config, ...patch });

  return (
    <section className="space-y-4">
      <h2 className="section-title">Guardrails</h2>
      <p className="hint">Mask PII/credentials and flag or block prompt injection. Masking off until enabled; injection warns unless set to block.</p>
      <div className="form-grid">
        <label className="label block">
          Applies to
          <select
            className="select mt-1 w-full"
            value={scope}
            onChange={(event) => {
              const next = event.target.value as Scope;
              setScope(next);
              if (next === "global") void load(next, "");
            }}
          >
            <option value="global">All requests (global)</option>
            <option value="keys">One router key</option>
            <option value="combos">One combo</option>
          </select>
        </label>
        {scope !== "global" && (
          <label className="label block">
            {scope === "keys" ? "Router key id" : "Combo name"}
            <span className="flex gap-2">
              <input className={field} value={scopeId} onChange={(event) => setScopeId(event.target.value)} />
              <button type="button" className="btn-secondary mt-1 shrink-0" onClick={() => void load(scope, scopeId)}>
                Load
              </button>
            </span>
          </label>
        )}
      </div>

      <div className="space-y-3">
        <div className="grid gap-1 sm:grid-cols-2">
        <Check label="Guardrails enabled" hint="Master switch for this scope." checked={config.enabled} onChange={(v) => set({ enabled: v })} />
        <Check label="Mask PII in requests" hint="Emails, cards, SSN, CPF/CNPJ, BR phones redacted before the provider." checked={config.maskPiiRequest} onChange={(v) => set({ maskPiiRequest: v })} />
        <Check label="Mask PII in responses" hint="Buffers streamed replies until the upstream finishes." checked={config.maskPiiResponse} onChange={(v) => set({ maskPiiResponse: v })} />
        <Check label="Mask credentials in requests" hint="API keys, private keys, JWTs, connection strings, labelled secrets." checked={config.maskCredentialsRequest} onChange={(v) => set({ maskCredentialsRequest: v })} />
        <Check label="Mask credentials in responses" hint="Buffers streamed replies until the upstream finishes." checked={config.maskCredentialsResponse} onChange={(v) => set({ maskCredentialsResponse: v })} />
        </div>
        <div className="form-grid">
          <label className="label block">
            Prompt injection
            <select className="select mt-1 w-full" value={config.injectionMode} onChange={(event) => set({ injectionMode: event.target.value as GuardrailConfig["injectionMode"] })}>
              <option value="off">Off</option>
              <option value="warn">Warn (flag header only)</option>
              <option value="log">Log</option>
              <option value="block">Block matching requests</option>
            </select>
          </label>
          <label className="label block">
            Block threshold
            <select className="select mt-1 w-full" value={config.injectionThreshold} onChange={(event) => set({ injectionThreshold: event.target.value as GuardrailConfig["injectionThreshold"] })}>
              <option value="high">High severity only</option>
              <option value="medium">Medium and above</option>
              <option value="low">Low and above</option>
            </select>
          </label>
        </div>
        <label className="label block">
          Custom injection patterns (one regex per line, high severity)
          <textarea className={area} rows={3} value={patterns} onChange={(event) => setPatterns(event.target.value)} />
        </label>
      </div>

      {error && <p className="text-sm text-red-600 dark:text-red-400">{error}</p>}
      {notice && <p className="text-sm text-emerald-600 dark:text-emerald-400">{notice}</p>}
      <button type="button" disabled={busy} onClick={() => void onSave()} className="btn-primary">
        {busy ? "Saving…" : "Save guardrails"}
      </button>

      <div className="space-y-2 rounded-xl border border-gray-200 p-3 dark:border-gray-800">
        <p className="section-title">Preview masking</p>
        <textarea className={area} rows={2} value={previewText} onChange={(event) => setPreviewText(event.target.value)} placeholder="Paste text with an email or API key…" />
        <button type="button" onClick={() => void onPreview()} className="btn-secondary">
          Preview
        </button>
        {preview && <pre className="whitespace-pre-wrap rounded-lg bg-gray-50 p-2 font-mono text-sm dark:bg-white/5">{preview}</pre>}
      </div>
    </section>
  );
}
