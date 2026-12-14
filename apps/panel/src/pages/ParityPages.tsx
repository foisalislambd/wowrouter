import { PanelPageHeader } from "@/components/layout/panel-page-header";
import { CacheSettingsSection } from "@/components/cache-settings";
import { CompressionPlansSection } from "@/components/compression-plans";
import { MarkdownView } from "@/components/markdown-view";
import { DangerButton, EmptyState, ErrorNote, LoadingBlock } from "@/components/ui/feedback";
import { activityTabs, agentTabs, costTabs, endpointTabs, healthTabs, keyTabs, localTabs, PageTabs, routeTabs, type PageTab } from "@/components/ui/page-tabs";
import {
  addAgentNote,
  addBookmark,
  addEval,
  addSkill,
  addTeam,
  addWebhook,
  auditLogs,
  cacheStats,
  catalogModels,
  changelogText,
  clearCache,
  consoleLines,
  costReport,
  deleteAgentNote,
  deleteBookmark,
  deleteEval,
  deleteSkill,
  deleteTeam,
  deleteWebhook,
  endpointList,
  freeProviders,
  getGuards,
  healthDetail,
  listAgentNotes,
  listBookmarks,
  listEvals,
  listSkills,
  listTeams,
  listWebhooks,
  localBatches,
  localFiles,
  onboardingSteps,
  compressionStatus,
  downloadCompressionModel,
  listEmbeddedServices,
  previewCompression,
  type CompressionModeStatus,
  quotaSlots,
  runEval,
  saveGuards,
  translateBody,
  type CatalogModel,
  type Guards,
} from "@/lib/api";
import { useEffect, useState, type FormEvent, type ReactNode } from "react";
import { useI18n, type MessageKey } from "@/lib/i18n";
import { Link, useSearchParams } from "react-router-dom";

function Frame({ title, children, tabs, actions }: { title: string; children: ReactNode; tabs?: PageTab[]; actions?: ReactNode }) {
  return (
    <div>
      <PanelPageHeader title={title} actions={actions} />
      {tabs && <PageTabs tabs={tabs} />}
      <div className="page-stack flex min-w-0 flex-col gap-4">{children}</div>
    </div>
  );
}

