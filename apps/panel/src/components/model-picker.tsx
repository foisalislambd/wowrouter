import type { Model } from "@/lib/api";
import { useMemo, useState } from "react";

const field = "input mt-1.5";

/** Searchable single-model picker over the active chat models. */
export function ModelPicker({
  label,
  hint,
  models,
  value,
  onChange,
  placeholder,
}: {
  label: string;
  hint?: string;
  models: Model[];
  value: string;
  onChange: (id: string) => void;
  placeholder?: string;
}) {
  const [query, setQuery] = useState("");
  const [open, setOpen] = useState(false);
  const matches = useMemo(() => {
    const needle = query.trim().toLowerCase();
    return models
      .filter((item) => !needle || `${item.displayName} ${item.id}`.toLowerCase().includes(needle))
      .slice(0, 12);
  }, [models, query]);
  return (
    <div className="block text-sm text-gray-700 dark:text-gray-200">
      <span className="label">{label}</span>
      {value && !open ? (
        <div className="mt-1.5 flex min-h-10 items-center justify-between gap-2 rounded-lg border border-gray-200 bg-gray-50 px-3 py-1.5 dark:border-gray-700 dark:bg-white/5">
          <span className="min-w-0 truncate font-mono text-xs" title={value}>{value}</span>
          <span className="flex shrink-0 gap-2">
            <button type="button" className="btn-ghost min-h-8! px-2! text-xs!" onClick={() => setOpen(true)}>Change</button>
            <button type="button" className="btn-ghost min-h-8! px-2! text-xs! text-error-500!" onClick={() => onChange("")}>Clear</button>
          </span>
        </div>
      ) : (
        <>
          <input
            value={query}
            onChange={(event) => setQuery(event.target.value)}
            onFocus={() => setOpen(true)}
            placeholder={placeholder ?? "Search active chat models"}
            aria-label={label}
            className={field}
          />
          {open && matches.length > 0 && (
            <div className="panel-card mt-1.5 max-h-56 overflow-auto p-1 shadow-lg" role="listbox" aria-label={label}>
              {matches.map((item) => (
                <button
                  key={item.id}
                  type="button"
                  onClick={() => {
                    onChange(item.id);
                    setQuery("");
                    setOpen(false);
                  }}
                  className="block min-h-11 w-full rounded-lg px-3 py-2 text-left text-sm transition hover:bg-gray-50 focus-visible:ring-2 focus-visible:ring-brand-400 focus-visible:outline-none dark:hover:bg-white/5"
                >
                  <span className="block truncate font-medium text-gray-900 dark:text-white">{item.displayName}</span>
                  <span className="block truncate font-mono text-xs text-gray-500">{item.id}</span>
                </button>
              ))}
            </div>
          )}
          {open && matches.length === 0 && (
            <p className="hint mt-1.5" role="status">No match — turn a model on from its provider page.</p>
          )}
        </>
      )}
      {hint && <span className="hint mt-1 block">{hint}</span>}
    </div>
  );
}
