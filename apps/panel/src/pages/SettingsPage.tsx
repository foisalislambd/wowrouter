import { PanelPageHeader } from "@/components/layout/panel-page-header";
import { ConfirmDialog, useToast } from "@/components/ui/feedback";
import { Link } from "react-router-dom";
import { hiddenNavHrefs, panelNavItems, saveHiddenNav } from "@/config/panel.config";
import { RemoteSettingsSection } from "@/components/remote-settings";
import { SafetySettingsSection } from "@/components/safety-settings";
import { GuardrailSettingsSection } from "@/components/guardrail-settings";
import { BackupSettings } from "../components/backup-settings";
import { SecuritySettings } from "../components/security-settings";
import { clearActivity, getDesktop, getSafety, getSession, getSettings, saveDesktop, saveFeatures, saveOIDC, savePanelAuth, type Features, type SafetySettings } from "@/lib/api";
import { useEffect, useState } from "react";
import { LOCALES, isLocaleCode, useI18n } from "@/lib/i18n";

export default function SettingsPage() {
  const { t } = useI18n();
  const [dataDir, setDataDir] = useState("");
  const [address, setAddress] = useState("");
  const [logCount, setLogCount] = useState(0);
  const [osName, setOsName] = useState("");
  const [startWithWindows, setStartWithWindows] = useState(true);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [authOn, setAuthOn] = useState(false);
  const [password, setPassword] = useState("");
  const [confirm, setConfirm] = useState("");
  const [currentPassword, setCurrentPassword] = useState("");
  const [authMessage, setAuthMessage] = useState("");
  const [features, setFeatures] = useState<Features>({ compression: "off", cache: false, cacheTtl: 300, memory: false });
  const [oidcOn, setOidcOn] = useState(false);
  const [issuer, setIssuer] = useState("");
  const [clientId, setClientId] = useState("");
  const [clientSecret, setClientSecret] = useState("");
  const [oidcEmails, setOidcEmails] = useState("");
  const [oidcSubjects, setOidcSubjects] = useState("");
  const [oidcAllowConfigured, setOidcAllowConfigured] = useState(true);
  const [oidcEnvAllow, setOidcEnvAllow] = useState(false);
  const [redirectUrl, setRedirectUrl] = useState("");
  const [confirmClear, setConfirmClear] = useState(false);
  const [safety, setSafety] = useState<SafetySettings | undefined>(undefined);
  const toast = useToast();

  useEffect(() => {
    getSettings()
      .then((result) => {
        setDataDir(result.dataDir);
        setAddress(result.address);
        setLogCount(result.logCount);
        if (result.features) setFeatures(result.features);
        if (result.oidc) {
          setOidcOn(result.oidc.enabled);
          setIssuer(result.oidc.issuer || "");
          setClientId(result.oidc.clientId || "");
          setOidcEmails((result.oidc.allowedEmails || []).join(", "));
          setOidcSubjects((result.oidc.allowedSubjects || []).join(", "));
          setOidcAllowConfigured(Boolean(result.oidc.allowListConfigured));
          setOidcEnvAllow(Boolean(result.oidc.envAllowList));
        }
        setRedirectUrl(result.redirectUrl || "");
      })
      .catch((err: Error) => setError(err.message));
    getSafety()
      .then((result) => setSafety(result.safety))
      .catch(() => setSafety(undefined));
    getDesktop()
      .then((result) => {
        setOsName(result.os);
        setStartWithWindows(result.startWithWindows);
      })
      .catch((err: Error) => setError(err.message));
    getSession()
      .then((result) => setAuthOn(Boolean(result.password)))
      .catch((err: Error) => setError(err.message));
  }, []);

  async function onStartup(next: boolean) {
    setStartWithWindows(next);
    setError("");
    try {
      await saveDesktop(next);
    } catch (err) {
      setStartWithWindows(!next);
      setError(err instanceof Error ? err.message : "Could not save the startup setting");
    }
  }

  async function onAuth(enabled: boolean) {
    setError("");
    setAuthMessage("");
    if (enabled && password !== confirm) {
      setError("The two passwords do not match.");
      return;
    }
    if (enabled && password.length < 8) {
      setError("Use at least 8 characters.");
      return;
    }
    setBusy(true);
    try {
      const result = await savePanelAuth({
        enabled,
        password: enabled ? password : "",
        currentPassword,
      });
      setAuthOn(result.authRequired);
      setPassword("");
      setConfirm("");
      setCurrentPassword("");
      if (result.signedOut) {
        window.dispatchEvent(new Event("wowrouter-auth"));
        return;
      }
      setAuthMessage(result.authRequired ? "Password protection is on." : "Password protection is off.");
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not save the password setting");
    } finally {
      setBusy(false);
    }
  }

  async function onOIDC(enabled: boolean) {
    setBusy(true);
    setError("");
    setAuthMessage("");
    try {
      const split = (value: string) => value.split(/[\s,;]+/).map((v) => v.trim()).filter(Boolean);
      const saved = await saveOIDC({ enabled, issuer, clientId, clientSecret, allowedEmails: split(oidcEmails), allowedSubjects: split(oidcSubjects) });
      setOidcOn(saved.enabled);
      setOidcAllowConfigured(Boolean(saved.allowListConfigured));
      setOidcEnvAllow(Boolean(saved.envAllowList));
      setClientSecret("");
      setAuthMessage(saved.enabled ? "OIDC sign-in is on." : "OIDC sign-in is off.");
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not save OIDC");
    } finally {
      setBusy(false);
    }
  }

  async function onFeatures() {
    setBusy(true);
    setError("");
    try {
      const saved = await saveFeatures(features);
      setFeatures(saved);
      setAuthMessage("Prompt helpers saved.");
      toast("Helpers saved");
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not save prompt helpers");
    } finally {
      setBusy(false);
    }
  }

  async function onClear() {
    setBusy(true);
    setError("");
    try {
      await clearActivity();
      setLogCount(0);
      setConfirmClear(false);
      toast("Logs cleared");
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not clear logs");
    } finally {
      setBusy(false);
    }
  }

  const sections: [string, string][] = [
    ["account", "Account"], ["oidc", "OIDC"], ["helpers", "Helpers"], ["guardrails", "Guardrails"],
    ["language", "Language"], ["safety", "Safety"], ["remote", "Remote"], ["security", "Security"],
    ["backups", "Backups"], ["sidebar", "Sidebar"], ["background", "Background"], ["danger", "Danger zone"],
  ];
  return (
    <div className="page-stack">
      <PanelPageHeader
        title={t("nav.settings")}
        actions={<Link to="/changelog" className="btn-secondary">{t("nav.changelog")}</Link>}
      />
      <nav aria-label="Settings sections" className="sticky top-2 z-10 flex gap-1 overflow-x-auto rounded-xl border border-gray-200 bg-white/90 p-1 backdrop-blur dark:border-gray-800 dark:bg-gray-950/90">
        {sections.map(([id, label]) => (
          <a key={id} href={`#${id}`} className="whitespace-nowrap rounded-lg px-2.5 py-1.5 text-xs font-medium text-gray-600 hover:bg-gray-100 hover:text-gray-900 dark:text-gray-300 dark:hover:bg-white/10 dark:hover:text-white">
            {label}
          </a>
        ))}
      </nav>
      {error && <p className="rounded-lg bg-error-50 px-3 py-2 text-sm text-error-500 dark:bg-error-500/10">{error}</p>}
      {authMessage && <p className="rounded-lg bg-success-50 px-3 py-2 text-sm text-success-600 dark:bg-success-500/10">{authMessage}</p>}

      <section id="account" className="panel-card panel-card-body scroll-mt-20 space-y-4">
        <div className="flex flex-wrap items-center gap-2">
          <h2 className="section-title">Account &amp; password</h2>
          <span className="badge">{authOn ? "Password on" : "Password off"}</span>
        </div>
        <div className="form-grid">
          <div className="rounded-lg bg-gray-50 p-3 dark:bg-white/5">
            <p className="label block">Data folder</p>
            <p className="mt-1 truncate font-mono text-sm" title={dataDir}>{dataDir || "—"}</p>
          </div>
          <div className="rounded-lg bg-gray-50 p-3 dark:bg-white/5">
            <p className="label block">Listen address</p>
            <p className="mt-1 truncate font-mono text-sm" title={address}>{address || "—"}</p>
          </div>
        </div>
        <p className="hint">Off by default (no login on this computer). Turn on before exposing the router; router keys stay separate.</p>
        <div className="form-grid">
          {authOn && (
            <label className="label sm:col-span-2">Current password
              <input type="password" value={currentPassword} onChange={(event) => setCurrentPassword(event.target.value)} placeholder="Current password" className="input mt-1 w-full" />
            </label>
          )}
          <label className="label block">{authOn ? "New password" : "Password"}
            <input type="password" value={password} onChange={(event) => setPassword(event.target.value)} placeholder={authOn ? "New password" : "Password (8+ characters)"} className="input mt-1 w-full" />
          </label>
          <label className="label block">Confirm password
            <input type="password" value={confirm} onChange={(event) => setConfirm(event.target.value)} placeholder="Confirm password" className="input mt-1 w-full" />
          </label>
        </div>
        <div className="flex flex-wrap gap-2">
          <button type="button" onClick={() => onAuth(true)} disabled={busy} className="btn-primary">
            {authOn ? "Change password" : "Turn on password"}
          </button>
          {authOn && (
            <button type="button" onClick={() => onAuth(false)} disabled={busy} className="btn-secondary">Turn off</button>
          )}
        </div>
      </section>

      <section id="oidc" className="panel-card panel-card-body scroll-mt-20 space-y-4">
        <div className="flex flex-wrap items-center gap-2">
          <h2 className="section-title">Sign in with OIDC</h2>
          <span className="badge">{oidcOn ? "On" : "Off"}</span>
        </div>
        <p className="hint">Optional, off by default. Register this redirect URL with your provider:</p>
        <p className="break-all rounded-lg bg-gray-50 px-3 py-2 font-mono text-xs dark:bg-white/5">{redirectUrl || "—"}</p>
        <div className="form-grid">
          <label className="label sm:col-span-2">Issuer URL
            <input value={issuer} onChange={(event) => setIssuer(event.target.value)} placeholder="Issuer URL" className="input mt-1 w-full" />
          </label>
          <label className="label block">Client id
            <input value={clientId} onChange={(event) => setClientId(event.target.value)} placeholder="Client id" className="input mt-1 w-full" />
          </label>
          <label className="label block">Client secret
            <input type="password" value={clientSecret} onChange={(event) => setClientSecret(event.target.value)} placeholder="Client secret" className="input mt-1 w-full" />
          </label>
          <label className="label block">Allowed emails
            <input value={oidcEmails} onChange={(event) => setOidcEmails(event.target.value)} placeholder="Comma separated (or *@domain)" className="input mt-1 w-full" />
          </label>
          <label className="label block">Allowed subjects (sub)
            <input value={oidcSubjects} onChange={(event) => setOidcSubjects(event.target.value)} placeholder="Comma separated" className="input mt-1 w-full" />
          </label>
        </div>
        <p className="hint">Only allow-listed accounts can sign in; at least one email or subject is required{oidcEnvAllow ? " (allow-list also set by environment)" : ""}.</p>
        {oidcOn && !oidcAllowConfigured && (
          <p className="rounded-lg bg-amber-50 px-3 py-2 text-xs text-amber-800 dark:bg-amber-500/10 dark:text-amber-200">
            Warning: OIDC is on with no allow-list — any account this issuer authenticates can sign in. Add allowed emails or subjects.
          </p>
        )}
        <div className="flex flex-wrap gap-2">
          <button type="button" onClick={() => onOIDC(true)} disabled={busy} className="btn-primary">
            {oidcOn ? "Update OIDC" : "Turn on OIDC"}
          </button>
          {oidcOn && (
            <button type="button" onClick={() => onOIDC(false)} disabled={busy} className="btn-secondary">Turn off</button>
          )}
        </div>
      </section>

      <section id="helpers" className="panel-card panel-card-body scroll-mt-20 space-y-4">
        <h2 className="section-title">Prompt helpers</h2>
        <p className="hint">All off by default. Compression rewrites locally, cache stores replies here, memory sends Memory-page notes.</p>
        <div className="form-grid">
          <label className="label block">Compression
            <select value={features.compression || "off"} onChange={(event) => setFeatures({ ...features, compression: event.target.value })} className="select mt-1 w-full">
              <option value="off">Off</option>
              <option value="light">Light — squeeze spaces</option>
              <option value="caveman">Caveman — drop filler words</option>
              <option value="dedup">Dedup — drop repeated lines</option>
              <option value="headroom">Headroom — sidecar on port 8788, local tabular compaction as fallback</option>
              <option value="rtk">RTK — drop shell prompt lines</option>
              <option value="terse">Terse</option>
              <option value="ultra">Ultra</option>
              <option value="llmlingua">LLMLingua — sidecar model, heuristic pruning until configured</option>
              <option value="omniglyph">OmniGlyph — context-as-image sidecar (vision models)</option>
            </select>
          </label>
          <label className="label block">Cache TTL (seconds)
            <input type="number" min={30} max={86400} value={features.cacheTtl} onChange={(event) => setFeatures({ ...features, cacheTtl: Number(event.target.value) })} className="input mt-1 w-full" />
          </label>
          <label className="flex min-h-10 items-center gap-2 text-sm">
            <input type="checkbox" checked={features.cache} onChange={(event) => setFeatures({ ...features, cache: event.target.checked })} className="size-4 shrink-0 accent-brand-500" />
            Response cache
          </label>
          <label className="flex min-h-10 items-center gap-2 text-sm">
            <input type="checkbox" checked={features.memory} onChange={(event) => setFeatures({ ...features, memory: event.target.checked })} className="size-4 shrink-0 accent-brand-500" />
            Memory notes
          </label>
        </div>
        <button type="button" onClick={onFeatures} disabled={busy} className="btn-primary">Save helpers</button>
      </section>

      <section id="guardrails" className="panel-card panel-card-body scroll-mt-20"><GuardrailSettingsSection /></section>
      <LanguageChoice />
      <section id="safety" className="panel-card panel-card-body scroll-mt-20"><SafetySettingsSection initial={safety} /></section>
      <section id="remote" className="panel-card panel-card-body scroll-mt-20"><RemoteSettingsSection /></section>
      <section id="security" className="panel-card panel-card-body scroll-mt-20"><SecuritySettings /></section>
      <section id="backups" className="panel-card panel-card-body scroll-mt-20"><BackupSettings /></section>
      <SidebarChoices />

      <section id="background" className="panel-card panel-card-body scroll-mt-20 space-y-3">
        <h2 className="section-title">Background</h2>
        <p className="hint">The router keeps running after you close the window. Quit it from the tray icon.</p>
        {osName === "windows" ? (
          <label className="flex min-h-10 items-center gap-2 text-sm">
            <input type="checkbox" checked={startWithWindows} onChange={(event) => onStartup(event.target.checked)} className="size-4 shrink-0 accent-brand-500" />
            Start when Windows starts
          </label>
        ) : null}
      </section>

      <section id="danger" className="panel-card panel-card-body scroll-mt-20 space-y-3 border-error-200 dark:border-error-500/30">
        <h2 className="section-title text-error-500">Danger zone</h2>
        <div className="flex flex-wrap items-center justify-between gap-3">
          <p className="text-sm text-gray-600 dark:text-gray-300">{t("settings.requestLogs", { count: logCount })}</p>
          <button type="button" onClick={() => setConfirmClear(true)} disabled={busy || logCount === 0} className="btn-danger">
            {t("settings.clearRequestLogs")}
          </button>
        </div>
      </section>
      <ConfirmDialog open={confirmClear} title="Clear request logs?" body="This deletes every stored call on this computer." confirmLabel="Clear logs" busy={busy} onClose={() => setConfirmClear(false)} onConfirm={onClear} />
    </div>
  );
}

