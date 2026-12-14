import { PanelPageHeader } from "@/components/layout/panel-page-header";
import { Bars } from "@/components/ui/bars";
import { CopyButton, ErrorNote, LoadingBlock } from "@/components/ui/feedback";
import { getDashboard, type Dashboard } from "@/lib/api";
import { useEffect, useState } from "react";
import { Link } from "react-router-dom";

function money(value: number) {
  return `$${value.toLocaleString(undefined, { minimumFractionDigits: 2, maximumFractionDigits: 4 })}`;
}

export default function OverviewPage() {
  const [data, setData] = useState<Dashboard | null>(null);
  const [error, setError] = useState("");

  useEffect(() => {
    let cancel = false;
    getDashboard()
      .then((next) => {
        if (!cancel) setData(next);
      })
      .catch((err: Error) => {
        if (!cancel) setError(err.message);
      });
    return () => {
      cancel = true;
    };
  }, []);

  return (
    <div className="page-stack">
      <PanelPageHeader
        title="Overview"
        actions={data ? <CopyButton text={data.endpoint} label="Copy endpoint" /> : <Link to="/providers" className="btn-primary">Add a provider</Link>}
      />
      <ErrorNote>{error}</ErrorNote>
      {!data && !error && (
        <>
          <LoadingBlock label="Loading overview…" />
          <div className="grid grid-cols-2 gap-3 lg:grid-cols-4" aria-hidden="true">
            {[0, 1, 2, 3].map((i) => (
              <div key={i} className="stat-card animate-pulse">
                <div className="h-3 w-20 rounded bg-gray-100 dark:bg-white/10" />
                <div className="mt-3 h-7 w-14 rounded bg-gray-100 dark:bg-white/10" />
              </div>
            ))}
          </div>
        </>
      )}
      {data && (
        <>
          <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
            <Stat label="Today's requests" value={String(data.today.requests)} />
            <Stat label="Today's cost" value={money(data.today.costUsd)} />
            <Stat label="Errors today" value={String(data.today.errors)} />
            <Stat label="Avg latency" value={data.today.requests ? `${data.today.avgLatencyMs} ms` : "—"} />
          </div>
          <div className="toolbar flex-wrap!">
            <span className="badge">{data.enabledProviders} ready providers</span>
            <span className="badge">{data.activeModels} active models</span>
            <span className="badge">{data.routerKeys} router keys</span>
            <span className="min-w-0 truncate font-mono text-xs text-gray-500" title={data.endpoint}>{data.endpoint}</span>
          </div>
          <section className="panel-card panel-card-body">
            <div className="mb-3 flex items-baseline justify-between gap-3">
              <h2 className="section-title">Requests</h2>
              <span className="hint">Daily stored calls</span>
            </div>
            <Bars
              points={(data.days ?? []).map((day) => ({
                key: day.day,
                label: day.day.slice(5),
                value: day.requests,
                title: `${day.day}: ${day.requests} requests, ${money(day.costUsd)}`,
              }))}
            />
          </section>
          <div className="grid gap-4 lg:grid-cols-2">
            <section className="panel-card panel-card-body">
              <h2 className="section-title">Setup</h2>
              <ol className="mt-2 space-y-0.5">
                {data.steps.map((step, index) => (
                  <li key={step.id}>
                    <Link to={step.href} className="flex min-h-10 items-center gap-2.5 rounded-lg px-2 py-1.5 text-sm text-gray-700 transition hover:bg-gray-50 hover:text-brand-600 focus-visible:ring-2 focus-visible:ring-brand-400 focus-visible:outline-none dark:text-gray-200 dark:hover:bg-white/5">
                      <span className={`mt-0.5 inline-flex h-5 w-5 shrink-0 items-center justify-center rounded-full text-[11px] font-medium ${step.done ? "bg-success-50 text-success-600" : "bg-gray-100 text-gray-600 dark:bg-white/10"}`}>
                        {step.done ? "✓" : index + 1}
                      </span>
                      {step.label}
                    </Link>
                  </li>
                ))}
              </ol>
            </section>
            <section className="panel-card overflow-hidden">
              <h2 className="section-title px-4 pt-4 sm:px-5">Provider health</h2>
              {data.providerHealth.length === 0 ? (
                <p className="empty-state">No calls yet — try the playground.</p>
              ) : (
                <div className="table-wrap mt-2">
                <table className="w-full min-w-96 text-left text-sm">
                  <thead>
                    <tr className="text-xs tracking-wide text-gray-500 uppercase">
                      <th className="px-4 py-2 font-medium sm:px-5">Provider</th>
                      <th className="px-4 py-2 font-medium">Calls</th>
                      <th className="px-4 py-2 font-medium">Errors</th>
                      <th className="px-4 py-2 font-medium">Latency</th>
                    </tr>
                  </thead>
                  <tbody>
                    {data.providerHealth.map((row) => (
                      <tr key={row.provider} className="border-t border-gray-100 transition hover:bg-gray-50 dark:border-gray-800 dark:hover:bg-white/5">
                        <td className="px-4 py-2.5 font-medium whitespace-nowrap sm:px-5">{row.provider || "—"}</td>
                        <td className="px-4 py-2.5 text-gray-500">{row.requests}</td>
                        <td className={`px-4 py-2.5 ${row.errors ? "font-medium text-error-500" : "text-gray-500"}`}>{row.errors}</td>
                        <td className="px-4 py-2.5 whitespace-nowrap text-gray-500">{row.avgLatencyMs} ms</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
                </div>
              )}
            </section>
          </div>
          <section className="panel-card overflow-hidden">
            <div className="flex items-center justify-between gap-3 px-4 pt-4 sm:px-5">
              <h2 className="section-title">Top models</h2>
              <Link to="/usage" className="btn-ghost">Usage</Link>
            </div>
            {data.topModels.length === 0 ? (
              <p className="empty-state">Appears after the first stored call.</p>
            ) : (
              <div className="table-wrap mt-2">
              <table className="w-full min-w-80 text-left text-sm">
                <thead>
                  <tr className="text-xs tracking-wide text-gray-500 uppercase">
                    <th className="px-4 py-2 font-medium sm:px-5">Model</th>
                    <th className="px-4 py-2 font-medium">Requests</th>
                    <th className="px-4 py-2 font-medium">Cost</th>
                  </tr>
                </thead>
                <tbody>
                  {data.topModels.map((row) => (
                    <tr key={row.modelId} className="border-t border-gray-100 transition hover:bg-gray-50 dark:border-gray-800 dark:hover:bg-white/5">
                      <td className="max-w-64 truncate px-4 py-2.5 font-mono text-xs sm:px-5" title={row.modelId}>{row.modelId || "—"}</td>
                      <td className="px-4 py-2.5">{row.requests}</td>
                      <td className="px-4 py-2.5 whitespace-nowrap text-gray-500">{money(row.costUsd)}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
              </div>
            )}
          </section>
        </>
      )}
    </div>
  );
}

function Stat({ label, value }: { label: string; value: string }) {
  return (
    <div className="stat-card min-w-0">
      <p className="truncate text-xs font-medium tracking-wide text-gray-500 uppercase">{label}</p>
      <p className="mt-1 truncate text-2xl font-semibold tracking-tight text-gray-900 dark:text-white">{value}</p>
    </div>
  );
}
