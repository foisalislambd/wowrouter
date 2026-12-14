import type { Model } from "@/lib/api";
import { useMemo, useState } from "react";

const field =
  "h-10 w-full rounded-lg border border-gray-200 bg-white px-3 text-sm outline-none focus:border-brand-400 dark:border-gray-700 dark:bg-white/5 dark:text-white";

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
      <span className="font-medium">{label}</span>
      {value && !open ? (
        <div className="mt-1 flex items-center justify-between gap-2 rounded-lg border border-gray-200 px-3 py-2 dark:border-gray-700">
          <span className="truncate font-mono text-xs">{value}</span>
          <span className="flex shrink-0 gap-2">
            <button type="button" className="text-xs text-brand-600" onClick={() => setOpen(true)}>Change</button>
            <button type="button" className="text-xs text-error-500" onClick={() => onChange("")}>Clear</button>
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
            className={`mt-1 ${field}`}
          />
          {open && matches.length > 0 && (
            <div className="mt-1 max-h-48 overflow-auto rounded-lg border border-gray-200 dark:border-gray-700">
              {matches.map((item) => (
                <button
                  key={item.id}
                  type="button"
                  onClick={() => {
                    onChange(item.id);
                    setQuery("");
                    setOpen(false);
                  }}
                  className="block w-full px-3 py-2 text-left text-sm hover:bg-gray-50 dark:hover:bg-white/5"
                >
                  <span className="block text-gray-900 dark:text-white">{item.displayName}</span>
                  <span className="font-mono text-xs text-gray-500">{item.id}</span>
                </button>
              ))}
            </div>
          )}
          {open && matches.length === 0 && (
            <p className="mt-1 text-xs text-gray-500">No active chat models match. Turn a model on from its provider page first.</p>
          )}
        </>
      )}
      {hint && <span className="mt-1 block text-xs text-gray-500">{hint}</span>}
    </div>
  );
}
