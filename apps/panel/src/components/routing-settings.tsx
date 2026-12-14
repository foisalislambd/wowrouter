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

const field =
  "mt-1 h-10 w-full rounded-lg border border-gray-200 bg-white px-3 text-sm outline-none focus:border-brand-400 dark:border-gray-700 dark:bg-white/5 dark:text-white";
const area =
  "mt-1 w-full rounded-lg border border-gray-200 bg-white px-3 py-2 font-mono text-xs outline-none focus:border-brand-400 dark:border-gray-700 dark:bg-white/5 dark:text-white";
const button = "rounded-lg bg-brand-500 px-4 py-2 text-sm font-medium text-white hover:bg-brand-600 disabled:opacity-60";
const ghost =
  "rounded-lg border border-gray-200 px-3 py-2 text-sm font-medium text-gray-700 hover:bg-gray-50 disabled:opacity-60 dark:border-gray-700 dark:text-gray-200 dark:hover:bg-white/5";
const card = "panel-card panel-card-body mb-4 space-y-3";
const heading = "text-sm font-semibold text-gray-900 dark:text-white";
const hint = "text-sm text-gray-600 dark:text-gray-300";
const label = "block text-sm text-gray-700 dark:text-gray-200";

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
    <label className="flex items-start gap-2 text-sm text-gray-900 dark:text-white">
      <input type="checkbox" checked={checked} onChange={(event) => onChange(event.target.checked)} className="mt-0.5" />
      <span>
        {title}
        <span className="block text-gray-600 dark:text-gray-300">{detail}</span>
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
      <select value={value} onChange={(event) => onChange(event.target.value as Tri)} className={field}>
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
    <div>
      <ErrorNote>{error}</ErrorNote>

      <form onSubmit={onSaveSettings} className={card}>
        <h2 className={heading}>Routing settings</h2>
        <Check
          title="Strict zero-cost"
          detail={`Only zero-price models may answer; a request with no zero-price route fails instead of spending.${strictEnv ? " The WOWROUTER_STRICT_ZERO_COST environment variable forces this on." : ""}${effectiveStrict && !strictZeroCost ? " Currently effective on." : ""}`}
          checked={strictZeroCost}
          onChange={setStrictZeroCost}
        />
        <Check
          title="Session affinity"
          detail="Keep a session (X-WowRouter-Session header, or the request's user field) on the model that answered it last, while it stays available."
          checked={sessionAffinity}
          onChange={setSessionAffinity}
        />
        <div className="grid gap-3 sm:grid-cols-2">
          <label className={label}>
            Affinity TTL (seconds, 10–604800)
            <input type="number" min={10} max={604800} value={affinityTtl} onChange={(event) => setAffinityTtl(num(event.target.value))} className={field} />
          </label>
          <label className={label}>
            Default session pool
            <select value={defaultPool} onChange={(event) => setDefaultPool(event.target.value)} className={field}>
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
          <span className="mt-1 block text-xs text-gray-500">
            when: minContext, reasoning, queryContains, maxInputPrice. prefer: cheapest, fastest, largest-context, or reasoning.
            An empty when is a catch-all. Combos with the rules strategy carry their own rules.
          </span>
        </label>
        <button type="submit" disabled={busy === "settings"} className={button}>Save routing settings</button>
      </form>

      <form onSubmit={onSaveAdmission} className={card}>
        <h2 className={heading}>Admission lanes</h2>
        <p className={hint}>
          Cap concurrent requests per lane. Clients pick a lane with the X-WowRouter-Lane header
          (interactive, batch, or background; anything else is interactive). Queued interactive work is admitted
          ahead of batch and background; running work is never interrupted. A cap of 0 is unlimited.
        </p>
        <Check title="Admission on" detail="Requests over a lane cap queue until a slot frees or the queue wait expires." checked={admission.enabled} onChange={(next) => setAdmission({ ...admission, enabled: next })} />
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
                <span className="mt-1 block text-xs text-gray-500">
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
        <div className="flex gap-2">
          <button type="submit" disabled={busy === "admission"} className={button}>Save admission</button>
          <button type="button" className={ghost} onClick={() => void load()}>Refresh</button>
        </div>
      </form>

      <section className={card}>
        <h2 className={heading}>Pools</h2>
        <p className={hint}>
          A named set of account ids or session ids, picked round-robin or least-used, skipping unhealthy members.
          A combo can pin an account pool by name; the default session pool above applies to sessions.
        </p>
        {pools.length === 0 ? (
          <p className="text-sm text-gray-500">No pools yet. Add one below. Names are lowercase letters, digits, - or _.</p>
        ) : (
          <ul className="divide-y divide-gray-100 dark:divide-gray-800">
            {pools.map((pool) => (
              <li key={pool.name} className="flex flex-wrap items-start justify-between gap-3 py-3">
                <div>
                  <p className="text-sm font-medium text-gray-900 dark:text-white">
                    {pool.name} <span className="text-xs text-gray-500">{pool.kind} · {pool.strategy}</span>
                  </p>
                  <p className="mt-1 font-mono text-xs text-gray-500">
                    {pool.members.join(", ")}
                    {pool.unhealthy?.length ? ` · unhealthy: ${pool.unhealthy.join(", ")}` : ""}
                  </p>
                </div>
                <div className="flex items-center gap-3">
                  <button
                    type="button" className="text-sm text-brand-600"
                    onClick={() => void run(`pick-${pool.name}`, async () => {
                      const picked = await selectRoutingPoolMember(pool.name);
                      setPoolPick(`${picked.pool} → ${picked.member}`);
                    }, "Pool member picked")}
                  >
                    Pick next
                  </button>
                  <button type="button" className="text-sm text-brand-600" onClick={() => editPool(pool)}>Edit</button>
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
        {poolPick && <p className="text-sm text-gray-600 dark:text-gray-300">Last pick: <span className="font-mono text-xs">{poolPick}</span></p>}
        <form onSubmit={onSavePool} className="space-y-3 border-t border-gray-100 pt-3 dark:border-gray-800">
          <div className="grid gap-3 sm:grid-cols-3">
            <label className={label}>
              Name
              <input value={poolName} onChange={(event) => setPoolName(event.target.value)} placeholder="team-a" className={field} />
            </label>
            <label className={label}>
              Kind
              <select value={poolKind} onChange={(event) => setPoolKind(event.target.value)} className={field}>
                <option value="account">Account</option>
                <option value="session">Session</option>
              </select>
            </label>
            <label className={label}>
              Strategy
              <select value={poolStrategy} onChange={(event) => setPoolStrategy(event.target.value)} className={field}>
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
          <button type="submit" disabled={busy === "pool" || !poolName.trim() || !poolMembers.trim()} className={button}>Save pool</button>
        </form>
      </section>

      <section className={card}>
        <h2 className={heading}>Capability overrides</h2>
        <p className={hint}>
          Patch catalog facts for one model id — context, reasoning, prices, tools, vision. Empty fields keep the
          catalog value. Ranking (auto, eco, rules, and friends) reads the overridden facts.
        </p>
        {Object.keys(overrides).length === 0 ? (
          <p className="text-sm text-gray-500">No overrides yet. Add one below, for example when the catalog price or context for a model is wrong.</p>
        ) : (
          <ul className="divide-y divide-gray-100 dark:divide-gray-800">
            {Object.entries(overrides).map(([modelId, override]) => (
              <li key={modelId} className="flex flex-wrap items-start justify-between gap-3 py-3">
                <div>
                  <p className="font-mono text-xs text-brand-500">{modelId}</p>
                  <p className="mt-1 text-xs text-gray-500">{overrideSummary(override) || "no fields set"}</p>
                </div>
                <div className="flex items-center gap-3">
                  <button type="button" className="text-sm text-brand-600" onClick={() => editOverride(modelId, override)}>Edit</button>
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
        <form onSubmit={onSaveOverride} className="space-y-3 border-t border-gray-100 pt-3 dark:border-gray-800">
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
          <button type="submit" disabled={busy === "override" || !overrideModel.trim()} className={button}>Save override</button>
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
