import { PanelPageHeader } from "@/components/layout/panel-page-header";
import { DangerButton, EmptyState, useToast } from "@/components/ui/feedback";
import { PageTabs, routeTabs } from "@/components/ui/page-tabs";
import { ModelPicker } from "@/components/model-picker";
import { deleteFallback, listActiveModels, listFallbacks, saveFallback, type FallbackChain, type Model, type RoutingRule, type StrategyConfig } from "@/lib/api";
import { useEffect, useMemo, useState, type FormEvent } from "react";

const multiModel = new Set(["fusion", "pipeline", "jev", "judge"]);

const strategies = [
  { id: "fusion", label: "Fusion — merge answers", detail: "Send the request to every model in parallel, then a synthesizer model merges the answers into one reply. Costs one call per model plus the synthesizer." },
  { id: "pipeline", label: "Pipeline — chain steps", detail: "Run the models in order. Each step receives the previous step's output, shaped by its prompt template. A step can be another combo (fallback/name). Transient 429/502/503/504 errors on intermediate steps retry when max retries is set." },
  { id: "jev", label: "Jev — System One chooser", detail: "Ask TypeSafe System One which preference-list models may run. Probability and confidence floors apply, at most four targets are admitted, and attempts follow your list with the winner first. If Jev is unconfigured or unsure, the full preference order is tried. This does not call every model in parallel." },
  { id: "judge", label: "Judge — score every answer", detail: "Run every model in parallel, a judge model scores the answers, and the best one is returned. Scores are logged in Activity." },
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
  { id: "rules", label: "Rules", detail: "First matching rule wins. Rules match the request (query text, reasoning need, minimum context, price cap) and prefer cheapest, fastest, largest-context, or reasoning models. No match falls back to balanced ranking. Set the rules JSON below." },
  { id: "eco", label: "Eco", detail: "Prefer lower price and a lower carbon proxy (blended price, reasoning, context size). Reasoning models are penalized for simple requests." },
  { id: "sla-aware", label: "SLA aware", detail: "Prefer models inside the latency budget with few errors. Models over budget wait behind every in-budget model. Set the budget below." },
  { id: "nadir", label: "Nadir", detail: "Balanced multi-objective ranking: distance from the ideal (cheapest, fastest, no errors, largest context), with the worst single objective counted extra." },
  { id: "decision", label: "Decision", detail: "Weighted decision matrix over cost, latency, reliability, context, and reasoning capability." },
];

