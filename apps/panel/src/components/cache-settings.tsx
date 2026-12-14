import { DangerButton, ErrorNote, LoadingBlock, useToast } from "@/components/ui/feedback";
import {
  clearSemanticCache,
  getCacheSettings,
  idempotencyStats,
  saveCacheSettings,
  semanticCacheStats,
  type CacheSettings,
  type IdempotencyStats,
  type SemanticCacheStats,
} from "@/lib/api";
import { useEffect, useState, type FormEvent } from "react";

const field =
  "mt-1 h-10 w-full rounded-lg border border-gray-200 bg-white px-3 text-sm outline-none focus:border-brand-400 dark:border-gray-700 dark:bg-white/5 dark:text-white";
const button = "rounded-lg bg-brand-500 px-4 py-2 text-sm font-medium text-white hover:bg-brand-600 disabled:opacity-60";
const ghost =
  "rounded-lg border border-gray-200 px-3 py-2 text-sm font-medium text-gray-700 hover:bg-gray-50 disabled:opacity-60 dark:border-gray-700 dark:text-gray-200 dark:hover:bg-white/5";
const label = "block text-sm text-gray-700 dark:text-gray-200";

function num(value: string) {
  const parsed = Number(value);
  return Number.isFinite(parsed) ? parsed : 0;
}

function Check({ title, detail, checked, onChange }: { title: string; detail: string; checked: boolean; onChange: (next: boolean) => void }) {
  return (
    <label className="flex items-start gap-2 text-sm text-gray-900 dark:text-white">
      <input type="checkbox" checked={checked} onChange={(event) => onChange(event.target.checked)} className="mt-0.5" />
      <span>
        {title}
        <span className="block text-gray-600 dark:text-gray-300">{detail}</span>
      </span>
    </label>
  );
}

/**
 * Semantic cache, prompt-cache annotation, and idempotency replay:
 * settings plus live stats. Semantic cache is off by default and needs a
 * panel password; the server warning is shown verbatim below.
 */
