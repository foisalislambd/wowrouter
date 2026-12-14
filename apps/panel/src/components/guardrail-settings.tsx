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

const field =
  "h-10 w-full rounded-lg border border-gray-200 bg-white px-3 text-sm outline-none focus:border-brand-400 dark:border-gray-700 dark:bg-white/5 dark:text-white";
const area =
  "w-full rounded-lg border border-gray-200 bg-white px-3 py-2 font-mono text-sm outline-none focus:border-brand-400 dark:border-gray-700 dark:bg-white/5 dark:text-white";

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
    <label className="flex items-start gap-2 text-sm text-gray-900 dark:text-white">
      <input type="checkbox" checked={checked} onChange={(event) => onChange(event.target.checked)} className="mt-0.5" />
      <span>
        {label}
        <span className="block text-gray-600 dark:text-gray-300">{hint}</span>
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
        <h2 className="text-base font-semibold text-gray-900 dark:text-white">Guardrails</h2>
        <p className="text-sm text-gray-600 dark:text-gray-300">{error || "Loading guardrail settings…"}</p>
      </section>
    );
  }

  const set = (patch: Partial<GuardrailConfig>) => setConfig({ ...config, ...patch });

  return (
    <section className="space-y-3">
      <h2 className="text-base font-semibold text-gray-900 dark:text-white">Guardrails</h2>
      <p className="text-sm text-gray-600 dark:text-gray-300">
        Mask PII and credentials in requests and responses, and flag or block prompt injection.
        Masking is off until you turn it on; injection detection only warns unless you choose block.
      </p>
      <div className="grid gap-3 sm:grid-cols-2">
        <label className="text-sm text-gray-900 dark:text-white">
          Applies to
          <select
            className={field}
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
          <label className="text-sm text-gray-900 dark:text-white">
            {scope === "keys" ? "Router key id" : "Combo name"}
            <span className="flex gap-2">
              <input className={field} value={scopeId} onChange={(event) => setScopeId(event.target.value)} />
              <button type="button" className="shrink-0 rounded-lg border border-gray-200 px-3 text-sm dark:border-gray-700" onClick={() => void load(scope, scopeId)}>
                Load
              </button>
            </span>
          </label>
        )}
      </div>

      <div className="space-y-3 rounded-lg border border-gray-200 p-3 dark:border-gray-700">
        <Check label="Guardrails enabled" hint="Master switch for this scope." checked={config.enabled} onChange={(v) => set({ enabled: v })} />
        <Check label="Mask PII in requests" hint="Emails, cards (Luhn-checked), SSN, CPF/CNPJ, BR phones are redacted before the provider sees them." checked={config.maskPiiRequest} onChange={(v) => set({ maskPiiRequest: v })} />
        <Check label="Mask PII in responses" hint="Buffers streamed replies until the upstream finishes." checked={config.maskPiiResponse} onChange={(v) => set({ maskPiiResponse: v })} />
        <Check label="Mask credentials in requests" hint="Known API-key shapes, private keys, JWTs, connection strings, labelled secrets." checked={config.maskCredentialsRequest} onChange={(v) => set({ maskCredentialsRequest: v })} />
        <Check label="Mask credentials in responses" hint="Buffers streamed replies until the upstream finishes." checked={config.maskCredentialsResponse} onChange={(v) => set({ maskCredentialsResponse: v })} />
        <div className="grid gap-3 sm:grid-cols-2">
          <label className="text-sm text-gray-900 dark:text-white">
            Prompt injection
            <select className={field} value={config.injectionMode} onChange={(event) => set({ injectionMode: event.target.value as GuardrailConfig["injectionMode"] })}>
              <option value="off">Off</option>
              <option value="warn">Warn (flag header only)</option>
              <option value="log">Log</option>
              <option value="block">Block matching requests</option>
            </select>
          </label>
          <label className="text-sm text-gray-900 dark:text-white">
            Block threshold
            <select className={field} value={config.injectionThreshold} onChange={(event) => set({ injectionThreshold: event.target.value as GuardrailConfig["injectionThreshold"] })}>
              <option value="high">High severity only</option>
              <option value="medium">Medium and above</option>
              <option value="low">Low and above</option>
            </select>
          </label>
        </div>
        <label className="block text-sm text-gray-900 dark:text-white">
          Custom injection patterns (one regex per line, high severity)
          <textarea className={area} rows={3} value={patterns} onChange={(event) => setPatterns(event.target.value)} />
        </label>
      </div>

      {error && <p className="text-sm text-red-600 dark:text-red-400">{error}</p>}
      {notice && <p className="text-sm text-emerald-600 dark:text-emerald-400">{notice}</p>}
      <button type="button" disabled={busy} onClick={() => void onSave()} className="rounded-lg bg-brand-500 px-4 py-2 text-sm font-medium text-white disabled:opacity-50">
        {busy ? "Saving…" : "Save guardrails"}
      </button>

      <div className="space-y-2 rounded-lg border border-gray-200 p-3 dark:border-gray-700">
        <p className="text-sm font-medium text-gray-900 dark:text-white">Preview masking</p>
        <textarea className={area} rows={2} value={previewText} onChange={(event) => setPreviewText(event.target.value)} placeholder="Paste text with an email or API key…" />
        <button type="button" onClick={() => void onPreview()} className="rounded-lg border border-gray-200 px-3 py-1.5 text-sm dark:border-gray-700">
          Preview
        </button>
        {preview && <pre className="whitespace-pre-wrap rounded-lg bg-gray-50 p-2 font-mono text-sm dark:bg-white/5">{preview}</pre>}
      </div>
    </section>
  );
}
