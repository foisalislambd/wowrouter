import { PanelPageHeader } from "@/components/layout/panel-page-header";
import { DangerButton, EmptyState, useToast } from "@/components/ui/feedback";
import { PageTabs, routeTabs } from "@/components/ui/page-tabs";
import { ModelPicker } from "@/components/model-picker";
import { deleteFallback, listActiveModels, listFallbacks, saveFallback, type FallbackChain, type Model, type RoutingRule, type StrategyConfig } from "@/lib/api";
import { useEffect, useMemo, useState, type FormEvent } from "react";

const multiModel = new Set(["fusion", "pipeline", "jev", "judge"]);

const strategies = [
  { id: "fusion", label: "Fusion — merge answers", detail: "All models answer in parallel; a synthesizer merges them. One call per model, plus the synthesizer." },
  { id: "pipeline", label: "Pipeline — chain steps", detail: "Steps run in order, each fed the previous output via its prompt template. A step can be another combo." },
  { id: "jev", label: "Jev — System One chooser", detail: "TypeSafe System One picks which listed models may run (max four, winner first). Unsure or unconfigured: full list order." },
  { id: "judge", label: "Judge — score every answer", detail: "All models answer in parallel; a judge scores them and the best wins. Scores log to Activity." },
  { id: "priority", label: "Priority", detail: "Try the list from the top. The next model runs only if the earlier one fails." },
  { id: "round-robin", label: "Round robin", detail: "Start at the next model on each call, then continue down the list if that one fails." },
  { id: "weighted", label: "Weighted", detail: "Start on a model more often when its weight is higher, then fall through the rest." },
  { id: "cost", label: "Cheapest", detail: "Try the lowest catalog price first." },
  { id: "least-used", label: "Least used", detail: "Start with the model that has the fewest logged calls." },
  { id: "fill-first", label: "Fill first", detail: "Skip models that are cooling down or out of requests, then keep the saved order." },
  { id: "headroom", label: "Headroom", detail: "Prefer the model with the largest share of its limit left. Unknown limits stay in the saved order." },
  { id: "reset-window", label: "Reset window", detail: "Prefer the model whose limit resets sooner." },
  { id: "quota-weighted", label: "Quota weighted", detail: "Start more often on models that have more requests left." },
  { id: "quota-share", label: "Quota share", detail: "Spread calls across models. A model that already used its local share waits behind the others." },
  { id: "p2c", label: "Power of two", detail: "Look at two models and start with the one that has been faster, or less used when latency is unknown." },
  { id: "random", label: "Random", detail: "Start at a random model, then continue down the list." },
  { id: "strict-random", label: "Strict random", detail: "Shuffle the list for this call." },
  { id: "cost-optimized", label: "Cost optimized", detail: "Try the lowest catalog price first." },
  { id: "reset-aware", label: "Reset aware", detail: "Prefer the model whose limit resets sooner." },
  { id: "expiry-first", label: "Expiry first", detail: "Prefer the model whose cooldown or reset is soonest." },
  { id: "context-optimized", label: "Context", detail: "Prefer the longest context window." },
  { id: "context-relay", label: "Context relay", detail: "Keep the saved order. A failed step receives the same request as the step before it." },
  { id: "cache-optimized", label: "Cache", detail: "Prefer models that have been answering quickly, which keeps a stable prefix warm." },
  { id: "lkgp", label: "Last known good", detail: "Prefer models with fewer recent errors." },
  { id: "latency", label: "Latency", detail: "Prefer the lowest recent latency. Models with no samples wait." },
  { id: "rules", label: "Rules", detail: "First matching rule wins; no match uses balanced ranking. Set the rules JSON below." },
  { id: "eco", label: "Eco", detail: "Lower price and carbon proxy; reasoning is penalized for simple requests." },
  { id: "sla-aware", label: "SLA aware", detail: "In-budget, low-error models first. Set the budget below." },
  { id: "nadir", label: "Nadir", detail: "Balanced ranking over cost, speed, errors, and context." },
  { id: "decision", label: "Decision", detail: "Weighted decision matrix over cost, latency, reliability, context, and reasoning capability." },
];

const autos = [
  ["auto", "Balanced price, speed, errors, context."],
  ["auto/coding", "Reasoning models, long context."],
  ["auto/fast", "Fastest recent answers."],
  ["auto/cheap", "Lowest catalog price."],
  ["auto/rules", "Routing rules from Settings & pools; first match wins."],
  ["auto/eco", "Lower price and carbon proxy."],
  ["auto/sla-aware", "Inside the latency budget (default 2000 ms), few errors."],
  ["auto/nadir", "Balanced cost, latency, errors, context."],
  ["auto/decision", "Weighted cost, latency, reliability, context, reasoning."],
];