export function CacheSettingsSection() {
  const toast = useToast();
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [settings, setSettings] = useState<CacheSettings | null>(null);
  const [warnings, setWarnings] = useState<Record<string, string>>({});
  const [semantic, setSemantic] = useState<SemanticCacheStats | null>(null);
  const [idempotency, setIdempotency] = useState<IdempotencyStats | null>(null);

  async function loadStats() {
    const [sem, idem] = await Promise.allSettled([semanticCacheStats(), idempotencyStats()]);
    if (sem.status === "fulfilled") setSemantic(sem.value);
    if (idem.status === "fulfilled") setIdempotency(idem.value);
    const failures = [sem, idem]
      .filter((result) => result.status === "rejected")
      .map((result) => (result.status === "rejected" && result.reason instanceof Error ? result.reason.message : "stats unavailable"));
    if (failures.length) setError(failures.join(" · "));
  }

  useEffect(() => {
    let cancel = false;
    getCacheSettings()
      .then((result) => {
        if (cancel) return;
        setSettings(result.settings);
        setWarnings(result.warnings ?? {});
      })
      .catch((err: Error) => {
        if (!cancel) setError(err.message);
      })
      .finally(() => {
        if (!cancel) setLoading(false);
      });
    void loadStats();
    return () => {
      cancel = true;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  async function onSave(event: FormEvent) {
    event.preventDefault();
    if (!settings) return;
    setBusy(true);
    setError("");
    try {
      const saved = await saveCacheSettings(settings);
      setSettings(saved.settings);
      setWarnings(saved.warnings ?? {});
      toast("Cache settings saved");
      await loadStats();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not save cache settings");
    } finally {
      setBusy(false);
    }
  }

  if (loading) return <LoadingBlock label="Loading cache settings…" />;

  return (
    <div className="mt-4 space-y-4">
      <ErrorNote>{error}</ErrorNote>

      {settings && (
        <form onSubmit={onSave} className="panel-card panel-card-body space-y-3">
          <h2 className="text-sm font-semibold text-gray-900 dark:text-white">Cache settings</h2>
          <Check
            title="Semantic cache"
            detail="Serve a previous response to a similar (not identical) prompt. Off by default; needs a panel password. Bypass per request with X-WowRouter-Semantic-Cache: off."
            checked={settings.semanticCache.enabled}
            onChange={(next) => setSettings({ ...settings, semanticCache: { ...settings.semanticCache, enabled: next } })}
          />
          {warnings.semanticCache && <p className="text-xs text-gray-500">{warnings.semanticCache}</p>}
          <div className="grid gap-3 sm:grid-cols-3">
            <label className={label}>
              Similarity threshold (0.5–1)
              <input
                type="number" min={0.5} max={1} step="0.01" value={settings.semanticCache.threshold}
                onChange={(event) => setSettings({ ...settings, semanticCache: { ...settings.semanticCache, threshold: num(event.target.value) } })}
                className={field}
              />
            </label>
            <label className={label}>
              Semantic TTL (seconds)
              <input
                type="number" min={30} max={86400} value={settings.semanticCache.ttlSec}
                onChange={(event) => setSettings({ ...settings, semanticCache: { ...settings.semanticCache, ttlSec: num(event.target.value) } })}
                className={field}
              />
            </label>
            <label className={label}>
              Max semantic entries
              <input
                type="number" min={1} max={100000} value={settings.semanticCache.maxEntries}
                onChange={(event) => setSettings({ ...settings, semanticCache: { ...settings.semanticCache, maxEntries: num(event.target.value) } })}
                className={field}
              />
            </label>
          </div>
          <Check
            title="Prompt-cache annotation"
            detail="Record cache_control prefix hashes locally and label responses X-WowRouter-Prompt-Cache: hit or miss. Never rewrites the upstream request."
            checked={settings.promptCache.enabled}
            onChange={(next) => setSettings({ ...settings, promptCache: { enabled: next } })}
          />
          <Check
            title="Idempotency replay"
            detail="When a client sends an Idempotency-Key header, replay the stored response for the same key, endpoint, and body. Same key with a different body is a 409."
            checked={settings.idempotency.enabled}
            onChange={(next) => setSettings({ ...settings, idempotency: { ...settings.idempotency, enabled: next } })}
          />
          <label className={label}>
            Idempotency TTL (seconds, 60–604800)
            <input
              type="number" min={60} max={604800} value={settings.idempotency.ttlSec}
              onChange={(event) => setSettings({ ...settings, idempotency: { ...settings.idempotency, ttlSec: num(event.target.value) } })}
              className={field + " sm:max-w-xs"}
            />
          </label>
          <button type="submit" disabled={busy} className={button}>Save cache settings</button>
        </form>
      )}

      <section className="panel-card panel-card-body space-y-3 text-sm">
        <h2 className="text-sm font-semibold text-gray-900 dark:text-white">Cache stats</h2>
        {semantic ? (
          <div className="space-y-1 text-gray-600 dark:text-gray-300">
            <p>
              Semantic cache {semantic.enabled ? `on (threshold ${semantic.threshold})` : "off"}: {semantic.semantic.entries} entries,{" "}
              {semantic.semantic.hits} hits, {semantic.semantic.misses} misses
              {semantic.semantic.oldest ? `, oldest ${semantic.semantic.oldest}` : ""}.
            </p>
            <p>
              Prompt cache: {semantic.promptCache.prefixes} prefixes, {semantic.promptCache.hits} hits, {semantic.promptCache.misses} misses,{" "}
              {semantic.promptCache.savedPrefixTokens} saved prefix tokens (local estimate).
            </p>
          </div>
        ) : (
          <p className="text-gray-500">Semantic and prompt-cache stats unavailable.</p>
        )}
        {idempotency ? (
          <p className="text-gray-600 dark:text-gray-300">
            Idempotency {idempotency.enabled ? `on (TTL ${idempotency.ttlSec}s)` : "off"}: {idempotency.stats.entries} entries,{" "}
            {idempotency.stats.replays} replays, {idempotency.stats.conflicts} conflicts.
          </p>
        ) : (
          <p className="text-gray-500">Idempotency stats unavailable.</p>
        )}
        <div className="flex items-center gap-3">
          <button type="button" className={ghost} onClick={() => void loadStats()}>Refresh stats</button>
          <DangerButton
            label="Clear semantic cache"
            title="Clear the semantic cache?"
            body="Stored prompts and responses are deleted. The next similar call asks the provider again."
            onConfirm={async () => {
              const cleared = await clearSemanticCache();
              toast(`Cleared ${cleared.cleared} semantic entries`);
              await loadStats();
            }}
          />
        </div>
      </section>
    </div>
  );
}
