import { PanelPageHeader } from "@/components/layout/panel-page-header";
import { LoadingBlock } from "@/components/ui/feedback";
import { getActivity } from "@/lib/api";
import { useEffect, useState } from "react";
import { Link, useParams } from "react-router-dom";

export default function ActivityDetailPage() {
  const { id = "" } = useParams();
  const [item, setItem] = useState<Awaited<ReturnType<typeof getActivity>> | null>(null);
  const [error, setError] = useState("");

  useEffect(() => {
    getActivity(id)
      .then(setItem)
      .catch((err: Error) => setError(err.message));
  }, [id]);

  const request = item?.requestJson?.trim() ?? "";

  return (
    <div className="page-stack">
      <PanelPageHeader title="Request" />
      <div>
        <Link to="/activity" className="btn-ghost inline-flex">
          ← Back to activity
        </Link>
      </div>
      {error && <p className="text-sm text-error-500" role="alert">{error}</p>}
      {!item && !error && <LoadingBlock label="Loading request…" />}
      {item && (
        <div className="page-stack">
          <div className="panel-card panel-card-body grid grid-cols-2 gap-4 sm:grid-cols-3">
            <div>
              <p className="text-xs tracking-wide text-gray-500 uppercase">When</p>
              <p className="mt-1 text-sm">{item.createdAt.replace("T", " ").replace("Z", "")}</p>
            </div>
            <div>
              <p className="text-xs tracking-wide text-gray-500 uppercase">Source</p>
              <p className="mt-1 text-sm">{item.source}</p>
            </div>
            <div>
              <p className="text-xs tracking-wide text-gray-500 uppercase">Model</p>
              <p className="mt-1 font-mono text-xs break-all">{item.modelId || "—"}</p>
              {item.routeNote && <p className="mt-1 text-xs text-gray-500">{item.routeNote}</p>}
            </div>
            <div>
              <p className="text-xs tracking-wide text-gray-500 uppercase">Status</p>
              <p className="mt-1"><span className={`badge ${item.statusCode >= 400 ? "text-error-500" : "text-success-600"}`}>{item.statusCode}</span></p>
            </div>
            <div>
              <p className="text-xs tracking-wide text-gray-500 uppercase">Latency</p>
              <p className="mt-1 text-sm">{item.latencyMs} ms</p>
            </div>
            <div>
              <p className="text-xs tracking-wide text-gray-500 uppercase">Tokens</p>
              <p className="mt-1 text-sm text-gray-500">
                {item.promptTokens || item.completionTokens ? `${item.promptTokens} / ${item.completionTokens}` : "—"}
              </p>
            </div>
            {item.errorMessage && <p className="col-span-2 rounded-lg bg-gray-50 px-3 py-2 text-sm break-words text-gray-600 sm:col-span-3 dark:bg-white/5 dark:text-gray-300">{item.errorMessage}</p>}
          </div>
          <div className="panel-card overflow-hidden">
            <div className="border-b border-gray-100 px-4 py-3 dark:border-gray-800">
              <h2 className="section-title">Stored request</h2>
            </div>
            {request ? (
              <pre className="panel-scrollbar max-h-[70vh] overflow-auto p-4 font-mono text-xs whitespace-pre-wrap text-gray-800 [overflow-wrap:anywhere] dark:text-gray-100">{pretty(request)}</pre>
            ) : (
              <p className="empty-state">No stored request body for this call.</p>
            )}
          </div>
        </div>
      )}
    </div>
  );
}

function pretty(value: string) {
  try {
    return JSON.stringify(JSON.parse(value), null, 2);
  } catch {
    return value;
  }
}
