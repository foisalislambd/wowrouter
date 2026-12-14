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

const field = "input mt-1 w-full";
const button = "btn-primary";
const ghost = "btn-secondary";
const label = "label block";

function num(value: string) {
  const parsed = Number(value);
  return Number.isFinite(parsed) ? parsed : 0;
}

function Check({ title, detail, checked, onChange }: { title: string; detail: string; checked: boolean; onChange: (next: boolean) => void }) {
  return (
    <label className="flex min-h-10 items-start gap-2 rounded-lg px-2 py-2 text-sm hover:bg-gray-50 dark:hover:bg-white/5">
      <input type="checkbox" checked={checked} onChange={(event) => onChange(event.target.checked)} className="mt-0.5 size-4 shrink-0 accent-brand-500" />
      <span>
        {title}
        <span className="hint block">{detail}</span>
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
        <form onSubmit={onSave} className="panel-card panel-card-body space-y-4">
          <h2 className="section-title">Cache settings</h2>
          <Check
            title="Semantic cache"
            detail="Reuse replies for similar prompts. Off by default; needs panel password. Bypass: X-WowRouter-Semantic-Cache: off."
            checked={settings.semanticCache.enabled}
            onChange={(next) => setSettings({ ...settings, semanticCache: { ...settings.semanticCache, enabled: next } })}
          />
          {warnings.semanticCache && <p className="rounded-lg bg-amber-50 px-3 py-2 text-xs text-amber-800 dark:bg-amber-500/10 dark:text-amber-200">{warnings.semanticCache}</p>}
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
            detail="Label responses X-WowRouter-Prompt-Cache hit/miss from local prefix hashes. Never rewrites requests."
            checked={settings.promptCache.enabled}
            onChange={(next) => setSettings({ ...settings, promptCache: { enabled: next } })}
          />
          <Check
            title="Idempotency replay"
            detail="Replay stored response for same Idempotency-Key + endpoint + body; different body is a 409."
            checked={settings.idempotency.enabled}
            onChange={(next) => setSettings({ ...settings, idempotency: { ...settings.idempotency, enabled: next } })}
          />
          <label className={label + " sm:max-w-xs"}>
            Idempotency TTL (seconds, 60–604800)
            <input
              type="number" min={60} max={604800} value={settings.idempotency.ttlSec}
              onChange={(event) => setSettings({ ...settings, idempotency: { ...settings.idempotency, ttlSec: num(event.target.value) } })}
              className={field}
            />
          </label>
          <button type="submit" disabled={busy} className={button}>Save cache settings</button>
        </form>
      )}

      <section className="panel-card panel-card-body space-y-4 text-sm">
        <h2 className="section-title">Cache stats</h2>
        <div className="grid gap-3 sm:grid-cols-3">
          <div className="stat-card">
            <p className="label">Semantic cache {semantic ? (semantic.enabled ? `on · threshold ${semantic.threshold}` : "off") : ""}</p>
            {semantic ? (
              <p className="mt-1 text-gray-600 dark:text-gray-300">
                {semantic.semantic.entries} entries · {semantic.semantic.hits} hits · {semantic.semantic.misses} misses
                {semantic.semantic.oldest ? <span className="hint block">Oldest {semantic.semantic.oldest}</span> : null}
              </p>
            ) : (
              <p className="hint mt-1">Stats unavailable.</p>
            )}
          </div>
          <div className="stat-card">
            <p className="label">Prompt cache</p>
            {semantic ? (
              <p className="mt-1 text-gray-600 dark:text-gray-300">
                {semantic.promptCache.prefixes} prefixes · {semantic.promptCache.hits} hits · {semantic.promptCache.misses} misses
                <span className="hint block">{semantic.promptCache.savedPrefixTokens} saved prefix tokens (estimate)</span>
              </p>
            ) : (
              <p className="hint mt-1">Stats unavailable.</p>
            )}
          </div>
          <div className="stat-card">
            <p className="label">Idempotency {idempotency ? (idempotency.enabled ? `on · TTL ${idempotency.ttlSec}s` : "off") : ""}</p>
            {idempotency ? (
              <p className="mt-1 text-gray-600 dark:text-gray-300">
                {idempotency.stats.entries} entries · {idempotency.stats.replays} replays · {idempotency.stats.conflicts} conflicts
              </p>
            ) : (
              <p className="hint mt-1">Stats unavailable.</p>
            )}
          </div>
        </div>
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
