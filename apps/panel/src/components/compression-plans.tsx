import { DangerButton, ErrorNote, LoadingBlock, useToast } from "@/components/ui/feedback";
import {
  deleteCompressionPlan,
  evalCompression,
  listCompressionPlans,
  previewCompressionPlan,
  saveCompressionPlan,
  type CompressionEvalReport,
  type CompressionPlan,
  type CompressionPlanPreview,
  type CompressionPlansResponse,
} from "@/lib/api";
import { useEffect, useState, type FormEvent } from "react";

const field =
  "mt-1 h-10 w-full rounded-lg border border-gray-200 bg-white px-3 text-sm outline-none focus:border-brand-400 dark:border-gray-700 dark:bg-white/5 dark:text-white";
const area =
  "mt-1 w-full rounded-lg border border-gray-200 bg-white px-3 py-2 font-mono text-xs outline-none focus:border-brand-400 dark:border-gray-700 dark:bg-white/5 dark:text-white";
const button = "rounded-lg bg-brand-500 px-4 py-2 text-sm font-medium text-white hover:bg-brand-600 disabled:opacity-60";
const ghost =
  "rounded-lg border border-gray-200 px-3 py-2 text-sm font-medium text-gray-700 hover:bg-gray-50 disabled:opacity-60 dark:border-gray-700 dark:text-gray-200 dark:hover:bg-white/5";
const label = "block text-sm text-gray-700 dark:text-gray-200";

/** Plan input is the compact string form, or a JSON plan object. */
function parsePlan(text: string): CompressionPlan | string {
  const trimmed = text.trim();
  if (!trimmed) throw new Error('Enter a plan, for example "dedup>light" or a JSON plan object.');
  if (trimmed.startsWith("{")) return JSON.parse(trimmed) as CompressionPlan;
  return trimmed;
}

function planSummary(plan: CompressionPlan) {
  const steps = (plan.steps ?? []).map((step) => (step.rate ? `${step.mode}:${step.rate}` : step.mode)).join(" > ") || "no steps";
  const parts = [steps];
  if (plan.minFidelity) parts.push(`min fidelity ${plan.minFidelity}`);
  if (plan.maxRisk) parts.push(`max risk ${plan.maxRisk}`);
  if (plan.cacheAware) parts.push("cache-aware");
  if (plan.ccr) parts.push("CCR");
  if (plan.budget?.maxTokens) parts.push(`budget ${plan.budget.maxTokens} tokens`);
  if (plan.budget?.targetRatio) parts.push(`target ratio ${plan.budget.targetRatio}`);
  return parts.join(" · ");
}

function percent(value: number) {
  return `${Math.round(value * 1000) / 10}%`;
}

/**
 * Stacked compression plans per combo (plus a global default), plan
 * preview with the fidelity/risk gate verdict, and the eval harness.
 */