const autos = [
  ["auto", "Balance price, recent speed, errors, and context. Same as auto/balanced."],
  ["auto/coding", "Prefer reasoning models and a long context."],
  ["auto/fast", "Prefer models that have been answering quickly."],
  ["auto/cheap", "Prefer the lowest catalog price."],
  ["auto/rules", "Apply the routing rules from Routing → Settings & pools; first match wins."],
  ["auto/eco", "Prefer lower price and a lower carbon proxy; reasoning is penalized for simple requests."],
  ["auto/sla-aware", "Prefer models inside the latency budget (default 2000 ms) with few errors."],
  ["auto/nadir", "Balanced multi-objective ranking across cost, latency, errors, and context."],
  ["auto/decision", "Weighted decision matrix over cost, latency, reliability, context, and reasoning."],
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
    <div>
      <PanelPageHeader title="Routing" />
      <PageTabs tabs={routeTabs} />
      {error && <p className="mb-4 text-sm text-error-500">{error}</p>}
      <section className="panel-card panel-card-body mb-4">
        <h2 className="text-sm font-semibold text-gray-900 dark:text-white">Auto</h2>
        <p className="mt-1 text-sm text-gray-600 dark:text-gray-300">
          No setup. Set the model to one of these ids. WowRouter ranks chat models that are turned on, with a saved key, and tries up to four.
        </p>
        <ul className="mt-3 space-y-2">
          {autos.map(([id, detail]) => (
            <li key={id} className="text-sm">
              <span className="font-mono text-xs text-brand-500">{id}</span>
              <span className="mt-0.5 block text-gray-600 dark:text-gray-300">{detail}</span>
            </li>
          ))}
        </ul>
      </section>
      <form onSubmit={onSave} className="panel-card panel-card-body mb-4 space-y-3">
        <h2 className="text-sm font-semibold text-gray-900 dark:text-white">Combo</h2>
        <p className="text-sm text-gray-600 dark:text-gray-300">A named list you call as <span className="font-mono text-xs">fallback/name</span>. Fallback strategies try models in order until one answers. Fusion, pipeline, and jev run several models per request — every sub-call is logged in Activity under the parent request, and quota, lockout, and budget rules still apply.</p>
        <input
          value={name}
          onChange={(event) => setName(event.target.value)}
          placeholder="Name, for example Daily"
          className="h-10 w-full rounded-lg border border-gray-200 bg-white px-3 text-sm outline-none focus:border-brand-400 dark:border-gray-700 dark:bg-white/5 dark:text-white"
        />
        <label className="block text-sm text-gray-700 dark:text-gray-200">
          Order
          <select
            value={strategy}
            onChange={(event) => setStrategy(event.target.value)}
            className="mt-1 h-10 w-full rounded-lg border border-gray-200 bg-white px-3 text-sm outline-none focus:border-brand-400 dark:border-gray-700 dark:bg-gray-900 dark:text-white"
          >
            {strategies.map((item) => (
              <option key={item.id} value={item.id}>{item.label}</option>
            ))}
          </select>
        </label>
        <p className="text-xs text-gray-500">{selected.detail}</p>
        {picked.length > 0 && (
          <ol className="space-y-2">
            {picked.map((id, index) => (
              <li key={id} className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-gray-200 px-3 py-2 text-sm dark:border-gray-700">
                <span className="font-mono text-xs">{index + 1}. {id}</span>
                <span className="flex items-center gap-2">
                  {strategy === "weighted" && (
                    <input
                      type="number"
                      min={1}
                      max={100}
                      value={weights[id] ?? 1}
                      onChange={(event) => setWeights((current) => ({ ...current, [id]: Number(event.target.value) }))}
                      className="h-8 w-16 rounded border border-gray-200 bg-white px-2 text-xs dark:border-gray-700 dark:bg-white/5"
                      aria-label={`Weight for ${id}`}
                    />
                  )}
                  <button type="button" className="text-xs text-gray-500" onClick={() => move(index, -1)} disabled={index === 0}>Up</button>
                  <button type="button" className="text-xs text-gray-500" onClick={() => move(index, 1)} disabled={index === picked.length - 1}>Down</button>
                  <button type="button" className="text-xs text-error-500" onClick={() => setPicked((current) => current.filter((item) => item !== id))}>Remove</button>
                </span>
                {strategy === "pipeline" && (
                  <textarea
                    value={templates[id] ?? ""}
                    onChange={(event) => setTemplates((current) => ({ ...current, [id]: event.target.value }))}
                    rows={2}
                    placeholder={index === 0 ? "Step prompt (optional). {{prompt}} is the original request." : "Step prompt (optional). {{previous}} is the last step's output, {{prompt}} the original request."}
                    aria-label={`Prompt template for step ${index + 1}`}
                    className="mt-2 w-full rounded-lg border border-gray-200 bg-white px-3 py-2 text-sm outline-none focus:border-brand-400 dark:border-gray-700 dark:bg-white/5 dark:text-white"
                  />
                )}
              </li>
            ))}
          </ol>
        )}
        {strategy === "fusion" && (
          <ModelPicker label="Synthesizer model" hint="Reads every answer and writes the final reply. Streaming clients see this step stream." models={models} value={synthesizer} onChange={setSynthesizer} />
        )}
        {strategy === "judge" && (
          <ModelPicker label="Judge model" hint="Scores each candidate answer; the best one is returned and the scores are logged in Activity." models={models} value={judge} onChange={setJudge} />
        )}
        {strategy === "pipeline" && chains.length > 0 && (
          <label className="block text-sm text-gray-700 dark:text-gray-200">
            Add a combo step
            <select
              className="mt-1 h-10 w-full rounded-lg border border-gray-200 bg-white px-3 text-sm dark:border-gray-700 dark:bg-white/5 dark:text-white"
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
          <div className="grid gap-3 sm:grid-cols-2">
            <label className="block text-sm text-gray-700 dark:text-gray-200">
              Timeout per sub-call (seconds)
              <input type="number" min={5} max={1800} value={timeoutSec} onChange={(event) => setTimeoutSec(Number(event.target.value))} className="mt-1 h-10 w-full rounded-lg border border-gray-200 bg-white px-3 text-sm outline-none focus:border-brand-400 dark:border-gray-700 dark:bg-white/5 dark:text-white" />
            </label>
            <label className="block text-sm text-gray-700 dark:text-gray-200">
              Max parallel models
              <input type="number" min={1} max={16} value={maxParallel} onChange={(event) => setMaxParallel(Number(event.target.value))} disabled={strategy === "pipeline"} className="mt-1 h-10 w-full rounded-lg border border-gray-200 bg-white px-3 text-sm outline-none focus:border-brand-400 disabled:opacity-50 dark:border-gray-700 dark:bg-white/5 dark:text-white" />
              {strategy === "pipeline" && <span className="mt-1 block text-xs text-gray-500">Pipeline steps run one after another.</span>}
            </label>
          </div>
        )}
        {strategy === "rules" && (
          <label className="block text-sm text-gray-700 dark:text-gray-200">
            Rules (JSON array, first match wins)
            <textarea
              value={rulesText}
              onChange={(event) => setRulesText(event.target.value)}
              rows={4}
              placeholder={'[{"when":{"queryContains":"code"},"prefer":"reasoning"},{"when":{},"prefer":"cheapest"}]'}
              className="mt-1 w-full rounded-lg border border-gray-200 bg-white px-3 py-2 font-mono text-xs outline-none focus:border-brand-400 dark:border-gray-700 dark:bg-white/5 dark:text-white"
            />
            <span className="mt-1 block text-xs text-gray-500">when: minContext, reasoning, queryContains, maxInputPrice. prefer: cheapest, fastest, largest-context, or reasoning. An empty when is a catch-all.</span>
          </label>
        )}
        {strategy === "sla-aware" && (
          <label className="block text-sm text-gray-700 dark:text-gray-200">
            Latency budget (ms, 0 = server default 2000)
            <input type="number" min={0} max={600000} value={slaBudgetMs} onChange={(event) => setSlaBudgetMs(Number(event.target.value))} className="mt-1 h-10 w-full rounded-lg border border-gray-200 bg-white px-3 text-sm outline-none focus:border-brand-400 dark:border-gray-700 dark:bg-white/5 dark:text-white" />
          </label>
        )}
        <label className="block text-sm text-gray-700 dark:text-gray-200">
          Account pool (optional)
          <input value={accountPool} onChange={(event) => setAccountPool(event.target.value)} placeholder="Pool name from Routing → Settings & pools" className="mt-1 h-10 w-full rounded-lg border border-gray-200 bg-white px-3 text-sm outline-none focus:border-brand-400 dark:border-gray-700 dark:bg-white/5 dark:text-white" />
        </label>
        <input
          value={query}
          onChange={(event) => setQuery(event.target.value)}
          placeholder="Search active chat models"
          className="h-10 w-full rounded-lg border border-gray-200 bg-white px-3 text-sm outline-none focus:border-brand-400 dark:border-gray-700 dark:bg-white/5 dark:text-white"
        />
        {matches.length > 0 && (
          <div className="max-h-48 overflow-auto rounded-lg border border-gray-200 dark:border-gray-700">
            {matches.map((item) => (
              <button
                key={item.id}
                type="button"
                onClick={() => setPicked((current) => [...current, item.id])}
                className="block w-full px-3 py-2 text-left text-sm hover:bg-gray-50 dark:hover:bg-white/5"
              >
                <span className="block text-gray-900 dark:text-white">{item.displayName}</span>
                <span className="font-mono text-xs text-gray-500">{item.id}</span>
              </button>
            ))}
          </div>
        )}
        <button
          type="submit"
          disabled={busy || picked.length < 2 || !name.trim() || (strategy === "fusion" && !synthesizer) || (strategy === "judge" && !judge)}
          className="rounded-lg bg-brand-500 px-4 py-2 text-sm font-medium text-white hover:bg-brand-600 disabled:opacity-60"
        >
          Save combo
        </button>
        {strategy === "fusion" && !synthesizer && <p className="text-xs text-gray-500">Pick a synthesizer model to save a fusion combo.</p>}
        {strategy === "judge" && !judge && <p className="text-xs text-gray-500">Pick a judge model to save a judge combo.</p>}
      </form>
      <div className="panel-card overflow-hidden">
        {chains.length === 0 ? (
          <EmptyState title="No combos yet" body="Auto still works without one. Add two or more active chat models to build a fallback list." />
        ) : (
          <ul>
            {chains.map((chain) => (
              <li key={chain.id} className="flex flex-wrap items-start justify-between gap-3 border-b border-gray-100 px-4 py-3 last:border-0 dark:border-gray-800">
                <div>
                  <p className="text-sm font-medium text-gray-900 dark:text-white">{chain.name}</p>
                  <p className="mt-1 font-mono text-xs text-brand-500">{chain.modelId}</p>
                  <p className="mt-1 text-xs text-gray-500">{labelFor(chain.strategy)} · {chain.models.join(chain.strategy === "pipeline" ? " → " : " + ")}{configSummary(chain)}</p>
                </div>
                <div className="flex gap-3">
                  <button type="button" className="text-sm text-brand-600" onClick={() => loadChain(chain)}>Edit</button>
                  <button type="button" className="text-sm text-brand-600" onClick={() => onDuplicate(chain).catch((err: Error) => setError(err.message))}>Duplicate</button>
                  <DangerButton label="Delete" title={`Delete ${chain.name}?`} body="Clients using this combo id fall back to a missing model." onConfirm={() => onDelete(chain.id)} />
                </div>
              </li>
            ))}
          </ul>
        )}
      </div>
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
