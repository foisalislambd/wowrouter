import { DangerButton, ErrorNote, LoadingBlock, useToast } from "@/components/ui/feedback";
import {
  deleteCapabilityOverride,
  deleteRoutingPool,
  getAdmission,
  getRoutingSettings,
  listCapabilityOverrides,
  listRoutingPools,
  saveAdmission,
  saveCapabilityOverride,
  saveRoutingPool,
  saveRoutingSettings,
  selectRoutingPoolMember,
  type AdmissionConfig,
  type CapabilityOverride,
  type RoutingPool,
  type RoutingRule,
} from "@/lib/api";
import { useEffect, useState, type FormEvent } from "react";

const field = "input mt-1.5 block w-full";
const select = "select mt-1.5 block w-full";
const area = "textarea mt-1.5 block w-full font-mono text-xs";
const button = "btn-primary disabled:opacity-60";
const ghost = "btn-secondary disabled:opacity-60";
const card = "panel-card panel-card-body space-y-4";
const heading = "section-title";
const hint = "hint mt-1";
const label = "label block";

function num(value: string) {
  const parsed = Number(value);
  return Number.isFinite(parsed) ? parsed : 0;
}

function lines(value: string) {
  return value.split(/[\n,]/).map((item) => item.trim()).filter(Boolean);
}

function parseRules(text: string): RoutingRule[] {
  if (!text.trim()) return [];
  const parsed: unknown = JSON.parse(text);
  if (!Array.isArray(parsed)) {
    throw new Error('Rules must be a JSON array, for example [{"when":{"queryContains":"code"},"prefer":"reasoning"}].');
  }
  return parsed as RoutingRule[];
}

function Check({ title, detail, checked, onChange }: { title: string; detail: string; checked: boolean; onChange: (next: boolean) => void }) {
  return (
    <label className="flex min-h-10 cursor-pointer items-start gap-3 rounded-lg border border-gray-100 px-3 py-2.5 hover:bg-gray-50 dark:border-gray-800 dark:hover:bg-white/5">
      <input type="checkbox" checked={checked} onChange={(event) => onChange(event.target.checked)} className="mt-0.5 h-4 w-4 shrink-0" />
      <span className="min-w-0">
        <span className="block text-sm font-medium text-gray-900 dark:text-white">{title}</span>
        <span className="hint mt-0.5 block">{detail}</span>
      </span>
    </label>
  );
}

type Tri = "" | "true" | "false";

function tri(value: boolean | undefined): Tri {
  return value === undefined ? "" : value ? "true" : "false";
}

function untri(value: Tri): boolean | undefined {
  return value === "" ? undefined : value === "true";
}

function TriSelect({ title, value, onChange }: { title: string; value: Tri; onChange: (next: Tri) => void }) {
  return (
    <label className={label}>
      {title}
      <select value={value} onChange={(event) => onChange(event.target.value as Tri)} className={select}>
        <option value="">Catalog value</option>
        <option value="true">Yes</option>
        <option value="false">No</option>
      </select>
    </label>
  );
}

/**
 * Routing settings: strict zero-cost, session affinity, auto/rules,
 * admission lanes, account/session pools, and capability overrides.
 * Everything is off/empty by default on the server.
 */