function useLoad<T>(loader: () => Promise<T>, deps: unknown[] = []) {
  const [data, setData] = useState<T | null>(null);
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(true);
  const [tick, setTick] = useState(0);
  useEffect(() => {
    let cancel = false;
    setLoading(true);
    loader()
      .then((next) => {
        if (!cancel) {
          setData(next);
          setError("");
        }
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
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [tick, ...deps]);
  return { data, error, loading, setError, reload: () => setTick((value) => value + 1) };
}

const field = "input h-10 w-full min-w-0 rounded-lg border border-gray-200 bg-white px-3 text-sm outline-none focus:border-brand-400 focus-visible:ring-2 focus-visible:ring-brand-500/30 dark:border-gray-700 dark:bg-white/5 dark:text-white";
const selectField = "select h-10 w-full min-w-0 rounded-lg border border-gray-200 bg-white px-3 text-sm outline-none focus:border-brand-400 focus-visible:ring-2 focus-visible:ring-brand-500/30 dark:border-gray-700 dark:bg-white/5 dark:text-white";
const areaField = "textarea w-full min-w-0 rounded-lg border border-gray-200 bg-white px-3 py-2 text-sm outline-none focus:border-brand-400 focus-visible:ring-2 focus-visible:ring-brand-500/30 dark:border-gray-700 dark:bg-white/5 dark:text-white";
const button = "btn-primary inline-flex h-9 shrink-0 items-center justify-center gap-1.5 rounded-lg bg-brand-500 px-3.5 text-sm font-medium text-white hover:bg-brand-600 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-brand-500/40 disabled:opacity-60";
const ghostButton = "btn-secondary inline-flex h-9 shrink-0 items-center justify-center gap-1.5 rounded-lg border border-gray-200 bg-white px-3.5 text-sm font-medium text-gray-700 hover:bg-gray-50 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-brand-500/40 disabled:opacity-40 dark:border-gray-700 dark:bg-transparent dark:text-gray-200 dark:hover:bg-white/5";
const labelCls = "label mb-1 block text-xs font-medium text-gray-600 dark:text-gray-300";
const hintCls = "hint text-xs text-gray-500";
const sectionCls = "section-title text-sm font-semibold text-gray-900 dark:text-white";
const errCls = "text-sm text-error-500";
const preCls = "max-h-96 overflow-auto rounded-lg bg-gray-50 p-3 font-mono text-xs leading-5 text-gray-800 dark:bg-white/5 dark:text-gray-100";

export function ModelsPage() {
  const [params, setParams] = useSearchParams();
  const [q, setQ] = useState(params.get("q") ?? "");
  const [query, setQuery] = useState(params.get("q") ?? "");
  const kind = params.get("kind") ?? "";
  const sort = params.get("sort") ?? "name";
  const page = Math.max(1, Number(params.get("page") || "1"));
  const limit = 20;
  const { data, error, loading } = useLoad(() => catalogModels({ q: query, kind, sort: sort === "name" ? "" : sort, limit, offset: (page - 1) * limit }), [query, kind, sort, page]);
  useEffect(() => {
    const timer = window.setTimeout(() => setQuery(q.trim()), 200);
    return () => window.clearTimeout(timer);
  }, [q]);
  function setParam(key: string, value: string) {
    const next = new URLSearchParams(params);
    if (value) next.set(key, value);
    else next.delete(key);
    if (key !== "page") next.delete("page");
    setParams(next, { replace: true });
  }
  const total = data?.total ?? 0;
  return (
    <Frame title="Models">
      <ErrorNote>{error}</ErrorNote>
      <div className="toolbar flex flex-col gap-2 sm:flex-row sm:items-center">
        <input value={q} onChange={(event) => { setQ(event.target.value); setParam("q", event.target.value); }} placeholder="Search models" aria-label="Search models" className={field + " sm:max-w-md sm:flex-1"} />
        <select aria-label="Kind" value={kind} onChange={(event) => setParam("kind", event.target.value)} className={selectField + " sm:w-40"}>
          <option value="">All kinds</option>
          <option value="chat">Chat</option>
          <option value="search">Search</option>
          <option value="image">Image</option>
          <option value="embedding">Embedding</option>
        </select>
        <select aria-label="Sort" value={sort} onChange={(event) => setParam("sort", event.target.value)} className={selectField + " sm:w-40"}>
          <option value="name">Name</option>
          <option value="price">Price</option>
          <option value="provider">Provider</option>
        </select>
      </div>
      {loading ? <LoadingBlock label="Loading models…" /> : <ModelTable models={data?.models ?? []} />}
      <div className="toolbar flex flex-wrap items-center justify-between gap-2">
        <span className={hintCls}>{total} models · page {page}</span>
        <div className="flex gap-2">
          <button type="button" disabled={page <= 1} onClick={() => setParam("page", String(page - 1))} className={ghostButton}>Previous</button>
          <button type="button" disabled={page * limit >= total} onClick={() => setParam("page", String(page + 1))} className={ghostButton}>Next</button>
        </div>
      </div>
    </Frame>
  );
}

function ModelTable({ models }: { models: CatalogModel[] }) {
  return (
    <div className="panel-card table-wrap overflow-x-auto">
      <table className="w-full min-w-[34rem] text-left text-sm">
        <thead>
          <tr className="border-b border-gray-100 dark:border-gray-800">
            <th className="px-4 py-2.5 text-xs font-medium tracking-wide text-gray-500 uppercase">Model</th>
            <th className="px-4 py-2.5 text-xs font-medium tracking-wide text-gray-500 uppercase">Kind</th>
            <th className="px-4 py-2.5 text-xs font-medium tracking-wide text-gray-500 uppercase">Price / M</th>
            <th className="px-4 py-2.5 text-xs font-medium tracking-wide text-gray-500 uppercase">State</th>
          </tr>
        </thead>
        <tbody>
          {models.map((model) => (
            <tr key={model.id} className="border-b border-gray-100 last:border-0 hover:bg-gray-50 dark:border-gray-800 dark:hover:bg-white/5">
              <td className="max-w-xs px-4 py-2.5">
                <p className="truncate font-medium text-gray-900 dark:text-white">{model.displayName}</p>
                <p className="truncate font-mono text-xs text-gray-500" title={model.id}>{model.id}</p>
              </td>
              <td className="px-4 py-2.5 text-gray-600 dark:text-gray-300">{model.kind}</td>
              <td className="px-4 py-2.5 whitespace-nowrap text-gray-600 tabular-nums dark:text-gray-300">{model.inputUsdPerMillion} / {model.outputUsdPerMillion}</td>
              <td className="px-4 py-2.5">
                <span className={`badge inline-flex rounded-full px-2 py-0.5 text-[11px] font-medium ${model.active ? "bg-success-50 text-success-600 dark:bg-success-500/10" : "bg-gray-100 text-gray-500 dark:bg-white/10"}`}>{model.active ? "On" : "Off"}</span>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
      {models.length === 0 && <div className="empty-state px-4 py-8 text-center text-sm text-gray-500">No models match.</div>}
    </div>
  );
}

export function QuotaPage() {
  const { data, error } = useLoad(() => quotaSlots());
  return (
    <Frame title="Quota" tabs={routeTabs}>
      {error && <p className={errCls}>{error}</p>}
      <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
        {(data?.slots ?? []).map((slot) => (
          <section key={slot.slot} className="panel-card stat-card panel-card-body text-sm">
            <p className="truncate font-mono font-medium text-gray-900 dark:text-white" title={slot.slot}>{slot.slot}</p>
            <p className="mt-2 text-lg font-semibold text-gray-900 tabular-nums dark:text-white">{slot.remaining}<span className="text-sm font-normal text-gray-500"> / {slot.limit} left</span></p>
            <p className={hintCls + " mt-1"}>Reset {slot.resetUnix || "unknown"} · cooldown {slot.cooldownUntil || "none"}</p>
          </section>
        ))}
      </div>
      {data && data.slots.length === 0 && <EmptyState title="No quota headers yet" body="Slots appear after a provider sends rate-limit headers." />}
    </Frame>
  );
}

export function EndpointsPage() {
  const { data, error } = useLoad(() => endpointList());
  return (
    <Frame title="Endpoints" tabs={endpointTabs}>
      {error && <p className={errCls}>{error}</p>}
      {data?.base && (
        <p className="panel-card px-4 py-3 font-mono text-sm break-all text-gray-800 dark:text-gray-100">
          <span className={hintCls + " mr-2 font-sans"}>Base</span>{data.base}
        </p>
      )}
      <div className="panel-card overflow-hidden">
        {(data?.routes ?? []).map((route) => (
          <div key={route.path} className="flex flex-wrap items-center gap-x-3 gap-y-1 border-b border-gray-100 px-4 py-2.5 text-sm last:border-0 hover:bg-gray-50 dark:border-gray-800 dark:hover:bg-white/5">
            <span className="badge inline-flex w-16 shrink-0 justify-center rounded-full bg-brand-50 px-2 py-0.5 font-mono text-[11px] font-medium text-brand-600 dark:bg-brand-500/10 dark:text-brand-400">{route.method}</span>
            <span className="font-mono break-all text-gray-900 dark:text-white">{route.path}</span>
            <span className="text-gray-500">{route.use}</span>
          </div>
        ))}
        {data && data.routes.length === 0 && <div className="empty-state px-4 py-8 text-center text-sm text-gray-500">No routes reported.</div>}
      </div>
    </Frame>
  );
}

export function TranslatorPage() {
  const [direction, setDirection] = useState("openai-to-anthropic");
  const [text, setText] = useState('{"model":"m","messages":[{"role":"user","content":"hi"}]}');
  const [out, setOut] = useState("");
  const [error, setError] = useState("");
  async function onSubmit(event: FormEvent) {
    event.preventDefault();
    setError("");
    try {
      const result = await translateBody(direction, JSON.parse(text));
      setOut(JSON.stringify(result.body, null, 2));
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not translate");
    }
  }
  return (
    <Frame title="Translator" tabs={endpointTabs}>
      <form onSubmit={onSubmit} className="panel-card panel-card-body space-y-4">
        <div className="form-grid grid gap-4 sm:grid-cols-2">
          <div>
            <label className={labelCls} htmlFor="translator-direction">Direction</label>
            <select id="translator-direction" value={direction} onChange={(event) => setDirection(event.target.value)} className={selectField}>
              <option value="openai-to-anthropic">OpenAI to Anthropic</option>
              <option value="anthropic-to-openai">Anthropic to OpenAI</option>
            </select>
          </div>
        </div>
        <div>
          <label className={labelCls} htmlFor="translator-body">Request body (JSON)</label>
          <textarea id="translator-body" value={text} onChange={(event) => setText(event.target.value)} spellCheck={false} className={areaField + " min-h-36 font-mono text-xs leading-5"} />
        </div>
        <div className="toolbar flex flex-wrap items-center gap-3">
          <button className={button} type="submit">Convert</button>
          <span className={hintCls}>Preview only — nothing is sent.</span>
        </div>
        {error && <p className={errCls}>{error}</p>}
        {out && <pre className={preCls}>{out}</pre>}
      </form>
    </Frame>
  );
}

export function HealthPage() {
  const { data, error } = useLoad(() => healthDetail());
  return (
    <Frame title="Health" tabs={healthTabs}>
      {error && <p className={errCls}>{error}</p>}
      {data && (
        <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
          <Stat label="Status" value={data.status} />
          <Stat label="Uptime" value={`${data.uptimeSec}s`} />
          <Stat label="Go" value={data.go} />
          <Stat label="Memory" value={`${data.allocMb} MB`} />
          <Stat label="Listen" value={data.addr || "—"} />
          <Stat label="Data" value={data.dataDir || "—"} />
          <Stat label="Logs" value={String(data.logs)} />
          <Stat label="Active models" value={String(data.activeModels)} />
        </div>
      )}
      <ObservabilitySection />
      <section className="space-y-2">
        <h2 className={sectionCls}>Calls by provider</h2>
        {(data?.providersStats ?? []).length > 0 ? (
          <div className="panel-card table-wrap overflow-x-auto">
            <table className="w-full min-w-[24rem] text-left text-sm">
              <thead>
                <tr className="border-b border-gray-100 dark:border-gray-800">
                  <th className="px-4 py-2.5 text-xs font-medium tracking-wide text-gray-500 uppercase">Provider</th>
                  <th className="px-4 py-2.5 text-right text-xs font-medium tracking-wide text-gray-500 uppercase">Calls</th>
                  <th className="px-4 py-2.5 text-right text-xs font-medium tracking-wide text-gray-500 uppercase">Errors</th>
                </tr>
              </thead>
              <tbody>
                {(data?.providersStats ?? []).map((row) => (
                  <tr key={row.provider} className="border-b border-gray-100 last:border-0 hover:bg-gray-50 dark:border-gray-800 dark:hover:bg-white/5">
                    <td className="px-4 py-2.5 font-medium break-all text-gray-900 dark:text-white">{row.provider}</td>
                    <td className="px-4 py-2.5 text-right tabular-nums">{row.requests}</td>
                    <td className="px-4 py-2.5 text-right tabular-nums">{row.errors}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        ) : (
          <div className="empty-state panel-card px-4 py-6 text-center text-sm text-gray-500">No calls yet.</div>
        )}
      </section>
    </Frame>
  );
}

function Stat({ label, value }: { label: string; value: string }) {
  return (
    <section className="panel-card stat-card panel-card-body min-w-0">
      <p className="text-xs text-gray-500">{label}</p>
      <p className="mt-1 text-sm font-medium break-all text-gray-900 dark:text-white">{value}</p>
    </section>
  );
}

export function ChaosPage() {
  const { data, error, setError, reload } = useLoad(() => getGuards());
  const [form, setForm] = useState<Guards | null>(null);
  useEffect(() => {
    if (data) setForm(data);
  }, [data]);
  async function onSave(event: FormEvent) {
    event.preventDefault();
    if (!form) return;
    setError("");
    try {
      await saveGuards(form);
      reload();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not save");
    }
  }
  if (!form) return <Frame title="Chaos" tabs={healthTabs}>{error ? <p className={errCls}>{error}</p> : <LoadingBlock />}</Frame>;
  return (
    <Frame title="Chaos" tabs={healthTabs}>
      <form onSubmit={onSave} className="panel-card panel-card-body max-w-xl space-y-4 text-sm">
        <label className="flex min-h-10 cursor-pointer items-center gap-2.5">
          <input type="checkbox" checked={form.chaos} onChange={(event) => setForm({ ...form, chaos: event.target.checked })} className="h-4 w-4 accent-brand-500" />
          <span className="font-medium text-gray-900 dark:text-white">Enable chaos</span>
          <span className={hintCls}>Randomly fail/delay calls to test fallbacks.</span>
        </label>
        <div className="form-grid grid gap-4 sm:grid-cols-2">
          <div>
            <label className={labelCls} htmlFor="chaos-fail">Fail percent</label>
            <input id="chaos-fail" type="number" min={0} max={100} value={form.chaosFailPercent} onChange={(event) => setForm({ ...form, chaosFailPercent: Number(event.target.value) })} className={field} />
          </div>
          <div>
            <label className={labelCls} htmlFor="chaos-delay">Delay (ms)</label>
            <input id="chaos-delay" type="number" min={0} max={2000} value={form.chaosDelayMs} onChange={(event) => setForm({ ...form, chaosDelayMs: Number(event.target.value) })} className={field} />
          </div>
        </div>
        {error && <p className={errCls}>{error}</p>}
        <button className={button} type="submit">Save chaos</button>
      </form>
    </Frame>
  );
}

export function ProxyPage() {
  const { data, error, setError, reload } = useLoad(() => getGuards());
  const [proxy, setProxy] = useState("");
  useEffect(() => {
    if (data) setProxy(data.upstreamProxy);
  }, [data]);
  async function onSave(event: FormEvent) {
    event.preventDefault();
    if (!data) return;
    setError("");
    try {
      await saveGuards({ ...data, upstreamProxy: proxy });
      reload();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not save");
    }
  }
  return (
    <Frame title="Upstream proxy" tabs={healthTabs}>
      <form onSubmit={onSave} className="panel-card panel-card-body max-w-xl space-y-4">
        <div>
          <label className={labelCls} htmlFor="upstream-proxy">Proxy URL</label>
          <input id="upstream-proxy" value={proxy} onChange={(event) => setProxy(event.target.value)} placeholder="http://127.0.0.1:8888" className={field} />
          <p className={hintCls + " mt-1"}>Upstream calls go through this proxy. Empty = direct.</p>
        </div>
        {error && <p className={errCls}>{error}</p>}
        <button className={button} type="submit">Save proxy</button>
      </form>
    </Frame>
  );
}

export function ConsolePage() {
  const { data, error, reload } = useLoad(() => consoleLines());
  return (
    <Frame title="Console" tabs={healthTabs}>
      {error && <p className={errCls}>{error}</p>}
      <div className="toolbar flex flex-wrap items-center gap-3">
        <span className={hintCls}>{(data?.lines ?? []).length} lines</span>
        <button type="button" onClick={reload} className={ghostButton + " ml-auto"}>Refresh</button>
      </div>
      <pre className="panel-card panel-card-body max-h-[70vh] overflow-auto font-mono text-xs leading-5 whitespace-pre text-gray-800 dark:text-gray-100">{(data?.lines ?? []).join("\n") || "No events yet."}</pre>
    </Frame>
  );
}

export function CostsPage() {
  const { data, error } = useLoad(() => costReport());
  return (
    <Frame title="Costs" tabs={costTabs}>
      {error && <p className={errCls}>{error}</p>}
      <section className="panel-card stat-card panel-card-body max-w-xs">
        <p className="text-xs text-gray-500">Recorded spend</p>
        <p className="mt-1 text-2xl font-semibold text-gray-900 tabular-nums dark:text-white">${data?.totalUsd.toFixed(4) ?? "0"}</p>
      </section>
      {(data?.byModel ?? []).length > 0 ? (
        <div className="panel-card table-wrap overflow-x-auto">
          <table className="w-full min-w-[26rem] text-left text-sm">
            <thead>
              <tr className="border-b border-gray-100 dark:border-gray-800">
                <th className="px-4 py-2.5 text-xs font-medium tracking-wide text-gray-500 uppercase">Model</th>
                <th className="px-4 py-2.5 text-right text-xs font-medium tracking-wide text-gray-500 uppercase">Calls</th>
                <th className="px-4 py-2.5 text-right text-xs font-medium tracking-wide text-gray-500 uppercase">Cost</th>
              </tr>
            </thead>
            <tbody>
              {(data?.byModel ?? []).map((row) => (
                <tr key={row.modelId} className="border-b border-gray-100 last:border-0 hover:bg-gray-50 dark:border-gray-800 dark:hover:bg-white/5">
                  <td className="px-4 py-2.5 font-mono text-xs break-all text-gray-900 dark:text-white">{row.modelId}</td>
                  <td className="px-4 py-2.5 text-right tabular-nums">{row.requests}</td>
                  <td className="px-4 py-2.5 text-right tabular-nums">${row.costUsd.toFixed(4)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      ) : (
        <EmptyState title="No spend recorded" body="Costs appear after priced models answer calls." />
      )}
    </Frame>
  );
}

export function PricingPage() {
  const { data, error } = useLoad(() => catalogModels({ limit: 40, priced: true }));
  return (
    <Frame title="Pricing" tabs={costTabs}>
      {error && <p className={errCls}>{error}</p>}
      <p className={hintCls}>USD per million tokens, input / output.</p>
      <ModelTable models={data?.models ?? []} />
    </Frame>
  );
}

export function FreePage() {
  const { data, error } = useLoad(() => freeProviders());
  return (
    <Frame title="Free tiers" tabs={costTabs}>
      {error && <p className={errCls}>{error}</p>}
      <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
        {(data?.providers ?? []).slice(0, 40).map((provider) => (
          <Link key={provider.slug} to={`/providers/${provider.slug}`} className="panel-card panel-card-body block transition hover:border-brand-300 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-brand-500/40 dark:hover:border-brand-500/40">
            <div className="flex items-start justify-between gap-2">
              <p className="min-w-0 truncate font-medium text-gray-900 dark:text-white">{provider.name}</p>
              <span className="badge shrink-0 rounded-full bg-gray-100 px-2 py-0.5 text-[11px] font-medium text-gray-500 dark:bg-white/10">{provider.category}</span>
            </div>
            <p className="mt-1 line-clamp-2 text-sm text-gray-600 dark:text-gray-300">{provider.summary}</p>
          </Link>
        ))}
      </div>
      {data && data.providers.length === 0 && <EmptyState title="No free tiers listed" body="Providers with a free tier will show up here." />}
    </Frame>
  );
}

export function TeamsPage() {
  const { data, error, setError, reload } = useLoad(() => listTeams());
  const [name, setName] = useState("");
  const [budget, setBudget] = useState("");
  const [keyId, setKeyId] = useState("");
  async function onAdd(event: FormEvent) {
    event.preventDefault();
    setError("");
    try {
      await addTeam(name, budget ? Number(budget) : null, keyId ? [keyId] : []);
      setName("");
      reload();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not save");
    }
  }
  return (
    <Frame title="Teams" tabs={costTabs}>
      {error && <p className={errCls}>{error}</p>}
      <form onSubmit={onAdd} className="panel-card panel-card-body form-grid grid items-end gap-3 sm:grid-cols-2 lg:grid-cols-[1fr_1fr_1fr_auto]">
        <div>
          <label className={labelCls} htmlFor="team-name">Team name</label>
          <input id="team-name" value={name} onChange={(event) => setName(event.target.value)} placeholder="Team name" className={field} />
        </div>
        <div>
          <label className={labelCls} htmlFor="team-budget">Monthly cap (USD)</label>
          <input id="team-budget" value={budget} onChange={(event) => setBudget(event.target.value)} placeholder="Monthly USD" inputMode="decimal" className={field} />
        </div>
        <div>
          <label className={labelCls} htmlFor="team-key">Router key id</label>
          <input id="team-key" value={keyId} onChange={(event) => setKeyId(event.target.value)} placeholder="Router key id" className={field} />
        </div>
        <button className={button} type="submit">Add team</button>
      </form>
      <div className="grid gap-2">
        {(data?.teams ?? []).map((team) => (
          <section key={team.id} className="panel-card panel-card-body flex flex-wrap items-center justify-between gap-3 text-sm">
            <div className="min-w-0">
              <p className="font-medium text-gray-900 dark:text-white">{team.name}</p>
              <p className="text-gray-500 break-all">Cap {team.monthlyBudgetUsd ?? "none"} · keys {team.keyIds.join(", ") || "none"}</p>
            </div>
            <DangerButton label="Delete" title={`Delete ${team.name}?`} body="Member keys keep working, but the shared cap is removed." onConfirm={async () => { await deleteTeam(team.id); reload(); }} />
          </section>
        ))}
        {data && data.teams.length === 0 && <EmptyState title="No teams yet" body="Group keys under one shared monthly cap." />}
      </div>
    </Frame>
  );
}

export function LimitsPage() {
  const { data, error, setError, reload } = useLoad(() => getGuards());
  const [rpm, setRpm] = useState(0);
  useEffect(() => {
    if (data) setRpm(data.rpm);
  }, [data]);
  async function onSave(event: FormEvent) {
    event.preventDefault();
    if (!data) return;
    setError("");
    try {
      await saveGuards({ ...data, rpm });
      reload();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not save");
    }
  }
  return (
    <Frame title="Limits" tabs={keyTabs}>
      <form onSubmit={onSave} className="panel-card panel-card-body max-w-xl space-y-4">
        <div>
          <label className={labelCls} htmlFor="rpm-limit">Requests per minute</label>
          <input id="rpm-limit" type="number" min={0} max={600} value={rpm} onChange={(event) => setRpm(Number(event.target.value))} className={field + " max-w-xs"} />
          <p className={hintCls + " mt-1"}>Global cap across router keys. 0 = no cap.</p>
        </div>
        {error && <p className={errCls}>{error}</p>}
        <button className={button} type="submit">Save limit</button>
      </form>
    </Frame>
  );
}

export function WebhooksPage() {
  const { data, error, setError, reload } = useLoad(() => listWebhooks());
  const [url, setUrl] = useState("");
  const [secret, setSecret] = useState("");
  async function onAdd(event: FormEvent) {
    event.preventDefault();
    setError("");
    try {
      await addWebhook(url, secret);
      setUrl("");
      setSecret("");
      reload();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not save");
    }
  }
  return (
    <Frame title="Webhooks">
      {error && <p className={errCls}>{error}</p>}
      <form onSubmit={onAdd} className="panel-card panel-card-body form-grid grid items-end gap-3 sm:grid-cols-2 lg:grid-cols-[1fr_1fr_auto]">
        <div>
          <label className={labelCls} htmlFor="webhook-url">URL</label>
          <input id="webhook-url" value={url} onChange={(event) => setUrl(event.target.value)} placeholder="https://example.com/hook" className={field} />
        </div>
        <div>
          <label className={labelCls} htmlFor="webhook-secret">Signing secret</label>
          <input id="webhook-secret" value={secret} onChange={(event) => setSecret(event.target.value)} placeholder="Signing secret" className={field} />
        </div>
        <button className={button} type="submit">Add</button>
      </form>
      <div className="grid gap-2">
        {(data?.webhooks ?? []).map((hook) => (
          <section key={hook.id} className="panel-card panel-card-body flex flex-wrap items-center justify-between gap-3 text-sm">
            <div className="min-w-0">
              <p className="font-mono break-all text-gray-900 dark:text-white">{hook.url}</p>
              <p className="text-gray-500">{hook.hint || "no secret"}</p>
            </div>
            <DangerButton label="Delete" title="Delete this webhook?" body="Later calls will not be posted to this URL." onConfirm={async () => { await deleteWebhook(hook.id); reload(); }} />
          </section>
        ))}
        {data && data.webhooks.length === 0 && <EmptyState title="No webhooks" body="Add a URL to get call events posted to it." />}
      </div>
    </Frame>
  );
}

export function BatchesPage() {
  const files = useLoad(() => localFiles());
  const batches = useLoad(() => localBatches());
  return (
    <Frame title="Batches">
      {(files.error || batches.error) && <p className={errCls}>{files.error || batches.error}</p>}
      <section className="space-y-2">
        <h2 className={sectionCls}>Files</h2>
        {(files.data?.files ?? []).length > 0 ? (
          <div className="panel-card table-wrap overflow-x-auto">
            <table className="w-full min-w-[26rem] text-left text-sm">
              <thead>
                <tr className="border-b border-gray-100 dark:border-gray-800">
                  <th className="px-4 py-2.5 text-xs font-medium tracking-wide text-gray-500 uppercase">File</th>
                  <th className="px-4 py-2.5 text-right text-xs font-medium tracking-wide text-gray-500 uppercase">Bytes</th>
                  <th className="px-4 py-2.5 text-xs font-medium tracking-wide text-gray-500 uppercase">Purpose</th>
                </tr>
              </thead>
              <tbody>
                {(files.data?.files ?? []).map((file) => (
                  <tr key={file.id} className="border-b border-gray-100 last:border-0 hover:bg-gray-50 dark:border-gray-800 dark:hover:bg-white/5">
                    <td className="px-4 py-2.5 font-medium break-all text-gray-900 dark:text-white">{file.filename}</td>
                    <td className="px-4 py-2.5 text-right tabular-nums">{file.bytes}</td>
                    <td className="px-4 py-2.5 text-gray-600 dark:text-gray-300">{file.purpose}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        ) : (
          files.data && <EmptyState title="No files" body="POST /v1/files with a router key. Batches take up to 40 JSONL lines." />
        )}
      </section>
      <section className="space-y-2">
        <h2 className={sectionCls}>Batches</h2>
        {(batches.data?.batches ?? []).length > 0 ? (
          <div className="panel-card table-wrap overflow-x-auto">
            <table className="w-full min-w-[26rem] text-left text-sm">
              <thead>
                <tr className="border-b border-gray-100 dark:border-gray-800">
                  <th className="px-4 py-2.5 text-xs font-medium tracking-wide text-gray-500 uppercase">Batch</th>
                  <th className="px-4 py-2.5 text-xs font-medium tracking-wide text-gray-500 uppercase">Status</th>
                  <th className="px-4 py-2.5 text-xs font-medium tracking-wide text-gray-500 uppercase">Endpoint</th>
                </tr>
              </thead>
              <tbody>
                {(batches.data?.batches ?? []).map((batch) => (
                  <tr key={batch.id} className="border-b border-gray-100 last:border-0 hover:bg-gray-50 dark:border-gray-800 dark:hover:bg-white/5">
                    <td className="px-4 py-2.5 font-mono text-xs break-all text-gray-900 dark:text-white">{batch.id}</td>
                    <td className="px-4 py-2.5"><span className="badge inline-flex rounded-full bg-gray-100 px-2 py-0.5 text-[11px] font-medium text-gray-600 dark:bg-white/10 dark:text-gray-300">{batch.status}</span></td>
                    <td className="px-4 py-2.5 font-mono text-xs break-all text-gray-600 dark:text-gray-300">{batch.endpoint}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        ) : (
          batches.data && <EmptyState title="No batches" body="Batch jobs you submit will show up here." />
        )}
      </section>
    </Frame>
  );
}

export function CachePage() {
  const { data, error, reload } = useLoad(() => cacheStats());
  return (
    <Frame title="Cache" tabs={localTabs}>
      {error && <p className={errCls}>{error}</p>}
      <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
        <Stat label="Enabled" value={data?.enabled ? "Yes" : "No"} />
        <Stat label="Entries" value={String(data?.entries ?? 0)} />
        <Stat label="TTL" value={`${data?.ttl ?? 0}s`} />
        <Stat label="Oldest" value={data?.oldest || "—"} />
      </div>
      <div className="toolbar flex flex-wrap items-center gap-3">
        <span className={hintCls}>Clearing makes the next matching call ask the provider again.</span>
        <span className="ml-auto">
          <DangerButton label="Clear cache" title="Clear cached replies?" body="The next matching call will ask the provider again." onConfirm={async () => { await clearCache(); reload(); }} />
        </span>
      </div>
      <CacheSettingsSection />
    </Frame>
  );
}

const compressionModes: { id: string; label: string; detail: string; needs?: "weights" | "sidecar" }[] = [
  { id: "light", label: "Light", detail: "Squeeze spaces. Built in." },
  { id: "caveman", label: "Caveman", detail: "Drop filler words. Built in." },
  { id: "dedup", label: "Dedup", detail: "Drop repeated lines. Built in." },
  { id: "headroom", label: "Headroom", detail: "Headroom sidecar (POST /v1/compress, port 8788); local compaction if none answers.", needs: "sidecar" },
  { id: "rtk", label: "RTK", detail: "Drop shell prompt lines. Built in." },
  { id: "terse", label: "Terse", detail: "Built in." },
  { id: "ultra", label: "Ultra", detail: "Built in." },
  { id: "llmlingua", label: "LLMLingua", detail: "Model-based pruning. Weights download on demand, or use a sidecar.", needs: "weights" },
  { id: "omniglyph", label: "OmniGlyph", detail: "Context-as-image for vision models. Needs a sidecar.", needs: "sidecar" },
];

export function CompressionPage() {
  const [mode, setMode] = useState("caveman");
  const [text, setText] = useState("please just tell the answer\nplease just tell the answer");
  const [out, setOut] = useState("");
  const [error, setError] = useState("");
  const [status, setStatus] = useState<Record<string, CompressionModeStatus>>({});
  const [statusError, setStatusError] = useState("");
  const [notice, setNotice] = useState("");
  const [pollTick, setPollTick] = useState(0);

  useEffect(() => {
    let cancel = false;
    let timer: number | undefined;
    async function poll() {
      try {
        const result = await compressionStatus();
        if (cancel) return;
        const byId = Object.fromEntries(result.modes.map((item) => [item.id, item]));
        setStatus(byId);
        setStatusError("");
        if (result.modes.some((item) => item.downloading)) timer = window.setTimeout(poll, 1500);
      } catch (err) {
        if (!cancel) setStatusError(err instanceof Error ? err.message : "status unavailable");
      }
    }
    void poll();
    return () => { cancel = true; if (timer) window.clearTimeout(timer); };
  }, [pollTick]);

  async function onDownload(id: string) {
    setError("");
    setNotice("");
    try {
      await downloadCompressionModel(id);
      setStatus((current) => ({ ...current, [id]: { ...current[id], id, ready: false, downloading: true, progress: current[id]?.progress ?? 0 } }));
      setNotice(`Downloading ${id} weights… progress shows below. Weights are stored on this computer, not bundled in the app.`);
      setPollTick((value) => value + 1); // restart status polling for progress
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not start download");
    }
  }


  async function onPreview(event: FormEvent) {
    event.preventDefault();
    setError("");
    try {
      const result = await previewCompression(mode, text);
      setOut(`${result.after} bytes from ${result.before}

${result.text}`);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not preview");
    }
  }

  return (
    <Frame title="Compression" tabs={localTabs}>
      <p className={hintCls}>Active mode lives in Settings → Prompt helpers. Weights download on demand — never bundled.</p>
      {statusError && <p className={hintCls}>Readiness unavailable ({statusError}); built-in modes still work.</p>}
      {notice && <p className="text-sm text-success-600">{notice}</p>}
      <div className="grid gap-3 lg:grid-cols-2">
        {compressionModes.map((item) => {
          const state = status[item.id];
          const ready = state ? state.ready : !item.needs;
          return (
            <section key={item.id} className="panel-card panel-card-body text-sm">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <p className="font-medium text-gray-900 dark:text-white">
                  {item.label}{" "}
                  <span className={`badge rounded-full px-2 py-0.5 text-[11px] font-medium ${ready ? "bg-success-50 text-success-600 dark:bg-success-500/10" : "bg-gray-100 text-gray-500 dark:bg-white/10"}`}>
                    {state?.downloading ? `Downloading ${Math.round(state.progress ?? 0)}%` : ready ? "Ready" : item.needs === "sidecar" ? "Needs sidecar" : "Weights not downloaded"}
                  </span>
                </p>
                {item.needs === "weights" && !ready && (
                  <button type="button" onClick={() => onDownload(item.id)} disabled={state?.downloading} className={button}>
                    {state?.downloading ? "Downloading…" : "Download weights"}
                  </button>
                )}
              </div>
              <p className="mt-1 text-sm text-gray-600 dark:text-gray-300">{item.detail}{state?.detail ? ` ${state.detail}` : ""}</p>
              {state?.downloading && (
                <div className="mt-2 h-2 overflow-hidden rounded-full bg-gray-100 dark:bg-white/10" role="progressbar" aria-valuenow={Math.round(state.progress ?? 0)} aria-valuemin={0} aria-valuemax={100}>
                  <div className="h-full bg-brand-500 transition-all" style={{ width: `${Math.min(100, Math.max(0, state.progress ?? 0))}%` }} />
                </div>
              )}
            </section>
          );
        })}
      </div>
      <details className="panel-card panel-card-body text-sm">
        <summary className="cursor-pointer font-semibold text-gray-900 dark:text-white">Sidecar setup</summary>
        <p className="mt-2 text-gray-600 dark:text-gray-300">
          URLs are server environment variables (survive restarts, stay out of the panel):
          <code className="mx-1 font-mono text-xs">WOWROUTER_HEADROOM_URL</code> (default http://127.0.0.1:8788),
          <code className="mx-1 font-mono text-xs">WOWROUTER_LLMLINGUA_URL</code>,
          <code className="mx-1 font-mono text-xs">WOWROUTER_OMNIGLYPH_URL</code>. Each answers POST /v1/compress.
          Downloaded LLMLingua weights still need a sidecar/ONNX runtime to run.
        </p>
      </details>
      <form onSubmit={onPreview} className="panel-card panel-card-body space-y-4">
        <h2 className={sectionCls}>Preview</h2>
        <div className="form-grid grid gap-4 sm:grid-cols-2">
          <div>
            <label className={labelCls} htmlFor="compression-mode">Mode</label>
            <select id="compression-mode" value={mode} onChange={(event) => setMode(event.target.value)} className={selectField}>
              {compressionModes.map((item) => <option key={item.id} value={item.id}>{item.label}</option>)}
            </select>
          </div>
        </div>
        <div>
          <label className={labelCls} htmlFor="compression-text">Text</label>
          <textarea id="compression-text" value={text} onChange={(event) => setText(event.target.value)} className={areaField + " min-h-28"} />
        </div>
        <button className={button} type="submit">Preview</button>
        {error && <p className={errCls}>{error}</p>}
        {out && <pre className={preCls + " whitespace-pre-wrap"}>{out}</pre>}
      </form>
      <CompressionPlansSection />
    </Frame>
  );
}

export function AuditPage() {
  const [source, setSource] = useState("mcp");
  const { data, error } = useLoad(() => auditLogs(source), [source]);
  return (
    <Frame title="Audit" tabs={activityTabs}>
      <div className="toolbar flex flex-wrap items-center gap-3">
        <select aria-label="Source" value={source} onChange={(event) => setSource(event.target.value)} className={selectField + " w-full sm:w-48"}>
          <option value="mcp">MCP</option>
          <option value="a2a">A2A</option>
          <option value="eval">Evals</option>
          <option value="batch">Batches</option>
        </select>
        <span className={hintCls}>{(data?.logs ?? []).length} entries</span>
      </div>
      {error && <p className={errCls}>{error}</p>}
      {(data?.logs ?? []).length > 0 ? (
        <div className="panel-card table-wrap overflow-x-auto">
          <table className="w-full min-w-[36rem] text-left text-sm">
            <thead>
              <tr className="border-b border-gray-100 dark:border-gray-800">
                <th className="px-4 py-2.5 text-xs font-medium tracking-wide text-gray-500 uppercase">Time</th>
                <th className="px-4 py-2.5 text-xs font-medium tracking-wide text-gray-500 uppercase">Source</th>
                <th className="px-4 py-2.5 text-xs font-medium tracking-wide text-gray-500 uppercase">Model</th>
                <th className="px-4 py-2.5 text-xs font-medium tracking-wide text-gray-500 uppercase">Status</th>
                <th className="px-4 py-2.5 text-xs font-medium tracking-wide text-gray-500 uppercase">Error</th>
              </tr>
            </thead>
            <tbody>
              {(data?.logs ?? []).map((log) => (
                <tr key={log.id} className="border-b border-gray-100 last:border-0 hover:bg-gray-50 dark:border-gray-800 dark:hover:bg-white/5">
                  <td className="px-4 py-2.5 whitespace-nowrap text-gray-600 tabular-nums dark:text-gray-300">{log.createdAt}</td>
                  <td className="px-4 py-2.5"><span className="badge inline-flex rounded-full bg-gray-100 px-2 py-0.5 text-[11px] font-medium text-gray-600 dark:bg-white/10 dark:text-gray-300">{log.source}</span></td>
                  <td className="px-4 py-2.5 font-mono text-xs break-all text-gray-900 dark:text-white">{log.modelId}</td>
                  <td className="px-4 py-2.5 tabular-nums">{log.statusCode}</td>
                  <td className="px-4 py-2.5 break-all text-error-500">{log.errorMessage}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      ) : (
        data && <EmptyState title="No matching calls" body="Entries appear when this source makes calls." />
      )}
    </Frame>
  );
}

export function SearchPage() {
  const { data, error } = useLoad(() => catalogModels({ kind: "search", limit: 40 }));
  return (
    <Frame title="Search tools">
      {error && <p className={errCls}>{error}</p>}
      <p className={hintCls}>Models behind POST /v1/search.</p>
      <ModelTable models={data?.models ?? []} />
    </Frame>
  );
}

export function MediaPage() {
  const { data, error } = useLoad(() => catalogModels({ kind: "image", limit: 20 }));
  const [model, setModel] = useState("");
  const [prompt, setPrompt] = useState("");
  const [result, setResult] = useState("");
  const [fault, setFault] = useState("");
  async function onSubmit(event: FormEvent) {
    event.preventDefault();
    setFault("");
    const response = await fetch("/api/playground/media", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ model, prompt }) });
    const body = await response.json().catch(() => ({}));
    if (!response.ok) {
      setFault((body as { error?: string }).error || response.statusText);
      return;
    }
    setResult(JSON.stringify(body, null, 2).slice(0, 2000));
  }
  return (
    <Frame title="Media">
      {error && <p className={errCls}>{error}</p>}
      <form onSubmit={onSubmit} className="panel-card panel-card-body space-y-4">
        <div className="form-grid grid gap-4 sm:grid-cols-2">
          <div>
            <label className={labelCls} htmlFor="media-model">Model</label>
            <select id="media-model" value={model} onChange={(event) => setModel(event.target.value)} className={selectField}>
              <option value="">Choose a model</option>
              {(data?.models ?? []).map((item) => <option key={item.id} value={item.id}>{item.displayName}</option>)}
            </select>
          </div>
        </div>
        <div>
          <label className={labelCls} htmlFor="media-prompt">Prompt</label>
          <input id="media-prompt" value={prompt} onChange={(event) => setPrompt(event.target.value)} placeholder="Describe what to generate" className={field} />
        </div>
        <div className="toolbar flex flex-wrap items-center gap-3">
          <button className={button} type="submit">Generate</button>
          <span className={hintCls}>Images, edits, OCR and music models run here.</span>
        </div>
        {fault && <p className={errCls}>{fault}</p>}
        {result && <pre className={preCls}>{result}</pre>}
      </form>
    </Frame>
  );
}

export function SkillsPage() {
  const { data, error, setError, reload } = useLoad(() => listSkills());
  const [name, setName] = useState("");
  const [instruction, setInstruction] = useState("");
  async function onAdd(event: FormEvent) {
    event.preventDefault();
    setError("");
    try {
      await addSkill(name, instruction);
      setName("");
      setInstruction("");
      reload();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not save");
    }
  }
  return (
    <Frame title="Skills" tabs={agentTabs}>
      {error && <p className={errCls}>{error}</p>}
      <form onSubmit={onAdd} className="panel-card panel-card-body space-y-4">
        <div className="form-grid grid gap-4 sm:grid-cols-2">
          <div>
            <label className={labelCls} htmlFor="skill-name">Name</label>
            <input id="skill-name" value={name} onChange={(event) => setName(event.target.value)} placeholder="Name" className={field} />
          </div>
        </div>
        <div>
          <label className={labelCls} htmlFor="skill-instruction">Instruction</label>
          <textarea id="skill-instruction" value={instruction} onChange={(event) => setInstruction(event.target.value)} placeholder="Instruction" className={areaField + " min-h-24"} />
        </div>
        <button className={button} type="submit">Save skill</button>
      </form>
      <div className="grid gap-3 lg:grid-cols-2">
        {(data?.skills ?? []).map((skill) => (
          <section key={skill.id} className="panel-card panel-card-body text-sm">
            <div className="flex items-start justify-between gap-3">
              <p className="min-w-0 font-medium break-all text-gray-900 dark:text-white">{skill.name}</p>
              <DangerButton label="Delete" title={`Delete ${skill.name}?`} body="The instruction is removed from this computer." onConfirm={async () => { await deleteSkill(skill.id); reload(); }} />
            </div>
            <p className="mt-1 whitespace-pre-wrap break-words text-gray-600 dark:text-gray-300">{skill.instruction}</p>
          </section>
        ))}
      </div>
      {data && data.skills.length === 0 && <EmptyState title="No skills yet" body="Save an instruction MCP clients can run." />}
    </Frame>
  );
}

export function EvalsPage() {
  const { data, error, setError, reload } = useLoad(() => listEvals());
  const [name, setName] = useState("");
  const [modelId, setModelId] = useState("");
  const [prompt, setPrompt] = useState("");
  const [expect, setExpect] = useState("");
  async function onAdd(event: FormEvent) {
    event.preventDefault();
    setError("");
    try {
      await addEval({ name, modelId, prompt, expect });
      reload();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not save");
    }
  }
  return (
    <Frame title="Evals">
      {error && <p className={errCls}>{error}</p>}
      <form onSubmit={onAdd} className="panel-card panel-card-body form-grid grid gap-4 sm:grid-cols-2">
        <div>
          <label className={labelCls} htmlFor="eval-name">Name</label>
          <input id="eval-name" value={name} onChange={(event) => setName(event.target.value)} placeholder="Name" className={field} />
        </div>
        <div>
          <label className={labelCls} htmlFor="eval-model">Model id</label>
          <input id="eval-model" value={modelId} onChange={(event) => setModelId(event.target.value)} placeholder="openai/gpt-4o-mini" className={field} />
        </div>
        <div>
          <label className={labelCls} htmlFor="eval-prompt">Prompt</label>
          <input id="eval-prompt" value={prompt} onChange={(event) => setPrompt(event.target.value)} placeholder="Prompt" className={field} />
        </div>
        <div>
          <label className={labelCls} htmlFor="eval-expect">Expected text</label>
          <input id="eval-expect" value={expect} onChange={(event) => setExpect(event.target.value)} placeholder="Expected text" className={field} />
        </div>
        <div className="sm:col-span-2">
          <button className={button} type="submit">Save eval</button>
        </div>
      </form>
      <div className="grid gap-2">
        {(data?.evals ?? []).map((item) => (
          <section key={item.id} className="panel-card panel-card-body flex flex-wrap items-center justify-between gap-3 text-sm">
            <div className="min-w-0">
              <p className="font-medium text-gray-900 dark:text-white">{item.name}</p>
              <p className="text-gray-500 break-all">{item.modelId} · last {item.lastStatus || "not run"}</p>
            </div>
            <div className="flex shrink-0 items-center gap-3">
              <button type="button" className={ghostButton} onClick={() => runEval(item.id).then(reload).catch((err: Error) => setError(err.message))}>Run</button>
              <DangerButton label="Delete" title={`Delete ${item.name}?`} body="The stored prompt and expected text are removed." onConfirm={async () => { await deleteEval(item.id); reload(); }} />
            </div>
          </section>
        ))}
        {data && data.evals.length === 0 && <EmptyState title="No evals yet" body="Save a prompt + expected text, then run it against a model." />}
      </div>
    </Frame>
  );
}

export function AgentsPage() {
  const { data, error, setError, reload } = useLoad(() => listAgentNotes());
  const [name, setName] = useState("");
  const [kind, setKind] = useState("cloud");
  const [detail, setDetail] = useState("");
  async function onAdd(event: FormEvent) {
    event.preventDefault();
    setError("");
    try {
      await addAgentNote(name, kind, detail);
      setName("");
      setDetail("");
      reload();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not save");
    }
  }
  return (
    <Frame title="Agents" tabs={agentTabs}>
      {error && <p className={errCls}>{error}</p>}
      <form onSubmit={onAdd} className="panel-card panel-card-body form-grid grid items-end gap-3 sm:grid-cols-2 lg:grid-cols-[1fr_auto_1fr_auto]">
        <div>
          <label className={labelCls} htmlFor="agent-name">Name</label>
          <input id="agent-name" value={name} onChange={(event) => setName(event.target.value)} placeholder="Name" className={field} />
        </div>
        <div>
          <label className={labelCls} htmlFor="agent-kind">Kind</label>
          <select id="agent-kind" value={kind} onChange={(event) => setKind(event.target.value)} className={selectField + " lg:w-32"}>
            <option value="cloud">cloud</option>
            <option value="cli">cli</option>
            <option value="acp">acp</option>
          </select>
        </div>
        <div>
          <label className={labelCls} htmlFor="agent-note">Note</label>
          <input id="agent-note" value={detail} onChange={(event) => setDetail(event.target.value)} placeholder="Note" className={field} />
        </div>
        <button className={button} type="submit">Save</button>
      </form>
      <div className="grid gap-2">
        {(data?.agents ?? []).map((agent) => (
          <section key={agent.id} className="panel-card panel-card-body flex flex-wrap items-center justify-between gap-3 text-sm">
            <p className="min-w-0 break-words">
              <span className="font-medium text-gray-900 dark:text-white">{agent.name}</span>{" "}
              <span className="badge inline-flex rounded-full bg-gray-100 px-2 py-0.5 text-[11px] font-medium text-gray-600 dark:bg-white/10 dark:text-gray-300">{agent.kind}</span>{" "}
              <span className="text-gray-500">{agent.detail}</span>
            </p>
            <DangerButton label="Delete" title={`Delete ${agent.name}?`} body="This only removes the note. It does not stop a cloud agent." onConfirm={async () => { await deleteAgentNote(agent.id); reload(); }} />
          </section>
        ))}
        {data && data.agents.length === 0 && <EmptyState title="No agent notes" body="Keep a note on each cloud, CLI or ACP agent you use." />}
      </div>
      <section className="space-y-2">
        <h2 className={sectionCls}>Recent calls</h2>
        {(data?.recent ?? []).length > 0 ? (
          <div className="panel-card overflow-hidden">
            {(data?.recent ?? []).slice(0, 8).map((log) => (
              <div key={log.id} className="flex flex-wrap items-center gap-x-3 gap-y-1 border-b border-gray-100 px-4 py-2.5 text-sm last:border-0 dark:border-gray-800">
                <span className="badge inline-flex rounded-full bg-gray-100 px-2 py-0.5 text-[11px] font-medium text-gray-600 dark:bg-white/10 dark:text-gray-300">{log.source}</span>
                <span className="font-mono text-xs break-all text-gray-900 dark:text-white">{log.modelId}</span>
                <span className="ml-auto tabular-nums text-gray-500">{log.statusCode}</span>
              </div>
            ))}
          </div>
        ) : (
          <div className="empty-state panel-card px-4 py-6 text-center text-sm text-gray-500">No recent calls.</div>
        )}
      </section>
    </Frame>
  );
}

export function ServicesPage() {
  const embedded = useLoad(() => listEmbeddedServices());
  const { data, error, setError, reload } = useLoad(() => listBookmarks());
  const [name, setName] = useState("");
  const [url, setUrl] = useState("");
  async function onAdd(event: FormEvent) {
    event.preventDefault();
    setError("");
    try {
      await addBookmark(name, url);
      setName("");
      setUrl("");
      reload();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not save");
    }
  }
  return (
    <Frame title="Services">
      <section className="panel-card panel-card-body">
        <h2 className={sectionCls}>Embedded services</h2>
        <p className={hintCls + " mt-1"} title="Only allow-listed hosts can be proxied — never an open proxy, off by default.">
          Local dashboards via the service proxy. Allow-list in Settings → Advanced.
        </p>
        {embedded.error && <p className={hintCls + " mt-2"}>Service list unavailable yet ({embedded.error}).</p>}
        <div className="mt-3 grid gap-2">
          {(embedded.data?.services ?? []).map((service) => (
            <div key={service.id} className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-gray-200 px-3 py-2 text-sm dark:border-gray-700">
              <div className="min-w-0">
                <p className="font-medium text-gray-900 dark:text-white">{service.name}</p>
                <p className="truncate font-mono text-xs text-gray-500">{service.host || service.url}</p>
              </div>
              {service.allowed ? (
                <a href={service.proxyPath || service.url} target="_blank" rel="noreferrer" className={button}>Open</a>
              ) : (
                <span className="badge rounded-full bg-gray-100 px-2 py-0.5 text-[11px] font-medium text-gray-500 dark:bg-white/10" title="Add this host to the allow-list in Settings">Not allow-listed</span>
              )}
            </div>
          ))}
          {embedded.data && embedded.data.services.length === 0 && <div className="empty-state px-3 py-6 text-center text-sm text-gray-500">No embedded services. Allow-list a host in Settings, or bookmark one below.</div>}
        </div>
      </section>
      <h2 className={sectionCls}>Bookmarks</h2>
      {error && <p className={errCls}>{error}</p>}
      <form onSubmit={onAdd} className="panel-card panel-card-body form-grid grid items-end gap-3 sm:grid-cols-2 lg:grid-cols-[1fr_1fr_auto]">
        <div>
          <label className={labelCls} htmlFor="bookmark-name">Name</label>
          <input id="bookmark-name" value={name} onChange={(event) => setName(event.target.value)} placeholder="Name" className={field} />
        </div>
        <div>
          <label className={labelCls} htmlFor="bookmark-url">URL</label>
          <input id="bookmark-url" value={url} onChange={(event) => setUrl(event.target.value)} placeholder="http://127.0.0.1:3000" className={field} />
        </div>
        <button className={button} type="submit">Add</button>
      </form>
      <div className="grid gap-2 sm:grid-cols-2">
        {(data?.bookmarks ?? []).map((item) => (
          <section key={item.id} className="panel-card panel-card-body flex items-center justify-between gap-3 text-sm">
            <div className="min-w-0">
              <a href={item.url} target="_blank" rel="noreferrer" className="font-medium break-all text-brand-600 hover:underline dark:text-brand-400">{item.name}</a>
              <p className="truncate font-mono text-xs text-gray-500" title={item.url}>{item.url}</p>
            </div>
            <DangerButton label="Delete" title={`Delete ${item.name}?`} body="The bookmark is removed. The other app is unchanged." onConfirm={async () => { await deleteBookmark(item.id); reload(); }} />
          </section>
        ))}
      </div>
      {data && data.bookmarks.length === 0 && <EmptyState title="No bookmarks" body="Bookmark a local dashboard to open it from here." />}
    </Frame>
  );
}

export function ChangelogPage() {
  const { data, error } = useLoad(() => changelogText());
  return (
    <Frame title="Changelog">
      {error && <p className={errCls}>{error}</p>}
      {data?.markdown ? (
        <section className="panel-card panel-card-body min-w-0">
          <MarkdownView text={data.markdown} />
        </section>
      ) : (
        <EmptyState title="No changelog" body="The changelog file was not found next to the panel build." />
      )}
    </Frame>
  );
}

export function OnboardingPage() {
  const { data, error } = useLoad(() => onboardingSteps());
  return (
    <Frame title="Onboarding">
      {error && <p className={errCls}>{error}</p>}
      <div className="grid gap-3 sm:grid-cols-2">
        {(data?.steps ?? []).map((step) => (
          <section key={step.id} className="panel-card panel-card-body flex items-center gap-3 text-sm">
            <span className={`badge shrink-0 rounded-full px-2 py-0.5 text-[11px] font-medium ${step.done ? "bg-success-50 text-success-600 dark:bg-success-500/10" : "bg-gray-100 text-gray-500 dark:bg-white/10"}`}>{step.done ? "Done" : "To do"}</span>
            <span className={step.done ? "text-gray-500 line-through" : "font-medium text-gray-900 dark:text-white"}>{step.label}</span>
          </section>
        ))}
      </div>
      {data && data.steps.length === 0 && <EmptyState title="Nothing to set up" body="Onboarding steps will appear here." />}
    </Frame>
  );
}

type ProbeState = { state: "checking" } | { state: "up" | "down"; detail: string };

const observabilityEndpoints: { path: string; labelKey: MessageKey }[] = [
  { path: "/metrics", labelKey: "health.metrics" },
  { path: "/livez", labelKey: "health.liveness" },
  { path: "/readyz", labelKey: "health.readiness" },
];

/**
 * Live probe of the router's observability endpoints. The SPA fallback serves
 * index.html (200, text/html) for unknown paths, so an HTML response counts as
 * "not available", never as a fake OK.
 */
function ObservabilitySection() {
  const { t } = useI18n();
  const [probes, setProbes] = useState<Record<string, ProbeState>>({});
  useEffect(() => {
    let cancel = false;
    for (const { path } of observabilityEndpoints) {
      fetch(path, { headers: { Accept: "text/plain, application/json" } })
        .then(async (res) => {
          const type = res.headers.get("content-type") ?? "";
          const body = (await res.text()).slice(0, 120).trim();
          const up = res.ok && !type.includes("text/html");
          if (!cancel) {
            setProbes((prev) => ({
              ...prev,
              [path]: { state: up ? "up" : "down", detail: `HTTP ${res.status}${body ? ` — ${body.split("\n")[0]}` : ""}` },
            }));
          }
        })
        .catch((err: Error) => {
          if (!cancel) setProbes((prev) => ({ ...prev, [path]: { state: "down", detail: err.message } }));
        });
    }
    return () => {
      cancel = true;
    };
  }, []);
  return (
    <section className="space-y-2">
      <h2 className={sectionCls}>{t("health.observability")}</h2>
      <p className={hintCls}>{t("health.observabilityHint")}</p>
      <div className="grid gap-3 sm:grid-cols-3">
        {observabilityEndpoints.map(({ path, labelKey }) => {
          const probe = probes[path];
          return (
            <section key={path} className="panel-card stat-card panel-card-body min-w-0">
              <p className="text-xs text-gray-500">{t(labelKey)} <span className="font-mono">{path}</span></p>
              <p className="mt-1 flex items-center gap-2 text-sm font-medium text-gray-900 dark:text-white">
                <span aria-hidden className={`h-2 w-2 shrink-0 rounded-full ${!probe || probe.state === "checking" ? "animate-pulse bg-gray-300 dark:bg-gray-600" : probe.state === "up" ? "bg-success-500" : "bg-error-500"}`} />
                {!probe || probe.state === "checking"
                  ? t("health.checking")
                  : probe.state === "up"
                    ? t("health.available")
                    : t("health.unavailable")}
              </p>
              {probe && probe.state !== "checking" && (
                <p className="mt-1 break-all font-mono text-xs text-gray-500">{probe.detail}</p>
              )}
              <a
                href={path}
                target="_blank"
                rel="noreferrer"
                className="mt-2 inline-block text-xs font-medium text-brand-600 hover:underline dark:text-brand-400"
              >
                {t("health.openRaw")}
              </a>
            </section>
          );
        })}
      </div>
    </section>
  );
}
