import { PanelPageHeader } from "@/components/layout/panel-page-header";
import { activityTabs, PageTabs } from "@/components/ui/page-tabs";
import { ConfirmDialog, EmptyState, ErrorNote, LoadingBlock, useToast } from "@/components/ui/feedback";
import { clearActivity, listActivity, type ActivityItem } from "@/lib/api";
import { useEffect, useState } from "react";
import { Link } from "react-router-dom";

const pageSize = 25;

export default function ActivityPage() {
  const [items, setItems] = useState<ActivityItem[]>([]);
  const [total, setTotal] = useState(0);
  const [q, setQ] = useState("");
  const [query, setQuery] = useState("");
  const [status, setStatus] = useState("all");
  const [offset, setOffset] = useState(0);
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(true);
  const [confirmClear, setConfirmClear] = useState(false);
  const toast = useToast();

  useEffect(() => {
    const timer = window.setTimeout(() => {
      setOffset(0);
      setQuery(q.trim());
    }, 200);
    return () => window.clearTimeout(timer);
  }, [q]);

  useEffect(() => {
    let cancel = false;
    setLoading(true);
    listActivity({ q: query, status, limit: pageSize, offset })
      .then((result) => {
        if (cancel) return;
        setItems(result.activity);
        setTotal(result.total ?? result.activity.length);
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
  }, [query, status, offset]);

  return (
    <div className="page-stack">
      <PanelPageHeader
        title="Activity"
        actions={
          <>
            <a href="/api/activity/export" className="btn-secondary inline-flex items-center">Export CSV</a>
            <button type="button" className="btn-danger" onClick={() => setConfirmClear(true)}>Clear</button>
          </>
        }
      />
      <PageTabs tabs={activityTabs} />
      <ErrorNote>{error}</ErrorNote>
      <div className="toolbar flex flex-col gap-2 sm:flex-row">
        <input value={q} onChange={(event) => setQ(event.target.value)} placeholder="Filter by model, source, or error" aria-label="Filter activity" className="input min-w-0 flex-1" />
        <span className="w-full shrink-0 sm:w-44"><select value={status} onChange={(event) => { setStatus(event.target.value); setOffset(0); }} aria-label="Status" className="select w-full">
          <option value="all">All statuses</option>
          <option value="ok">Success</option>
          <option value="error">Errors</option>
        </select></span>
      </div>
      {loading ? <LoadingBlock label="Loading activity…" /> : items.length === 0 ? (
        <EmptyState title="No matching requests" body="Try another filter, or send a test call." action={<Link to="/playground" className="btn-ghost inline-flex">Open playground</Link>} />
      ) : (
        <div className="panel-card table-wrap overflow-x-auto">
          <table className="w-full min-w-[760px] text-left text-sm">
            <thead className="border-b border-gray-200 text-xs tracking-wide text-gray-500 uppercase dark:border-gray-800">
              <tr>
                <th className="px-4 py-3 font-medium">When</th>
                <th className="px-4 py-3 font-medium">Source</th>
                <th className="px-4 py-3 font-medium">Model</th>
                <th className="px-4 py-3 font-medium">Status</th>
                <th className="px-4 py-3 text-right font-medium">Latency</th>
                <th className="px-4 py-3 text-right font-medium">Tokens</th>
              </tr>
            </thead>
            <tbody>
              {items.map((item) => (
                <tr key={item.id} className="border-b border-gray-100 last:border-0 hover:bg-gray-50 dark:border-gray-800 dark:hover:bg-white/5">
                  <td className="px-4 py-3 whitespace-nowrap text-gray-500">
                    <Link to={`/activity/${item.id}`} className="font-medium text-brand-600 hover:underline">{item.createdAt.replace("T", " ").replace("Z", "")}</Link>
                  </td>
                  <td className="px-4 py-3 whitespace-nowrap">{item.source}</td>
                  <td className="max-w-64 px-4 py-3 font-mono text-xs break-all">
                    {item.modelId || "—"}
                    {item.routeNote && <span className="mt-1 block font-sans text-[11px] break-words text-gray-500">{item.routeNote}</span>}
                  </td>
                  <td className="px-4 py-3">
                    <span className={`badge ${item.statusCode >= 400 ? "text-error-500" : "text-success-600"}`}>{item.statusCode}</span>
                    {item.errorMessage && <span className="mt-1 block max-w-xs text-xs break-words text-gray-500">{item.errorMessage}</span>}
                  </td>
                  <td className="px-4 py-3 text-right whitespace-nowrap tabular-nums">{item.latencyMs} ms</td>
                  <td className="px-4 py-3 text-right whitespace-nowrap tabular-nums text-gray-500">{item.promptTokens || item.completionTokens ? `${item.promptTokens} / ${item.completionTokens}` : "—"}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      <div className="flex flex-wrap items-center justify-between gap-2">
        <span className="hint">{total} stored</span>
        <div className="flex gap-2">
          <button type="button" disabled={offset === 0} onClick={() => setOffset((value) => Math.max(0, value - pageSize))} className="btn-secondary disabled:opacity-40">Previous</button>
          <button type="button" disabled={offset + pageSize >= total} onClick={() => setOffset((value) => value + pageSize)} className="btn-secondary disabled:opacity-40">Next</button>
        </div>
      </div>
      <ConfirmDialog
        open={confirmClear}
        title="Clear request logs?"
        body="This deletes the stored calls on this computer. It does not change provider keys."
        confirmLabel="Clear logs"
        onClose={() => setConfirmClear(false)}
        onConfirm={() => {
          clearActivity()
            .then(() => {
              setItems([]);
              setTotal(0);
              setConfirmClear(false);
              toast("Logs cleared");
            })
            .catch((err: Error) => {
              setError(err.message);
              setConfirmClear(false);
            });
        }}
      />
    </div>
  );
}
