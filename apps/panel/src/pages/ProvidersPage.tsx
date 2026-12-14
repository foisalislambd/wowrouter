import { PanelPageHeader } from "@/components/layout/panel-page-header";
import { ProviderMark } from "@/components/provider-mark";
import { listProviders, type Provider, type ProviderCategory } from "@/lib/api";
import { connectKindLabel, providerGuide } from "@/lib/provider-guides";
import { readProviderListView, writeProviderListView } from "@/lib/provider-list-view";
import { Search, X } from "lucide-react";
import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { Link, useSearchParams } from "react-router-dom";

const PAGE_SIZE = 18;

export default function ProvidersPage() {
  const [params, setParams] = useSearchParams();
  const saved = useRef(readProviderListView());
  const urlQuery = params.get("q") ?? "";
  const urlCategory = params.get("category") || "all";
  const urlState = params.get("state") || "all";
  const sameView = saved.current.q === urlQuery && saved.current.category === urlCategory;
  const [query, setQuery] = useState(urlQuery);
  const [debounced, setDebounced] = useState(urlQuery);
  const [category, setCategory] = useState(urlCategory);
  const [state, setState] = useState(urlState);
  const [connect, setConnect] = useState(params.get("connect") || "all");
  const [categories, setCategories] = useState<ProviderCategory[]>([]);
  const [providers, setProviders] = useState<Provider[]>([]);
  const [total, setTotal] = useState(0);
  const [loading, setLoading] = useState(true);
  const [paging, setPaging] = useState(false);
  const [error, setError] = useState("");
  const bottomRef = useRef<HTMLDivElement>(null);
  const generation = useRef(0);
  const restoreScroll = useRef(sameView ? saved.current.scroll : 0);
  const firstLimit = useRef(sameView ? Math.min(60, Math.max(PAGE_SIZE, saved.current.count)) : PAGE_SIZE);
  const filters = useRef({ q: urlQuery, category: urlCategory, state: urlState });

  useEffect(() => {
    const timer = window.setTimeout(() => setDebounced(query.trim()), 200);
    return () => window.clearTimeout(timer);
  }, [query]);

  useEffect(() => {
    const next = new URLSearchParams();
    if (debounced) next.set("q", debounced);
    if (category !== "all") next.set("category", category);
    if (state !== "all") next.set("state", state);
    if (next.toString() !== params.toString()) setParams(next, { replace: true });
    const changed = filters.current.q !== debounced || filters.current.category !== category || filters.current.state !== state;
    filters.current = { q: debounced, category, state };
    const view = readProviderListView();
    if (changed) {
      restoreScroll.current = 0;
      firstLimit.current = PAGE_SIZE;
      const main = document.querySelector("main");
      if (main) main.scrollTop = 0;
    }
    writeProviderListView({
      q: debounced,
      category,
      scroll: changed ? 0 : view.scroll,
      count: providers.length || (changed ? PAGE_SIZE : view.count),
    });
  }, [category, debounced, params, providers.length, setParams, state]);

  useEffect(() => {
    const request = ++generation.current;
    setLoading(true);
    setPaging(false);
    setError("");
    listProviders({ q: debounced, category, state, limit: firstLimit.current, offset: 0 })
      .then((page) => {
        if (generation.current !== request) return;
        setProviders(page.providers);
        setCategories(page.categories ?? []);
        setTotal(page.total);
      })
      .catch((err: Error) => {
        if (generation.current === request) setError(err.message);
      })
      .finally(() => {
        if (generation.current === request) {
          setLoading(false);
          firstLimit.current = PAGE_SIZE;
        }
      });
  }, [debounced, category, state]);

  useLayoutEffect(() => {
    const top = restoreScroll.current;
    if (!top || loading || providers.length === 0) return;
    const main = document.querySelector("main");
    if (!main) return;
    main.scrollTop = top;
    if (main.scrollTop > 0) restoreScroll.current = 0;
  }, [loading, providers.length]);

  useEffect(() => {
    const main = document.querySelector("main");
    if (!main) return;
    const onScroll = () => {
      const view = readProviderListView();
      view.scroll = main.scrollTop;
      writeProviderListView(view);
    };
    main.addEventListener("scroll", onScroll, { passive: true });
    return () => main.removeEventListener("scroll", onScroll);
  }, []);

  useEffect(() => {
    const node = bottomRef.current;
    if (!node || loading || providers.length === 0 || providers.length >= total) return;
    const root = node.closest("main");
    const request = generation.current;
    let started = false;
    const observer = new IntersectionObserver(
      (entries) => {
        if (started || !entries.some((entry) => entry.isIntersecting)) return;
        started = true;
        observer.disconnect();
        setPaging(true);
        listProviders({ q: debounced, category, state, limit: PAGE_SIZE, offset: providers.length })
          .then((page) => {
            if (generation.current !== request) return;
            setProviders((current) => appendUnique(current, page.providers));
            setTotal(page.total);
          })
          .catch((err: Error) => {
            if (generation.current === request) setError(err.message);
          })
          .finally(() => {
            if (generation.current === request) setPaging(false);
          });
      },
      { root, rootMargin: "280px" },
    );
    observer.observe(node);
    return () => observer.disconnect();
  }, [category, debounced, loading, providers.length, state, total]);

  const visible = connect === "all" ? providers : providers.filter((provider) => (providerGuide(provider)?.kind ?? provider.connectKind) === connect || (connect === "web" && ["cookie", "token"].includes(providerGuide(provider)?.kind ?? "")));

  return (
    <div className="page-stack">
      <div className="sticky top-0 z-10 -mx-4 bg-[#f9fafb]/95 px-4 pt-1 pb-3 backdrop-blur-sm sm:-mx-6 sm:px-6 lg:-mx-8 lg:px-8 dark:bg-[#101828]/95">
      <PanelPageHeader
        title="Providers"
        actions={
          <label className="relative block w-full sm:w-72">
            <Search className="pointer-events-none absolute top-1/2 left-3 h-4 w-4 -translate-y-1/2 text-gray-400" />
            <input
              type="search"
              value={query}
              onChange={(event) => setQuery(event.target.value)}
              placeholder="Search providers"
              className="input w-full pr-9! pl-9!"
              aria-label="Search providers"
            />
            {query && (
              <button
                type="button"
                onClick={() => setQuery("")}
                className="absolute top-1/2 right-1.5 flex h-7 w-7 -translate-y-1/2 items-center justify-center rounded-md text-gray-400 transition hover:bg-gray-100 hover:text-gray-700 focus-visible:ring-2 focus-visible:ring-brand-400 focus-visible:outline-none dark:hover:bg-white/10 dark:hover:text-white"
                aria-label="Clear search"
              >
                <X className="h-3.5 w-3.5" />
              </button>
            )}
          </label>
        }
      />
      <div className="toolbar mt-1 flex-wrap!">
        <span className="text-sm text-gray-500">Show</span>
        <select aria-label="Provider readiness" value={state} onChange={(event) => setState(event.target.value)} className="select w-auto! flex-1 sm:flex-none">
          <option value="all">All providers</option>
          <option value="ready">Ready</option>
          <option value="setup">Needs setup</option>
        </select>
        <select aria-label="Connection type" value={connect} onChange={(event) => setConnect(event.target.value)} className="select w-auto! flex-1 sm:flex-none">
          <option value="all">Any connection</option>
          <option value="apikey">API key</option>
          <option value="oauth">OAuth sign-in</option>
          <option value="web">Web login (cookie/token)</option>
          <option value="local">Local app / CLI</option>
        </select>
        <Link to="/providers/services" className="btn-ghost">Embedded services</Link>
      </div>
      </div>
      {categories.length > 0 && (
        <div className="no-scrollbar -mx-4 flex gap-2 overflow-x-auto px-4 pb-1 sm:mx-0 sm:flex-wrap sm:overflow-visible sm:px-0" aria-label="Provider categories">
          {categories.map((item) => {
            const active = category === item.id;
            return (
              <button
                key={item.id}
                type="button"
                onClick={() => setCategory(item.id)}
                className={`inline-flex min-h-9 shrink-0 items-center gap-1.5 rounded-full border px-3 py-1.5 text-xs font-medium whitespace-nowrap transition focus-visible:ring-2 focus-visible:ring-brand-400 focus-visible:outline-none ${
                  active
                    ? "border-brand-500 bg-brand-500 text-white"
                    : "border-gray-200 bg-white text-gray-600 hover:border-brand-300 dark:border-gray-700 dark:bg-white/5 dark:text-gray-300"
                }`}
              >
                {item.label}
                <span className={active ? "text-white/80" : "text-gray-400"}>
                  {item.ready}/{item.total}
                </span>
              </button>
            );
          })}
        </div>
      )}
      {error && <p className="text-sm text-error-500" role="alert">{error}</p>}
      {(debounced || total > 0) && (
        <p className="hint" role="status">
          {visible.length} of {total}
          {connect !== "all" ? " · connection filter covers loaded providers — scroll for more" : ""}
        </p>
      )}
      {loading && providers.length === 0 ? (
        <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-3" aria-label="Loading providers…" role="status">
          {[0, 1, 2, 3, 4, 5].map((i) => (
            <div key={i} className="panel-card panel-card-body animate-pulse" aria-hidden="true">
              <div className="flex gap-3">
                <div className="h-11 w-11 shrink-0 rounded-xl bg-gray-100 dark:bg-white/10" />
                <div className="min-w-0 flex-1 space-y-2">
                  <div className="h-4 w-2/3 rounded bg-gray-100 dark:bg-white/10" />
                  <div className="h-3 w-full rounded bg-gray-100 dark:bg-white/10" />
                  <div className="h-3 w-1/2 rounded bg-gray-100 dark:bg-white/10" />
                </div>
              </div>
            </div>
          ))}
        </div>
      ) : visible.length === 0 ? (
        <div className="panel-card">
          <p className="empty-state">{debounced ? "No providers match that search." : "No providers in this category."}</p>
        </div>
      ) : (
        <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-3">
          {visible.map((provider) => (
            <Link
              key={provider.slug}
              to={`/providers/${provider.slug}`}
              className="panel-card panel-card-body flex h-full flex-col transition hover:-translate-y-px hover:border-brand-300 hover:shadow-md focus-visible:ring-2 focus-visible:ring-brand-400 focus-visible:outline-none dark:hover:border-brand-500/40"
            >
              <div className="flex items-start gap-3 pb-4">
                <ProviderMark slug={provider.slug} name={provider.displayName} />
                <div className="min-w-0 flex-1">
                  <div className="flex items-center justify-between gap-2">
                    <h2 className="truncate text-[15px] font-semibold text-gray-900 dark:text-white" title={provider.displayName}>{provider.displayName}</h2>
                    <Status provider={provider} />
                  </div>
                  <p className="mt-1 line-clamp-2 min-h-10 text-sm leading-5 text-gray-500 dark:text-gray-400" title={provider.summary}>
                    {provider.summary}
                  </p>
                </div>
              </div>
              <div className="mt-auto flex items-center justify-between gap-3 border-t border-gray-100 pt-3 text-xs text-gray-500 dark:border-gray-800">
                <span className="truncate">
                  {provider.activeModels} active / {provider.totalModels} models · {connectKindLabel(provider)}
                </span>
                <span className="shrink-0">
                  {provider.accountCount > 1
                    ? `${provider.accountCount} accounts`
                    : provider.hasApiKey
                      ? provider.apiKeyHint
                      : provider.keyOptional
                        ? "No key needed"
                        : provider.category === "Web Cookie"
                          ? "No session cookie"
                          : "No API key"}
                </span>
              </div>
            </Link>
          ))}
        </div>
      )}
      <div ref={bottomRef} className="h-8" />
      {paging && <p className="pb-2 text-center text-xs text-gray-400" role="status">Loading more…</p>}
    </div>
  );
}

function appendUnique(current: Provider[], next: Provider[]) {
  const seen = new Set(current.map((provider) => provider.slug));
  const added = next.filter((provider) => !seen.has(provider.slug));
  return added.length === 0 ? current : [...current, ...added];
}

function Status({ provider }: { provider: Provider }) {
  const unsupported = provider.protocol === "unsupported" && !providerGuide(provider);
  const ready = !unsupported && provider.enabled && (provider.hasApiKey || provider.keyOptional);
  const label = unsupported ? "Unsupported" : ready ? "Ready" : "Setup";
  return (
    <span
      className={`shrink-0 rounded-full px-2 py-0.5 text-[11px] font-medium ${
        ready
          ? "bg-success-50 text-success-600 dark:bg-success-500/10"
          : unsupported
            ? "bg-amber-50 text-amber-700 dark:bg-amber-500/10 dark:text-amber-300"
            : "bg-gray-100 text-gray-600 dark:bg-white/10 dark:text-gray-300"
      }`}
    >
      {label}
    </span>
  );
}
