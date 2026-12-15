import { PanelPageHeader } from "@/components/layout/panel-page-header";
import { Bars } from "@/components/ui/bars";
import { EmptyState, ErrorNote, LoadingBlock } from "@/components/ui/feedback";
import { getUsage, type UsageDay, type UsageRow } from "@/lib/api";
import { useEffect, useState } from "react";
import { Link } from "react-router-dom";

function money(value: number) {
  return `$${value.toLocaleString(undefined, { minimumFractionDigits: 2, maximumFractionDigits: 4 })}`;
}

export default function UsagePage() {
  const [rows, setRows] = useState<UsageRow[]>([]);
  const [days, setDays] = useState<UsageDay[]>([]);
  const [range, setRange] = useState(14);
  const [loading, setLoading] = useState(true);
  const [totals, setTotals] = useState({ requests: 0, errors: 0, promptTokens: 0, completionTokens: 0, costUsd: 0 });
  const [error, setError] = useState("");

  useEffect(() => {
    setLoading(true);
    getUsage(range)
      .then((result) => {
        setRows(result.rows);
        setDays(result.days ?? []);
        setTotals(result.totals);
      })
      .catch((err: Error) => setError(err.message))
      .finally(() => setLoading(false));
  }, [range]);

  return (
    <div className="page-stack">
      <PanelPageHeader
        title="Usage"
        actions={
          <select aria-label="Date range" value={range} onChange={(event) => setRange(Number(event.target.value))} className="select w-auto">
            <option value={7}>7 days</option>
            <option value={14}>14 days</option>
            <option value={30}>30 days</option>
          </select>
        }
      />
      <ErrorNote>{error}</ErrorNote>
      {loading && <LoadingBlock label="Loading usage…" />}
      <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
        {[
          ["Requests", String(totals.requests)],
          ["Errors", String(totals.errors)],
          ["Tokens", `${totals.promptTokens} / ${totals.completionTokens}`],
          ["Estimated cost", money(totals.costUsd)],
        ].map(([label, value]) => (
          <div key={label} className="stat-card panel-card panel-card-body min-w-0">
            <p className="text-xs tracking-wide text-gray-500 uppercase">{label}</p>
            <p className="mt-1 truncate text-lg font-semibold tabular-nums text-gray-900 dark:text-white">{value}</p>
          </div>
        ))}
      </div>
      {days.length > 0 && (
        <div>
          <Bars points={days.map((day) => ({ key: day.day, label: day.day.slice(5), value: day.requests, title: `${day.day}: ${day.requests} requests, ${money(day.costUsd)}` }))} />
        </div>
      )}
      {rows.length === 0 ? (
        !loading && <EmptyState title="No requests in this range" body="Send a call from a client or the playground." action={<Link to="/playground" className="btn-ghost inline-flex">Open playground</Link>} />
      ) : (
        <div className="panel-card table-wrap overflow-x-auto">
            <table className="w-full min-w-[720px] text-left text-sm">
              <thead className="border-b border-gray-200 text-xs tracking-wide text-gray-500 uppercase dark:border-gray-800">
                <tr>
                  <th className="px-4 py-3 font-medium">Model</th>
                  <th className="px-4 py-3 text-right font-medium">Requests</th>
                  <th className="px-4 py-3 text-right font-medium">Errors</th>
                  <th className="px-4 py-3 text-right font-medium">Prompt</th>
                  <th className="px-4 py-3 text-right font-medium">Completion</th>
                  <th className="px-4 py-3 text-right font-medium">Cost</th>
                </tr>
              </thead>
              <tbody>
                {rows.map((row) => (
                  <tr key={row.modelId} className="border-b border-gray-100 last:border-0 hover:bg-gray-50 dark:border-gray-800 dark:hover:bg-white/5">
                    <td className="px-4 py-3 font-mono text-xs break-all">{row.modelId || "—"}</td>
                    <td className="px-4 py-3 text-right tabular-nums">{row.requests}</td>
                    <td className="px-4 py-3 text-right tabular-nums">{row.errors ? <span className="badge text-error-500">{row.errors}</span> : <span className="text-gray-500">0</span>}</td>
                    <td className="px-4 py-3 text-right tabular-nums text-gray-500">{row.promptTokens}</td>
                    <td className="px-4 py-3 text-right tabular-nums text-gray-500">{row.completionTokens}</td>
                    <td className="px-4 py-3 text-right tabular-nums">{money(row.costUsd)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
        </div>
      )}
    </div>
  );
}