export function RoutingSettingsSection() {
  const toast = useToast();
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState("");

  const [strictZeroCost, setStrictZeroCost] = useState(false);
  const [strictEnv, setStrictEnv] = useState(false);
  const [effectiveStrict, setEffectiveStrict] = useState(false);
  const [sessionAffinity, setSessionAffinity] = useState(false);
  const [affinityTtl, setAffinityTtl] = useState(1800);
  const [defaultPool, setDefaultPool] = useState("");
  const [rulesText, setRulesText] = useState("");

  const [admission, setAdmission] = useState<AdmissionConfig>({
    enabled: false, interactive: 8, batch: 4, background: 2, total: 0, queueWaitMs: 30000,
  });
  const [admissionStats, setAdmissionStats] = useState<{ running: Record<string, number>; queued: Record<string, number> } | null>(null);

  const [pools, setPools] = useState<RoutingPool[]>([]);
  const [poolName, setPoolName] = useState("");
  const [poolKind, setPoolKind] = useState("account");
  const [poolMembers, setPoolMembers] = useState("");
  const [poolStrategy, setPoolStrategy] = useState("round-robin");
  const [poolUnhealthy, setPoolUnhealthy] = useState("");
  const [poolPick, setPoolPick] = useState("");

  const [overrides, setOverrides] = useState<Record<string, CapabilityOverride>>({});
  const [overrideModel, setOverrideModel] = useState("");
  const [overrideContext, setOverrideContext] = useState("");
  const [overrideReasoning, setOverrideReasoning] = useState<Tri>("");
  const [overrideInputPrice, setOverrideInputPrice] = useState("");
  const [overrideOutputPrice, setOverrideOutputPrice] = useState("");
  const [overrideTools, setOverrideTools] = useState<Tri>("");
  const [overrideVision, setOverrideVision] = useState<Tri>("");

  async function load() {
    setLoading(true);
    const [settings, adm, poolList, overrideList] = await Promise.allSettled([
      getRoutingSettings(),
      getAdmission(),
      listRoutingPools(),
      listCapabilityOverrides(),
    ]);
    const failures: string[] = [];
    if (settings.status === "fulfilled") {
      const value = settings.value;
      setStrictZeroCost(value.settings.strictZeroCost);
      setStrictEnv(value.strictZeroCostEnv);
      setEffectiveStrict(value.effectiveStrictZeroCost);
      setSessionAffinity(value.settings.sessionAffinity);
      setAffinityTtl(value.settings.affinityTtlSeconds);
      setDefaultPool(value.settings.defaultSessionPool ?? "");
      setRulesText(value.settings.rules?.length ? JSON.stringify(value.settings.rules, null, 2) : "");
    } else failures.push(settings.reason instanceof Error ? settings.reason.message : "routing settings unavailable");
    if (adm.status === "fulfilled") {
      setAdmission(adm.value.admission);
      setAdmissionStats(adm.value.stats);
    } else failures.push(adm.reason instanceof Error ? adm.reason.message : "admission unavailable");
    if (poolList.status === "fulfilled") setPools(poolList.value.pools ?? []);
    else failures.push(poolList.reason instanceof Error ? poolList.reason.message : "pools unavailable");
    if (overrideList.status === "fulfilled") setOverrides(overrideList.value.overrides ?? {});
    else failures.push(overrideList.reason instanceof Error ? overrideList.reason.message : "capability overrides unavailable");
    setError(failures.join(" · "));
    setLoading(false);
  }

  useEffect(() => {
    void load();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  async function run(key: string, action: () => Promise<void>, done: string) {
    setBusy(key);
    setError("");
    try {
      await action();
      toast(done);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not save");
    } finally {
      setBusy("");
    }
  }

  function onSaveSettings(event: FormEvent) {
    event.preventDefault();
    void run("settings", async () => {
      const saved = await saveRoutingSettings({
        strictZeroCost,
        sessionAffinity,
        affinityTtlSeconds: affinityTtl,
        defaultSessionPool: defaultPool,
        rules: parseRules(rulesText),
      });
      setStrictEnv(saved.strictZeroCostEnv);
      setEffectiveStrict(saved.effectiveStrictZeroCost);
    }, "Routing settings saved");
  }

  function setLane(lane: "interactive" | "batch" | "background", value: number) {
    setAdmission((prev) =>
      lane === "interactive" ? { ...prev, interactive: value }
      : lane === "batch" ? { ...prev, batch: value }
      : { ...prev, background: value },
    );
  }

  function onSaveAdmission(event: FormEvent) {
    event.preventDefault();
    void run("admission", async () => {
      const saved = await saveAdmission(admission);
      setAdmission(saved.admission);
      setAdmissionStats(saved.stats);
    }, "Admission saved");
  }

  function onSavePool(event: FormEvent) {
    event.preventDefault();
    void run("pool", async () => {
      const saved = await saveRoutingPool(poolName.trim(), {
        kind: poolKind,
        members: lines(poolMembers),
        strategy: poolStrategy,
        unhealthy: lines(poolUnhealthy),
      });
      setPools(saved.pools ?? []);
      setPoolName("");
      setPoolMembers("");
      setPoolUnhealthy("");
    }, "Pool saved");
  }

  function editPool(pool: RoutingPool) {
    setPoolName(pool.name);
    setPoolKind(pool.kind);
    setPoolMembers(pool.members.join("\n"));
    setPoolStrategy(pool.strategy);
    setPoolUnhealthy((pool.unhealthy ?? []).join("\n"));
  }

  function onSaveOverride(event: FormEvent) {
    event.preventDefault();
    const body: CapabilityOverride = {
      ...(overrideContext.trim() ? { context: num(overrideContext) } : {}),
      ...(untri(overrideReasoning) !== undefined ? { reasoning: untri(overrideReasoning) } : {}),
      ...(overrideInputPrice.trim() ? { inputPrice: num(overrideInputPrice) } : {}),
      ...(overrideOutputPrice.trim() ? { outputPrice: num(overrideOutputPrice) } : {}),
      ...(untri(overrideTools) !== undefined ? { tools: untri(overrideTools) } : {}),
      ...(untri(overrideVision) !== undefined ? { vision: untri(overrideVision) } : {}),
    };
    void run("override", async () => {
      const saved = await saveCapabilityOverride(overrideModel.trim(), body);
      setOverrides(saved.overrides ?? {});
      setOverrideModel("");
      setOverrideContext("");
      setOverrideReasoning("");
      setOverrideInputPrice("");
      setOverrideOutputPrice("");
      setOverrideTools("");
      setOverrideVision("");
    }, "Capability override saved");
  }

  function editOverride(modelId: string, override: CapabilityOverride) {
    setOverrideModel(modelId);
    setOverrideContext(override.context === undefined ? "" : String(override.context));
    setOverrideReasoning(tri(override.reasoning));
    setOverrideInputPrice(override.inputPrice === undefined ? "" : String(override.inputPrice));
    setOverrideOutputPrice(override.outputPrice === undefined ? "" : String(override.outputPrice));
    setOverrideTools(tri(override.tools));
    setOverrideVision(tri(override.vision));
  }

  if (loading) return <LoadingBlock label="Loading routing settings…" />;

  const poolNames = pools.map((pool) => pool.name);
  const lanes = ["interactive", "batch", "background"] as const;

  return (
    <div className="page-stack">
      <ErrorNote>{error}</ErrorNote>

      <form onSubmit={onSaveSettings} className={card}>
        <div>
          <h2 className={heading}>Routing settings</h2>
          <p className={hint}>Cost, session, and auto/rules behaviour.</p>
        </div>
        <Check
          title="Strict zero-cost"
          detail={`Only zero-price models answer; otherwise the request fails.${strictEnv ? " Forced on by WOWROUTER_STRICT_ZERO_COST." : ""}${effectiveStrict && !strictZeroCost ? " Currently effective on." : ""}`}
          checked={strictZeroCost}
          onChange={setStrictZeroCost}
        />
        <Check
          title="Session affinity"
          detail="Keep a session on its last model while available (session header or user field)."
          checked={sessionAffinity}
          onChange={setSessionAffinity}
        />
        <div className="form-grid grid gap-3 sm:grid-cols-2">
          <label className={label}>
            Affinity TTL (seconds, 10–604800)
            <input type="number" min={10} max={604800} value={affinityTtl} onChange={(event) => setAffinityTtl(num(event.target.value))} className={field} />
          </label>
          <label className={label}>
            Default session pool
            <select value={defaultPool} onChange={(event) => setDefaultPool(event.target.value)} className={select}>
              <option value="">None</option>
              {defaultPool && !poolNames.includes(defaultPool) && <option value={defaultPool}>{defaultPool} (missing)</option>}
              {pools.map((pool) => (
                <option key={pool.name} value={pool.name}>{pool.name} ({pool.kind})</option>
              ))}
            </select>
          </label>
        </div>
        <label className={label}>
          auto/rules rules (JSON array, first match wins)
          <textarea
            value={rulesText}
            onChange={(event) => setRulesText(event.target.value)}
            rows={4}
            placeholder={'[{"when":{"queryContains":"code"},"prefer":"reasoning"},{"when":{},"prefer":"cheapest"}]'}
            className={area}
          />
          <span className="hint mt-1 block">
            when: minContext, reasoning, queryContains, maxInputPrice · prefer: cheapest, fastest, largest-context, reasoning. Empty when = catch-all.
          </span>
        </label>
        <div className="toolbar"><button type="submit" disabled={busy === "settings"} className={button}>Save routing settings</button></div>
      </form>

      <form onSubmit={onSaveAdmission} className={card}>
        <div>
          <h2 className={heading}>Admission lanes</h2>
          <p className={hint} title="Clients pick a lane with the X-WowRouter-Lane header (interactive, batch, or background; anything else is interactive). Queued interactive work is admitted ahead of batch and background; running work is never interrupted.">
            Per-lane concurrency caps via X-WowRouter-Lane; 0 = unlimited.
          </p>
        </div>
        <Check title="Admission on" detail="Over-cap requests queue until a slot frees or the wait expires." checked={admission.enabled} onChange={(next) => setAdmission({ ...admission, enabled: next })} />
        <div className="grid gap-3 sm:grid-cols-3">
          {lanes.map((lane) => (
            <label key={lane} className={label}>
              {lane} cap
              <input
                type="number" min={0} max={10000} value={admission[lane]}
                onChange={(event) => setLane(lane, num(event.target.value))}
                className={field}
              />
              {admissionStats && (
                <span className="hint mt-1 block tabular-nums">
                  running {admissionStats.running[lane] ?? 0} · queued {admissionStats.queued[lane] ?? 0}
                </span>
              )}
            </label>
          ))}
          <label className={label}>
            Total cap (0 = sum of lanes)
            <input type="number" min={0} max={10000} value={admission.total} onChange={(event) => setAdmission({ ...admission, total: num(event.target.value) })} className={field} />
          </label>
          <label className={label}>
            Queue wait (ms)
            <input type="number" min={0} max={600000} value={admission.queueWaitMs} onChange={(event) => setAdmission({ ...admission, queueWaitMs: num(event.target.value) })} className={field} />
          </label>
        </div>
        <div className="toolbar flex flex-wrap gap-2">
          <button type="submit" disabled={busy === "admission"} className={button}>Save admission</button>
          <button type="button" className={ghost} onClick={() => void load()}>Refresh</button>
        </div>
      </form>

      <section className={card}>
        <div>
          <h2 className={heading}>Pools</h2>
          <p className={hint} title="A combo can pin an account pool by name; the default session pool above applies to sessions. Unhealthy members are skipped.">
            Named account or session ids, picked round-robin or least-used.
          </p>
        </div>
        {pools.length === 0 ? (
          <p className="empty-state">No pools yet — add one below.</p>
        ) : (
          <ul className="divide-y divide-gray-100 dark:divide-gray-800">
            {pools.map((pool) => (
              <li key={pool.name} className="flex flex-wrap items-start justify-between gap-3 py-3">
                <div className="min-w-0 flex-1">
                  <p className="flex flex-wrap items-center gap-2 text-sm font-medium text-gray-900 dark:text-white">
                    <span className="break-words">{pool.name}</span>
                    <span className="badge">{pool.kind}</span>
                    <span className="badge">{pool.strategy}</span>
                  </p>
                  <p className="mt-1 font-mono text-xs break-all text-gray-500">
                    {pool.members.join(", ")}
                    {pool.unhealthy?.length ? ` · unhealthy: ${pool.unhealthy.join(", ")}` : ""}
                  </p>
                </div>
                <div className="flex shrink-0 flex-wrap items-center gap-1">
                  <button
                    type="button" className="btn-ghost"
                    onClick={() => void run(`pick-${pool.name}`, async () => {
                      const picked = await selectRoutingPoolMember(pool.name);
                      setPoolPick(`${picked.pool} → ${picked.member}`);
                    }, "Pool member picked")}
                  >
                    Pick next
                  </button>
                  <button type="button" className="btn-ghost" onClick={() => editPool(pool)}>Edit</button>
                  <DangerButton
                    label="Delete" title={`Delete pool ${pool.name}?`}
                    body="Combos or settings naming this pool will stop resolving it."
                    onConfirm={async () => {
                      const saved = await deleteRoutingPool(pool.name);
                      setPools(saved.pools ?? []);
                    }}
                  />
                </div>
              </li>
            ))}
          </ul>
        )}
        {poolPick && <p className="hint">Last pick: <span className="font-mono break-all">{poolPick}</span></p>}
        <form onSubmit={onSavePool} className="space-y-3 border-t border-gray-100 pt-4 dark:border-gray-800">
          <div className="grid gap-3 sm:grid-cols-3">
            <label className={label}>
              Name
              <input value={poolName} onChange={(event) => setPoolName(event.target.value)} placeholder="team-a" className={field} />
              <span className="hint mt-1 block">Lowercase letters, digits, - or _.</span>
            </label>
            <label className={label}>
              Kind
              <select value={poolKind} onChange={(event) => setPoolKind(event.target.value)} className={select}>
                <option value="account">Account</option>
                <option value="session">Session</option>
              </select>
            </label>
            <label className={label}>
              Strategy
              <select value={poolStrategy} onChange={(event) => setPoolStrategy(event.target.value)} className={select}>
                <option value="round-robin">Round robin</option>
                <option value="least-used">Least used</option>
              </select>
            </label>
          </div>
          <label className={label}>
            Members (one per line)
            <textarea value={poolMembers} onChange={(event) => setPoolMembers(event.target.value)} rows={3} placeholder={"account-id-1\naccount-id-2"} className={area} />
          </label>
          <label className={label}>
            Unhealthy members (one per line, skipped)
            <textarea value={poolUnhealthy} onChange={(event) => setPoolUnhealthy(event.target.value)} rows={2} className={area} />
          </label>
          <div className="toolbar"><button type="submit" disabled={busy === "pool" || !poolName.trim() || !poolMembers.trim()} className={button}>Save pool</button></div>
        </form>
      </section>

      <section className={card}>
        <div>
          <h2 className={heading}>Capability overrides</h2>
          <p className={hint} title="Ranking (auto, eco, rules, and friends) reads the overridden facts.">
            Patch catalog facts for one model; empty fields keep the catalog value.
          </p>
        </div>
        {Object.keys(overrides).length === 0 ? (
          <p className="empty-state">No overrides yet — add one below.</p>
        ) : (
          <ul className="divide-y divide-gray-100 dark:divide-gray-800">
            {Object.entries(overrides).map(([modelId, override]) => (
              <li key={modelId} className="flex flex-wrap items-start justify-between gap-3 py-3">
                <div className="min-w-0 flex-1">
                  <p className="font-mono text-xs break-all text-brand-500">{modelId}</p>
                  <p className="mt-1 text-xs break-words text-gray-500">{overrideSummary(override) || "no fields set"}</p>
                </div>
                <div className="flex shrink-0 flex-wrap items-center gap-1">
                  <button type="button" className="btn-ghost" onClick={() => editOverride(modelId, override)}>Edit</button>
                  <DangerButton
                    label="Delete" title={`Delete override for ${modelId}?`}
                    body="The catalog facts apply again."
                    onConfirm={async () => {
                      const saved = await deleteCapabilityOverride(modelId);
                      setOverrides(saved.overrides ?? {});
                    }}
                  />
                </div>
              </li>
            ))}
          </ul>
        )}
        <form onSubmit={onSaveOverride} className="space-y-3 border-t border-gray-100 pt-4 dark:border-gray-800">
          <label className={label}>
            Model id
            <input value={overrideModel} onChange={(event) => setOverrideModel(event.target.value)} placeholder="provider/model" className={field} />
          </label>
          <div className="grid gap-3 sm:grid-cols-3">
            <label className={label}>
              Context (tokens)
              <input type="number" min={0} value={overrideContext} onChange={(event) => setOverrideContext(event.target.value)} placeholder="Catalog value" className={field} />
            </label>
            <label className={label}>
              Input price ($ / 1M)
              <input type="number" min={0} step="any" value={overrideInputPrice} onChange={(event) => setOverrideInputPrice(event.target.value)} placeholder="Catalog value" className={field} />
            </label>
            <label className={label}>
              Output price ($ / 1M)
              <input type="number" min={0} step="any" value={overrideOutputPrice} onChange={(event) => setOverrideOutputPrice(event.target.value)} placeholder="Catalog value" className={field} />
            </label>
            <TriSelect title="Reasoning" value={overrideReasoning} onChange={setOverrideReasoning} />
            <TriSelect title="Tools" value={overrideTools} onChange={setOverrideTools} />
            <TriSelect title="Vision" value={overrideVision} onChange={setOverrideVision} />
          </div>
          <div className="toolbar"><button type="submit" disabled={busy === "override" || !overrideModel.trim()} className={button}>Save override</button></div>
        </form>
      </section>
    </div>
  );
}

function overrideSummary(override: CapabilityOverride) {
  const parts: string[] = [];
  if (override.context !== undefined) parts.push(`context ${override.context}`);
  if (override.reasoning !== undefined) parts.push(`reasoning ${override.reasoning ? "yes" : "no"}`);
  if (override.inputPrice !== undefined) parts.push(`input $${override.inputPrice}/1M`);
  if (override.outputPrice !== undefined) parts.push(`output $${override.outputPrice}/1M`);
  if (override.tools !== undefined) parts.push(`tools ${override.tools ? "yes" : "no"}`);
  if (override.vision !== undefined) parts.push(`vision ${override.vision ? "yes" : "no"}`);
  return parts.join(" · ");
}