export default function FallbackPage() {
  const [chains, setChains] = useState<FallbackChain[]>([]);
  const [models, setModels] = useState<Model[]>([]);
  const [name, setName] = useState("");
  const [strategy, setStrategy] = useState("priority");
  const [picked, setPicked] = useState<string[]>([]);
  const [weights, setWeights] = useState<Record<string, number>>({});
  const [synthesizer, setSynthesizer] = useState("");
  const [judge, setJudge] = useState("");
  const [templates, setTemplates] = useState<Record<string, string>>({});
  const [timeoutSec, setTimeoutSec] = useState(120);
  const [rulesText, setRulesText] = useState("");
  const [slaBudgetMs, setSlaBudgetMs] = useState(0);
  const [accountPool, setAccountPool] = useState("");
  const [maxParallel, setMaxParallel] = useState(4);
  const [query, setQuery] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const toast = useToast();

  useEffect(() => {
    listFallbacks()
      .then((result) => setChains(result.fallbacks))
      .catch((err: Error) => setError(err.message));
    listActiveModels()
      .then((result) =>
        setModels(result.models.filter((item) => (item.kind === "" || item.kind === "chat") && !item.id.startsWith("fallback/") && !item.id.startsWith("auto"))),
      )
      .catch((err: Error) => setError(err.message));
  }, []);

  const matches = useMemo(() => {
    const needle = query.trim().toLowerCase();
    return models
      .filter((item) => !picked.includes(item.id))
      .filter((item) => !needle || `${item.displayName} ${item.id}`.toLowerCase().includes(needle))
      .slice(0, 12);
  }, [models, picked, query]);

  const selected = strategies.find((item) => item.id === strategy) ?? strategies[0];

  async function onSave(event: FormEvent) {
    event.preventDefault();
    setBusy(true);
    setError("");
    try {
      let rules: RoutingRule[] | undefined;
      if (strategy === "rules" && rulesText.trim()) {
        const parsed: unknown = JSON.parse(rulesText);
        if (!Array.isArray(parsed)) throw new Error('Rules must be a JSON array, for example [{"when":{"queryContains":"code"},"prefer":"reasoning"}].');
        rules = parsed as RoutingRule[];
      }
      const config: StrategyConfig = {
        ...(multiModel.has(strategy)
          ? {
              ...(strategy === "fusion" ? { synthesizerModel: synthesizer } : {}),
              ...(strategy === "judge" ? { judgeModel: judge } : {}),
              ...(strategy === "pipeline" ? { stepTemplates: picked.map((id) => templates[id] ?? "") } : {}),
              timeoutMs: Math.max(1, timeoutSec) * 1000,
              maxParallel: Math.max(1, maxParallel),
            }
          : {}),
        ...(rules ? { rules } : {}),
        ...(strategy === "sla-aware" && slaBudgetMs > 0 ? { slaBudgetMs } : {}),
        ...(accountPool.trim() ? { accountPool: accountPool.trim() } : {}),
      };
      const saved = await saveFallback(
        name.trim(),
        picked,
        strategy,
        picked.map((id) => weights[id] || 1),
        Object.keys(config).length ? config : undefined,
      );
      setChains((current) => [saved, ...current.filter((item) => item.id !== saved.id)]);
      setName("");
      setPicked([]);
      setWeights({});
      setSynthesizer("");
      setJudge("");
      setRulesText("");
      setSlaBudgetMs(0);
      setAccountPool("");
      setTemplates({});
      setQuery("");
      toast("Combo saved");
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not save combo");
    } finally {
      setBusy(false);
    }
  }

  async function onDelete(id: string) {
    setError("");
    await deleteFallback(id);
    setChains((current) => current.filter((item) => item.id !== id));
  }

  async function onDuplicate(chain: FallbackChain) {
    const saved = await saveFallback(`${chain.name} copy`, chain.models, chain.strategy, chain.weights?.length ? chain.weights : chain.models.map(() => 1), chain.config);
    setChains((current) => [saved, ...current]);
    toast("Combo duplicated");
  }

  return (
    <div className="page-stack">
      <PanelPageHeader title="Routing" />
      <PageTabs tabs={routeTabs} />
      {error && <p className="text-sm text-error-500" role="alert">{error}</p>}

      <section className="panel-card panel-card-body">
        <h2 className="section-title">Auto</h2>
        <p className="hint mt-1" title="WowRouter ranks chat models that are turned on, with a saved key, and tries up to four.">
          No setup — use one of these as the model id.
        </p>
        <ul className="mt-3 grid gap-2 sm:grid-cols-2 lg:grid-cols-3">
          {autos.map(([id, detail]) => (
            <li key={id} className="min-w-0 rounded-lg border border-gray-100 px-3 py-2.5 dark:border-gray-800">
              <span className="font-mono text-xs break-all text-brand-500">{id}</span>
              <span className="hint mt-1 block">{detail}</span>
            </li>
          ))}
        </ul>
      </section>

      <form onSubmit={onSave} className="panel-card panel-card-body space-y-4">
        <div>
          <h2 className="section-title">Combo</h2>
          <p className="hint mt-1" title="Fallback strategies try models in order until one answers. Fusion, pipeline, jev, and judge run several models per request; every sub-call is logged in Activity under the parent request, and quota, lockout, and budget rules still apply.">
            A named model list, called as <span className="font-mono">fallback/name</span>.
          </p>
        </div>
        <div className="form-grid grid gap-3 sm:grid-cols-2">
          <label className="label block">
            Name
            <input
              value={name}
              onChange={(event) => setName(event.target.value)}
              placeholder="For example Daily"
              className="input mt-1.5 block w-full"
            />
          </label>
          <label className="label block">
            Strategy
            <select
              value={strategy}
              onChange={(event) => setStrategy(event.target.value)}
              className="select mt-1.5 block w-full"
            >
              <optgroup label="Multi-model">
                {strategies.filter((item) => multiModel.has(item.id)).map((item) => (
                  <option key={item.id} value={item.id}>{item.label}</option>
                ))}
              </optgroup>
              <optgroup label="Fallback order">
                {strategies.filter((item) => !multiModel.has(item.id)).map((item) => (
                  <option key={item.id} value={item.id}>{item.label}</option>
                ))}
              </optgroup>
            </select>
          </label>
        </div>
        <p className="flex flex-wrap items-center gap-2 rounded-lg bg-gray-50 px-3 py-2 text-xs text-gray-600 dark:bg-white/5 dark:text-gray-300">
          <span className="badge">{multiModel.has(strategy) ? "multi-model" : "fallback"}</span>
          <span className="min-w-0 flex-1">{selected.detail}</span>
        </p>
        {picked.length > 0 && (
          <div>
            <p className="label">Models ({picked.length})</p>
            <ol className="mt-1.5 space-y-2">
              {picked.map((id, index) => (
                <li key={id} className="flex flex-wrap items-center gap-2 rounded-lg border border-gray-200 px-3 py-2 text-sm dark:border-gray-700">
                  <span className="badge shrink-0 tabular-nums">{index + 1}</span>
                  <span className="min-w-0 flex-1 font-mono text-xs break-all">{id}</span>
                  <span className="flex shrink-0 items-center gap-1">
                    {strategy === "weighted" && (
                      <span className="w-16 shrink-0"><input
                        type="number"
                        min={1}
                        max={100}
                        value={weights[id] ?? 1}
                        onChange={(event) => setWeights((current) => ({ ...current, [id]: Number(event.target.value) }))}
                        className="input w-full"
                        aria-label={`Weight for ${id}`}
                      /></span>
                    )}
                    <button type="button" className="btn-ghost disabled:opacity-40" onClick={() => move(index, -1)} disabled={index === 0}>Up</button>
                    <button type="button" className="btn-ghost disabled:opacity-40" onClick={() => move(index, 1)} disabled={index === picked.length - 1}>Down</button>
                    <button type="button" className="btn-ghost text-error-500" onClick={() => setPicked((current) => current.filter((item) => item !== id))}>Remove</button>
                  </span>
                  {strategy === "pipeline" && (
                    <textarea
                      value={templates[id] ?? ""}
                      onChange={(event) => setTemplates((current) => ({ ...current, [id]: event.target.value }))}
                      rows={2}
                      placeholder={index === 0 ? "Step prompt (optional). {{prompt}} is the original request." : "Step prompt (optional). {{previous}} is the last step's output, {{prompt}} the original request."}
                      aria-label={`Prompt template for step ${index + 1}`}
                      className="textarea w-full"
                    />
                  )}
                </li>
              ))}
            </ol>
          </div>
        )}
        {strategy === "fusion" && (
          <ModelPicker label="Synthesizer model" hint="Merges every answer into the final reply." models={models} value={synthesizer} onChange={setSynthesizer} />
        )}
        {strategy === "judge" && (
          <ModelPicker label="Judge model" hint="Scores each answer; the best is returned." models={models} value={judge} onChange={setJudge} />
        )}
        {strategy === "pipeline" && chains.length > 0 && (
          <label className="label block">
            Add a combo step
            <select
              className="select mt-1.5 block w-full"
              value=""
              onChange={(event) => {
                if (event.target.value) setPicked((current) => [...current, event.target.value]);
              }}
            >
              <option value="">Choose a saved combo</option>
              {chains.map((chain) => (
                <option key={chain.modelId} value={chain.modelId}>{chain.name} ({chain.modelId})</option>
              ))}
            </select>
          </label>
        )}
        {multiModel.has(strategy) && (
          <div className="form-grid grid gap-3 sm:grid-cols-2">
            <label className="label block">
              Timeout per sub-call (seconds)
              <input type="number" min={5} max={1800} value={timeoutSec} onChange={(event) => setTimeoutSec(Number(event.target.value))} className="input mt-1.5 block w-full" />
            </label>
            <label className="label block">
              Max parallel models
              <input type="number" min={1} max={16} value={maxParallel} onChange={(event) => setMaxParallel(Number(event.target.value))} disabled={strategy === "pipeline"} className="input mt-1.5 block w-full disabled:opacity-50" />
              {strategy === "pipeline" && <span className="hint mt-1 block">Pipeline steps run one after another.</span>}
            </label>
          </div>
        )}
        {strategy === "rules" && (
          <label className="label block">
            Rules (JSON array, first match wins)
            <textarea
              value={rulesText}
              onChange={(event) => setRulesText(event.target.value)}
              rows={4}
              placeholder={'[{"when":{"queryContains":"code"},"prefer":"reasoning"},{"when":{},"prefer":"cheapest"}]'}
              className="textarea mt-1.5 block w-full font-mono text-xs"
            />
            <span className="hint mt-1 block">when: minContext, reasoning, queryContains, maxInputPrice · prefer: cheapest, fastest, largest-context, reasoning. Empty when = catch-all.</span>
          </label>
        )}
        {strategy === "sla-aware" && (
          <label className="label block">
            Latency budget (ms, 0 = default 2000)
            <input type="number" min={0} max={600000} value={slaBudgetMs} onChange={(event) => setSlaBudgetMs(Number(event.target.value))} className="input mt-1.5 block w-full" />
          </label>
        )}
        <label className="label block">
          Account pool (optional)
          <input value={accountPool} onChange={(event) => setAccountPool(event.target.value)} placeholder="Pool name from Routing → Settings & pools" className="input mt-1.5 block w-full" />
        </label>
        <div>
          <label className="label block">
            Add models
            <input
              value={query}
              onChange={(event) => setQuery(event.target.value)}
              placeholder="Search active chat models"
              className="input mt-1.5 block w-full"
            />
          </label>
          {matches.length > 0 && (
            <div className="panel-scrollbar mt-2 max-h-56 divide-y divide-gray-100 overflow-auto rounded-lg border border-gray-200 dark:divide-gray-800 dark:border-gray-700">
              {matches.map((item) => (
                <button
                  key={item.id}
                  type="button"
                  onClick={() => setPicked((current) => [...current, item.id])}
                  className="flex min-h-10 w-full items-center justify-between gap-3 px-3 py-2 text-left text-sm hover:bg-gray-50 dark:hover:bg-white/5"
                >
                  <span className="min-w-0">
                    <span className="block truncate text-gray-900 dark:text-white">{item.displayName}</span>
                    <span className="block font-mono text-xs break-all text-gray-500">{item.id}</span>
                  </span>
                  <span className="badge shrink-0">Add</span>
                </button>
              ))}
            </div>
          )}
          <p className="hint mt-1.5">{picked.length < 2 ? "Pick at least two models." : `${picked.length} models picked.`}</p>
        </div>
        <div className="toolbar flex flex-wrap items-center gap-2">
          <button
            type="submit"
            disabled={busy || picked.length < 2 || !name.trim() || (strategy === "fusion" && !synthesizer) || (strategy === "judge" && !judge)}
            className="btn-primary disabled:opacity-60"
          >
            Save combo
          </button>
          {strategy === "fusion" && !synthesizer && <p className="hint">Pick a synthesizer model first.</p>}
          {strategy === "judge" && !judge && <p className="hint">Pick a judge model first.</p>}
        </div>
      </form>

      {chains.length === 0 ? (
        <EmptyState title="No combos yet" body="Auto still works without one." />
      ) : (
        <section className="panel-card overflow-hidden">
          <div className="flex items-center gap-2 border-b border-gray-100 px-4 py-3 dark:border-gray-800">
            <h2 className="section-title">Saved combos</h2>
            <span className="badge tabular-nums">{chains.length}</span>
          </div>
          <ul className="divide-y divide-gray-100 dark:divide-gray-800">
            {chains.map((chain) => (
              <li key={chain.id} className="flex flex-wrap items-start justify-between gap-3 px-4 py-3 hover:bg-gray-50 dark:hover:bg-white/5">
                <div className="min-w-0 flex-1">
                  <p className="flex flex-wrap items-center gap-2 text-sm font-medium text-gray-900 dark:text-white">
                    <span className="break-words">{chain.name}</span>
                    <span className="badge">{labelFor(chain.strategy)}</span>
                  </p>
                  <p className="mt-1 font-mono text-xs break-all text-brand-500">{chain.modelId}</p>
                  <p className="mt-1 text-xs break-words text-gray-500">{chain.models.join(chain.strategy === "pipeline" ? " → " : " + ")}{configSummary(chain)}</p>
                </div>
                <div className="flex shrink-0 flex-wrap items-center gap-1">
                  <button type="button" className="btn-ghost" onClick={() => loadChain(chain)}>Edit</button>
                  <button type="button" className="btn-ghost" onClick={() => onDuplicate(chain).catch((err: Error) => setError(err.message))}>Duplicate</button>
                  <DangerButton label="Delete" title={`Delete ${chain.name}?`} body="Clients using this combo id fall back to a missing model." onConfirm={() => onDelete(chain.id)} />
                </div>
              </li>
            ))}
          </ul>
        </section>
      )}
    </div>
  );

  function loadChain(chain: FallbackChain) {
    setName(chain.name);
    setStrategy(chain.strategy);
    setPicked(chain.models);
    setWeights(Object.fromEntries(chain.models.map((id, index) => [id, chain.weights?.[index] ?? 1])));
    setSynthesizer(chain.config?.synthesizerModel ?? "");
    setJudge(chain.config?.judgeModel ?? "");
    setRulesText(chain.config?.rules?.length ? JSON.stringify(chain.config.rules, null, 2) : "");
    setSlaBudgetMs(chain.config?.slaBudgetMs ?? 0);
    setAccountPool(chain.config?.accountPool ?? "");
    setTemplates(Object.fromEntries(chain.models.map((id, index) => [id, chain.config?.stepTemplates?.[index] ?? ""])));
    if (chain.config?.timeoutMs) setTimeoutSec(Math.round(chain.config.timeoutMs / 1000));
    if (chain.config?.maxParallel) setMaxParallel(chain.config.maxParallel);
    window.scrollTo({ top: 0, behavior: "smooth" });
  }

  function move(index: number, delta: number) {
    setPicked((current) => {
      const next = [...current];
      const target = index + delta;
      if (target < 0 || target >= next.length) return current;
      const [item] = next.splice(index, 1);
      next.splice(target, 0, item);
      return next;
    });
  }
}

function labelFor(strategy: string) {
  return strategies.find((item) => item.id === strategy)?.label ?? strategy;
}

function configSummary(chain: FallbackChain) {
  const config = chain.config;
  if (!config) return "";
  const parts: string[] = [];
  if (config.synthesizerModel) parts.push(`synthesizer ${config.synthesizerModel}`);
  if (config.judgeModel) parts.push(`judge ${config.judgeModel}`);
  if (config.maxParallel) parts.push(`max ${config.maxParallel} parallel`);
  if (config.rules?.length) parts.push(`${config.rules.length} rule${config.rules.length === 1 ? "" : "s"}`);
  if (config.slaBudgetMs) parts.push(`SLA ${config.slaBudgetMs} ms`);
  if (config.accountPool) parts.push(`pool ${config.accountPool}`);
  if (config.timeoutMs) parts.push(`${Math.round(config.timeoutMs / 1000)}s timeout`);
  return parts.length ? ` · ${parts.join(" · ")}` : "";
}