export function CompressionPlansSection() {
  const toast = useToast();
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState("");
  const [plans, setPlans] = useState<CompressionPlansResponse | null>(null);
  const [combo, setCombo] = useState("");
  const [planText, setPlanText] = useState("dedup>light");
  const [previewText, setPreviewText] = useState("please just tell the answer\nplease just tell the answer");
  const [mustKeep, setMustKeep] = useState("");
  const [preview, setPreview] = useState<CompressionPlanPreview | null>(null);
  const [evalReport, setEvalReport] = useState<CompressionEvalReport | null>(null);

  useEffect(() => {
    let cancel = false;
    listCompressionPlans()
      .then((result) => {
        if (!cancel) setPlans(result);
      })
      .catch((err: Error) => {
        if (!cancel) setError(err.message);
      })
      .finally(() => {
        if (!cancel) setLoading(false);
      });
    return () => {
      cancel = true;
    };
  }, []);

  async function run(key: string, action: () => Promise<void>, done?: string) {
    setBusy(key);
    setError("");
    try {
      await action();
      if (done) toast(done);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Compression request failed");
    } finally {
      setBusy("");
    }
  }

  function onSave(event: FormEvent) {
    event.preventDefault();
    void run("save", async () => {
      const saved = await saveCompressionPlan(combo.trim() || "default", parsePlan(planText));
      setPlans(saved);
    }, "Compression plan saved");
  }

  function editPlan(name: string, plan: CompressionPlan) {
    setCombo(name === "default" ? "" : name);
    setPlanText(JSON.stringify(plan, null, 2));
  }

  function planRow(name: string, plan: CompressionPlan) {
    return (
      <li key={name} className="flex flex-wrap items-start justify-between gap-3 py-3">
        <div>
          <p className="text-sm font-medium text-gray-900 dark:text-white">
            {name === "default" ? "Default (all combos)" : name}
          </p>
          <p className="mt-1 font-mono text-xs text-gray-500">{planSummary(plan)}</p>
        </div>
        <div className="flex items-center gap-3">
          <button type="button" className="text-sm text-brand-600" onClick={() => editPlan(name, plan)}>Edit</button>
          <DangerButton
            label="Delete"
            title={`Delete the ${name === "default" ? "default" : name} compression plan?`}
            body="Requests fall back to the global compression mode from Settings."
            onConfirm={async () => {
              const saved = await deleteCompressionPlan(name);
              setPlans(saved);
            }}
          />
        </div>
      </li>
    );
  }

  if (loading) return <LoadingBlock label="Loading compression plans…" />;

  const comboPlans = Object.entries(plans?.combos ?? {});

  return (
    <section className="panel-card panel-card-body mt-4 space-y-3">
      <h2 className="text-sm font-semibold text-gray-900 dark:text-white">Compression plans</h2>
      <p className="text-sm text-gray-600 dark:text-gray-300">
        A stacked pipeline per combo, or one default for all combos. Steps run in order; a plan can carry
        fidelity/risk gates that keep the original text when compression looks destructive.
        {plans?.modes?.length ? <> Modes: <span className="font-mono text-xs">{plans.modes.join(", ")}</span>.</> : null}
      </p>
      <ErrorNote>{error}</ErrorNote>

      {!plans?.default && comboPlans.length === 0 ? (
        <p className="text-sm text-gray-500">No plans yet. Save a default plan below, for example dedup&gt;light. The global mode in Settings still applies until a plan exists.</p>
      ) : (
        <ul className="divide-y divide-gray-100 dark:divide-gray-800">
          {plans?.default ? planRow("default", plans.default) : null}
          {comboPlans.map(([name, plan]) => planRow(name, plan))}
        </ul>
      )}

      <form onSubmit={onSave} className="space-y-3 border-t border-gray-100 pt-3 dark:border-gray-800">
        <label className={label}>
          Combo name (blank = default for all combos)
          <input value={combo} onChange={(event) => setCombo(event.target.value)} placeholder="Daily" className={field} />
        </label>
        <label className={label}>
          Plan (compact string or JSON object)
          <textarea
            value={planText}
            onChange={(event) => setPlanText(event.target.value)}
            rows={3}
            placeholder={'dedup>light>llmlingua:0.5  —  or  {"steps":[{"mode":"dedup"}],"minFidelity":0.8,"maxRisk":0.3,"cacheAware":true}'}
            className={area}
          />
          <span className="mt-1 block text-xs text-gray-500">
            JSON fields: steps (mode, rate for llmlingua), minFidelity, maxRisk, cacheAware, ccr, ccrMinBytes,
            ccrTtlSeconds, budget (maxTokens, targetRatio). At most 8 steps.
          </span>
        </label>
        <div className="flex flex-wrap gap-2">
          <button type="submit" disabled={busy === "save" || !planText.trim()} className={button}>Save plan</button>
          <button
            type="button" className={ghost} disabled={busy === "preview" || !previewText}
            onClick={() => void run("preview", async () => {
              setPreview(await previewCompressionPlan({ text: previewText, plan: parsePlan(planText) }));
            })}
          >
            Preview plan
          </button>
          <button
            type="button" className={ghost} disabled={busy === "eval"}
            onClick={() => void run("eval", async () => {
              setEvalReport(await evalCompression());
            })}
          >
            Run built-in eval
          </button>
          <button
            type="button" className={ghost} disabled={busy === "eval-case" || !previewText}
            onClick={() => void run("eval-case", async () => {
              setEvalReport(await evalCompression([{
                name: combo.trim() || "panel case",
                text: previewText,
                plan: parsePlan(planText),
                mustKeep: mustKeep.split(",").map((item) => item.trim()).filter(Boolean),
              }]));
            })}
          >
            Eval this text + plan
          </button>
        </div>
        <label className={label}>
          Preview / eval text
          <textarea value={previewText} onChange={(event) => setPreviewText(event.target.value)} rows={4} className={area} />
        </label>
        <label className={label}>
          Must keep (comma-separated, for eval)
          <input value={mustKeep} onChange={(event) => setMustKeep(event.target.value)} placeholder="answer, deadline" className={field} />
        </label>
      </form>

      {preview && (
        <div className="space-y-2 border-t border-gray-100 pt-3 text-sm dark:border-gray-800">
          <p className="text-gray-600 dark:text-gray-300">
            {preview.before} → {preview.after} bytes · ratio {percent(preview.report.ratio)} · fidelity {percent(preview.report.fidelity)} ·
            risk {percent(preview.report.risk)} · gate {preview.report.gatePassed ? "passed" : `rejected${preview.report.gateReason ? ` (${preview.report.gateReason})` : ""}`}
            {preview.report.cacheSkipped ? " · cache prefix protected" : ""}
          </p>
          {preview.report.steps.length > 0 && (
            <ul className="space-y-1 font-mono text-xs text-gray-500">
              {preview.report.steps.map((step, index) => (
                <li key={`${step.mode}-${index}`}>
                  {step.mode}{step.rate ? `:${step.rate}` : ""}: {step.before} → {step.after} bytes
                  {step.skipped ? " (skipped)" : ""}{step.warning ? ` — ${step.warning}` : ""}
                </li>
              ))}
            </ul>
          )}
          {(preview.report.warnings ?? []).map((warning, index) => (
            <p key={`${warning}-${index}`} className="text-xs text-gray-500">{warning}</p>
          ))}
          <pre className="whitespace-pre-wrap rounded-lg border border-gray-200 px-3 py-2 text-sm dark:border-gray-700">{preview.text}</pre>
          {!preview.report.gatePassed && preview.attemptedText !== preview.text && (
            <>
              <p className="text-xs text-gray-500">Attempted compression (rejected by the gate, original kept above):</p>
              <pre className="whitespace-pre-wrap rounded-lg border border-gray-200 px-3 py-2 text-sm text-gray-500 dark:border-gray-700">{preview.attemptedText}</pre>
            </>
          )}
        </div>
      )}

      {evalReport && (
        <div className="space-y-2 border-t border-gray-100 pt-3 text-sm dark:border-gray-800">
          <p className="text-gray-600 dark:text-gray-300">
            Eval: {evalReport.passed}/{evalReport.total} passed · avg ratio {percent(evalReport.avgRatio)} ·
            avg fidelity {percent(evalReport.avgFidelity)} · max risk {percent(evalReport.maxRisk)}
          </p>
          <ul className="space-y-1">
            {evalReport.cases.map((item) => (
              <li key={item.name} className="text-gray-600 dark:text-gray-300">
                <span className={item.pass ? "text-success-600" : "text-error-500"}>{item.pass ? "Pass" : "Fail"}</span>{" "}
                {item.name}: {item.before} → {item.after} bytes · fidelity {percent(item.fidelity)} · risk {percent(item.risk)}
                {item.gateRejected ? " · gate rejected" : ""}
                {item.reasons?.length ? ` · ${item.reasons.join("; ")}` : ""}
              </li>
            ))}
          </ul>
        </div>
      )}
    </section>
  );
}