function SidebarChoices() {
  const { t } = useI18n();
  const [hidden, setHidden] = useState<string[]>([]);
  useEffect(() => {
    setHidden([...hiddenNavHrefs()]);
  }, []);
  function toggle(href: string) {
    const next = hidden.includes(href) ? hidden.filter((item) => item !== href) : [...hidden, href];
    setHidden(next);
    saveHiddenNav(next);
  }
  return (
    <section id="sidebar" className="panel-card panel-card-body scroll-mt-20 space-y-3">
      <h2 className="section-title">{t("settings.sidebar")}</h2>
      <p className="hint">{t("settings.sidebarHint")}</p>
      <div className="grid gap-1 sm:grid-cols-2 lg:grid-cols-3">
        {panelNavItems.filter((item) => item.href !== "/settings").map((item) => (
          <label key={item.href} className="flex min-h-10 items-center gap-2 rounded-lg px-2 py-1.5 text-sm hover:bg-gray-50 dark:hover:bg-white/5">
            <input type="checkbox" checked={!hidden.includes(item.href)} onChange={() => toggle(item.href)} className="size-4 shrink-0 accent-brand-500" />
            {t(item.nameKey)}
          </label>
        ))}
      </div>
    </section>
  );
}
function LanguageChoice() {
  const { locale, setLocale, t } = useI18n();
  return (
    <section id="language" className="panel-card panel-card-body scroll-mt-20 space-y-3">
      <h2 className="section-title">{t("settings.language")}</h2>
      <p className="hint">{t("settings.languageHint")}</p>
      <select
        aria-label={t("settings.language")}
        value={locale}
        onChange={(event) => {
          if (isLocaleCode(event.target.value)) setLocale(event.target.value);
        }}
        className="select w-full sm:max-w-xs"
      >
        {LOCALES.map((item) => (
          <option key={item.code} value={item.code}>
            {item.label} ({item.englishName})
          </option>
        ))}
      </select>
    </section>
  );
}
