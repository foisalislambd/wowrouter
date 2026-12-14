import { PanelPageHeader } from "@/components/layout/panel-page-header";
import { useToast } from "@/components/ui/feedback";
import { ModalityFlow } from "@/components/modalities";
import { ProviderMark } from "@/components/provider-mark";
import {
  createAccount,
  deleteAccount,
  formatPrice,
  formatTokens,
  getProvider,
  listAccounts,
  listProviderModels,
  loadProviderModels,
  pollDeviceLogin,
  setModelActive,
  finishBrowserLogin,
  discoverProviderCredentials,
  importProviderCredentials,
  localProviderStatus,
  startBrowserLogin,
  startDeviceLogin,
  testProvider,
  providerHealth,
  updateAccount,
  updateProvider,
  type Model,
  type Provider,
  type LocalProviderStatus,
  type ProviderAccount,
} from "@/lib/api";
import { connectKindLabel, friendlyProviderError, providerGuide } from "@/lib/provider-guides";
import { providersListPath, readModelSearch, writeModelSearch } from "@/lib/provider-list-view";
import { ArrowLeft, ExternalLink, Search, X } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { Link, useParams } from "react-router-dom";

const MODEL_PAGE = 24;

export default function ProviderPage() {
  const { slug = "" } = useParams();
  const toast = useToast();
  const [provider, setProvider] = useState<Provider | null>(null);
  const [health, setHealth] = useState<{ requests: number; errors: number; avgLatencyMs: number } | null>(null);
  const [models, setModels] = useState<Model[]>([]);
  const [modelTotal, setModelTotal] = useState(0);
  const [modelsLoading, setModelsLoading] = useState(true);
  const [modelsPaging, setModelsPaging] = useState(false);
  const remembered = useRef(readModelSearch(slug));
  const restoreModelScroll = useRef(remembered.current.scroll);
  const [query, setQuery] = useState(remembered.current.q);
  const [debounced, setDebounced] = useState(remembered.current.q);
  const [modelReload, setModelReload] = useState(0);
  const [baseUrl, setBaseUrl] = useState("");
  const [strategy, setStrategy] = useState("fill-first");
  const [accounts, setAccounts] = useState<ProviderAccount[]>([]);
  const [accountName, setAccountName] = useState("");
  const [accountKey, setAccountKey] = useState("");
  const [enabled, setEnabled] = useState(false);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const [busy, setBusy] = useState(false);
  const [clientId, setClientId] = useState("");
  const [headerText, setHeaderText] = useState("");
  const [device, setDevice] = useState<{ userCode: string; verificationUri: string } | null>(null);
  const [pasteLogin, setPasteLogin] = useState(false);
  const [callbackURL, setCallbackURL] = useState("");
  const [testPrompt, setTestPrompt] = useState("Say hello in one short sentence.");
  const [localStatus, setLocalStatus] = useState<LocalProviderStatus | null>(null);
  const [localChecked, setLocalChecked] = useState(false);
  const bottomRef = useRef<HTMLDivElement>(null);
  const generation = useRef(0);

  useEffect(() => {
    let cancel = false;
    getProvider(slug)
      .then((nextProvider) => {
        if (cancel) return;
        setProvider(nextProvider);
        setBaseUrl(nextProvider.slug === "gcore" && nextProvider.baseUrl.includes("<") ? "" : nextProvider.baseUrl);
        setStrategy(nextProvider.accountStrategy || "fill-first");
        setEnabled(nextProvider.enabled);
        setHeaderText(nextProvider.customHeaders ? JSON.stringify(nextProvider.customHeaders, null, 2) : "");
        providerHealth(slug).then(setHealth).catch(() => setHealth(null));
      })
      .catch((err: Error) => {
        if (!cancel) setError(err.message);
      });
    return () => {
      cancel = true;
    };
  }, [slug]);

  const guide = providerGuide(provider);

  useEffect(() => {
    if (!provider || providerGuide(provider)?.kind !== "local") return;
    let cancel = false;
    localProviderStatus(slug)
      .then((status) => { if (!cancel) setLocalStatus(status); })
      .catch(() => { if (!cancel) setLocalStatus(null); })
      .finally(() => { if (!cancel) setLocalChecked(true); });
    return () => { cancel = true; };
  }, [provider, slug]);

  useEffect(() => {
    let cancel = false;
    listAccounts(slug)
      .then((page) => {
        if (!cancel) setAccounts(page.accounts);
      })
      .catch((err: Error) => {
        if (!cancel) setError(err.message);
      });
    return () => {
      cancel = true;
    };
  }, [slug, provider?.accountCount]);

  useEffect(() => {
    const next = readModelSearch(slug);
    remembered.current = next;
    setQuery(next.q);
    setDebounced(next.q);
  }, [slug]);

  useEffect(() => {
    const current = readModelSearch(slug);
    if (current.q !== debounced) restoreModelScroll.current = 0;
    writeModelSearch(slug, debounced, current.q === debounced ? current.scroll : 0);
    const main = document.querySelector("main");
    if (!main) return;
    const onScroll = () => writeModelSearch(slug, debounced, main.scrollTop);
    main.addEventListener("scroll", onScroll, { passive: true });
    return () => main.removeEventListener("scroll", onScroll);
  }, [debounced, slug]);

  useEffect(() => {
    const timer = window.setTimeout(() => setDebounced(query.trim()), 200);
    return () => window.clearTimeout(timer);
  }, [query]);

  useEffect(() => {
    const request = ++generation.current;
    setModelsLoading(true);
    setModelsPaging(false);
    listProviderModels(slug, { q: debounced, limit: MODEL_PAGE, offset: 0 })
      .then((page) => {
        if (generation.current !== request) return;
        setModels(page.models);
        setModelTotal(page.total);
      })
      .catch((err: Error) => {
        if (generation.current === request) setError(err.message);
      })
      .finally(() => {
        if (generation.current !== request) return;
        setModelsLoading(false);
      });
  }, [slug, debounced, modelReload]);

  useEffect(() => {
    const top = restoreModelScroll.current;
    if (!top || modelsLoading || models.length === 0) return;
    const main = document.querySelector("main");
    if (!main) return;
    const frame = requestAnimationFrame(() => {
      if (restoreModelScroll.current <= 0) return;
      main.scrollTop = restoreModelScroll.current;
      if (main.scrollTop > 0) restoreModelScroll.current = 0;
    });
    return () => cancelAnimationFrame(frame);
  }, [modelsLoading, models.length]);

  useEffect(() => {
    const node = bottomRef.current;
    if (!node || modelsLoading || models.length === 0 || models.length >= modelTotal) return;
    const root = node.closest("main");
    const request = generation.current;
    let started = false;
    const observer = new IntersectionObserver(
      (entries) => {
        if (started || !entries.some((entry) => entry.isIntersecting)) return;
        started = true;
        observer.disconnect();
        setModelsPaging(true);
        listProviderModels(slug, { q: debounced, limit: MODEL_PAGE, offset: models.length })
          .then((page) => {
            if (generation.current !== request) return;
            setModels((current) => appendModels(current, page.models));
            setModelTotal(page.total);
          })
          .catch((err: Error) => {
            if (generation.current === request) setError(err.message);
          })
          .finally(() => {
            if (generation.current === request) setModelsPaging(false);
          });
      },
      { root, rootMargin: "280px" },
    );
    observer.observe(node);
    return () => observer.disconnect();
  }, [debounced, modelTotal, models.length, modelsLoading, slug]);

  async function save() {
    setBusy(true);
    setError("");
    setNotice("");
    try {
      let customHeaders: Record<string, string> | undefined;
      const trimmedHeaders = headerText.trim();
      if (trimmedHeaders) {
        const parsed = JSON.parse(trimmedHeaders) as Record<string, string>;
        if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) throw new Error("Custom headers must be a JSON object");
        customHeaders = parsed;
      } else {
        customHeaders = {};
      }
      const next = await updateProvider(slug, { baseUrl, enabled, accountStrategy: strategy, customHeaders });
      setProvider(next);
      setNotice("Saved.");
      toast("Provider saved");
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not save");
    } finally {
      setBusy(false);
    }
  }

  async function test() {
    setBusy(true);
    setError("");
    setNotice("");
    if (slug === "gcore" && (!baseUrl.trim() || baseUrl.includes("<"))) {
      setBusy(false);
      setError("Copy the deployment host from the Gcore console and paste it in Deployment host. It looks like https://model-DEPLOYMENT-PROJECT-ACCOUNT.ai.gcore.dev/v1. WowRouter does not ship a default host.");
      return;
    }
    try {
      const result = await testProvider(slug, { baseUrl, accountId: accounts.find((account) => account.enabled)?.id, prompt: testPrompt.trim() || undefined });
      const message = result.reply
        ? `Key works. ${result.upstreamModels ?? 0} catalog models. Reply: ${result.reply}`
        : typeof result.upstreamModels === "number"
          ? `Key works. The provider listed ${result.upstreamModels} models.`
          : "The provider answered.";
      setNotice(message);
      toast(message);
    } catch (err) {
      setError(friendlyProviderError(err instanceof Error ? err.message : "Connection failed", provider));
    } finally {
      setBusy(false);
    }
  }

  async function importCredentials() {
    setBusy(true);
    setError("");
    setNotice("");
    try {
      const found = await discoverProviderCredentials(slug);
      if (!found.candidates?.length) {
        setNotice(found.error || "No Zed keychain credentials found on this computer.");
        return;
      }
      const names = found.candidates.map((candidate) => `${candidate.provider} (${candidate.account || candidate.service})`).join(", ");
      if (!window.confirm(`Import ${found.candidates.length} credential(s) from the Zed keychain?\n${names}`)) {
        setNotice("Import cancelled. Nothing was saved.");
        return;
      }
      const result = await importProviderCredentials(slug, found.candidates);
      setProvider(await getProvider(slug));
      setAccounts((await listAccounts(slug)).accounts);
      setNotice(result.error || `Imported ${result.count} credential(s) onto: ${(result.providers ?? []).join(", ")}.`);
    } catch (err) {
      setError(friendlyProviderError(err instanceof Error ? err.message : "Import failed", provider));
    } finally {
      setBusy(false);
    }
  }

  async function loadModels() {
    setBusy(true);
    setError("");
    setNotice("");
    try {
      const result = await loadProviderModels(slug, { baseUrl });
      const nextProvider = await getProvider(slug);
      setProvider(nextProvider);
      setModelReload((current) => current + 1);
      setNotice(`Loaded ${result.models} models.`);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not load models");
    } finally {
      setBusy(false);
    }
  }

  async function signIn() {
    setBusy(true);
    setError("");
    setNotice("");
    try {
      if (provider?.oauthFlow === "pkce") {
        const started = await startBrowserLogin(slug, clientId.trim());
        setPasteLogin(Boolean(started.paste));
        window.open(started.url, "_blank", "noopener,noreferrer");
        setNotice(started.paste
          ? "Finish sign-in in the new tab, then paste the callback URL below."
          : "Finish sign-in in the new tab. WowRouter saves the token when the provider redirects back.");
        return;
      }
      const started = await startDeviceLogin(slug, clientId.trim());
      setDevice({ userCode: started.userCode, verificationUri: started.verificationUri });
      setNotice("Open the verification page, enter the code, then choose I've signed in.");
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not start sign-in");
    } finally {
      setBusy(false);
    }
  }

  async function finishPaste() {
    setBusy(true);
    setError("");
    setNotice("");
    try {
      const value = callbackURL.trim();
      await finishBrowserLogin(slug, value.includes("://") ? { callback: value } : { code: value });
      setPasteLogin(false);
      setCallbackURL("");
      setProvider(await getProvider(slug));
      setNotice("Signed in. The token is encrypted on this computer.");
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not finish sign-in");
    } finally {
      setBusy(false);
    }
  }

  async function finishSignIn() {
    setBusy(true);
    setError("");
    setNotice("");
    try {
      const result = await pollDeviceLogin(slug);
      if (result.pending) {
        setNotice("Still waiting for approval. Finish the code in the browser, then try again.");
        return;
      }
      setDevice(null);
      setProvider(await getProvider(slug));
      setAccounts((await listAccounts(slug)).accounts);
      setNotice("Signed in. The access token is encrypted on this computer.");
    } catch (err) {
      setError(err instanceof Error ? err.message : "Sign-in did not finish");
    } finally {
      setBusy(false);
    }
  }

  async function addAccount() {
    if (!accountKey.trim()) {
      setError(credentialLabel(provider) === "API key" ? "Paste an API key." : `Paste a ${credentialLabel(provider).toLowerCase()}.`);
      return;
    }
    setBusy(true);
    setError("");
    setNotice("");
    try {
      await createAccount(slug, {
        name: accountName.trim() || undefined,
        apiKey: accountKey.trim(),
        priority: accounts.length,
      });
      setAccountName("");
      setAccountKey("");
      const nextProvider = await getProvider(slug);
      setProvider(nextProvider);
      setAccounts((await listAccounts(slug)).accounts);
      setNotice("Account added.");
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not add account");
    } finally {
      setBusy(false);
    }
  }

  async function toggleAccount(account: ProviderAccount) {
    setError("");
    try {
      const next = await updateAccount(slug, account.id, { enabled: !account.enabled });
      setAccounts((current) => current.map((item) => (item.id === next.id ? next : item)));
      setProvider(await getProvider(slug));
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not update account");
    }
  }

  async function removeAccount(account: ProviderAccount) {
    setError("");
    setNotice("");
    try {
      await deleteAccount(slug, account.id);
      setAccounts((current) => current.filter((item) => item.id !== account.id));
      setProvider(await getProvider(slug));
      setNotice("Account removed.");
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not remove account");
    }
  }

  async function testAccount(account: ProviderAccount) {
    setBusy(true);
    setError("");
    setNotice("");
    try {
      const result = await testProvider(slug, { baseUrl, accountId: account.id, prompt: testPrompt.trim() || undefined });
      setNotice(result.reply ? `${account.name} works. Reply: ${result.reply}` : `${account.name} works. The provider listed ${result.upstreamModels ?? 0} models.`);
    } catch (err) {
      setError(friendlyProviderError(err instanceof Error ? err.message : "Connection failed", provider));
    } finally {
      setBusy(false);
    }
  }

  async function toggle(model: Model) {
    setError("");
    try {
      const next = await setModelActive(slug, model.upstreamId, !model.active);
      setModels((current) => current.map((item) => (item.id === next.id ? next : item)));
      setProvider((current) =>
        current
          ? {
              ...current,
              activeModels: current.activeModels + (next.active ? 1 : -1),
            }
          : current,
      );
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not update model");
    }
  }

  if (!provider && !error) {
    return <p className="text-sm text-gray-500">Loading provider…</p>;
  }

  return (
    <div>
      <Link to={providersListPath()} className="mb-4 inline-flex items-center gap-1 text-sm font-medium text-gray-500 hover:text-gray-900 dark:hover:text-white">
        <ArrowLeft className="h-4 w-4" />
        Providers
      </Link>
      <PanelPageHeader
        title={provider?.displayName ?? "Provider"}
        leading={provider ? <ProviderMark slug={provider.slug} name={provider.displayName} /> : undefined}
        actions={
          provider?.docsUrl ? (
            <a
              href={provider.docsUrl}
              target="_blank"
              rel="noreferrer"
              className="inline-flex items-center gap-1 rounded-lg border border-gray-200 px-3 py-2 text-sm font-medium text-gray-700 hover:bg-gray-50 dark:border-gray-700 dark:text-gray-200 dark:hover:bg-white/5"
            >
              Docs
              <ExternalLink className="h-3.5 w-3.5" />
            </a>
          ) : null
        }
      />
      {health && (
        <p className="mb-4 text-sm text-gray-500">
          Stored calls: {health.requests} · errors {health.errors} · average latency {health.requests ? `${health.avgLatencyMs} ms` : "—"}
        </p>
      )}
      {provider && (
        <p className="mb-4 flex flex-wrap gap-2 text-xs font-medium tracking-wide uppercase">
          <span className="rounded-full bg-gray-100 px-2 py-0.5 text-gray-600 dark:bg-white/10 dark:text-gray-300">{connectKindLabel(provider)}</span>
          {unofficial(provider) && <span className="py-0.5 text-amber-700 dark:text-amber-300">Unofficial / experimental</span>}
        </p>
      )}
      {error && <p className="mb-4 text-sm text-error-500">{error}</p>}
      {notice && <p className="mb-4 text-sm text-success-600">{notice}</p>}

      <section className="panel-card panel-card-body">
        <div className="grid gap-4 lg:grid-cols-2">
          <label className="block text-sm">
            <span className="font-medium text-gray-700 dark:text-gray-200">
              {provider?.slug === "gcore" ? "Deployment host" : "Base URL"}
              {provider?.slug === "gcore" ? " (required)" : ""}
            </span>
            {provider?.slug === "gcore" && (
              <span className="mt-1 block text-xs leading-5 text-gray-500">
                Copy the host from the Gcore console. It looks like https://model-DEPLOYMENT-PROJECT-ACCOUNT.ai.gcore.dev/v1. There is no default host.
              </span>
            )}
            <input
              value={baseUrl}
              onChange={(event) => setBaseUrl(event.target.value)}
              required={provider?.slug === "gcore"}
              placeholder={provider?.slug === "gcore" ? "https://model-….ai.gcore.dev/v1" : undefined}
              aria-label={provider?.slug === "gcore" ? "Deployment host" : "Base URL"}
              className="mt-1.5 h-10 w-full rounded-lg border border-gray-200 bg-white px-3 font-mono text-sm text-gray-900 outline-none focus:border-brand-400 dark:border-gray-700 dark:bg-white/5 dark:text-white"
            />
          </label>
          <label className="block text-sm">
            <span className="font-medium text-gray-700 dark:text-gray-200">Account order</span>
            <select
              value={strategy}
              onChange={(event) => setStrategy(event.target.value)}
              className="mt-1.5 h-10 w-full rounded-lg border border-gray-200 bg-white px-3 text-sm text-gray-900 outline-none focus:border-brand-400 dark:border-gray-700 dark:bg-white/5 dark:text-white"
            >
              <option value="fill-first">Fill first — use the lowest priority until it fails</option>
              <option value="round-robin">Round robin — spread calls across accounts</option>
            </select>
          </label>
        </div>
        <label className="mt-4 flex items-center gap-2 text-sm text-gray-700 dark:text-gray-200">
          <input type="checkbox" checked={enabled} onChange={(event) => setEnabled(event.target.checked)} />
          Provider enabled
        </label>
        <div className="mt-4 flex flex-wrap gap-2">
          <button type="button" onClick={save} disabled={busy} className="rounded-lg bg-brand-500 px-3 py-2 text-sm font-medium text-white hover:bg-brand-600 disabled:opacity-60">
            Save
          </button>
          <button type="button" onClick={test} disabled={busy} className="rounded-lg border border-gray-200 px-3 py-2 text-sm font-medium text-gray-700 hover:bg-gray-50 disabled:opacity-60 dark:border-gray-700 dark:text-gray-200 dark:hover:bg-white/5">
            Test connection
          </button>
          {canLoadModels(provider?.protocol) && (
            <button type="button" onClick={loadModels} disabled={busy} className="rounded-lg border border-gray-200 px-3 py-2 text-sm font-medium text-gray-700 hover:bg-gray-50 disabled:opacity-60 dark:border-gray-700 dark:text-gray-200 dark:hover:bg-white/5">
              Load models
            </button>
          )}
        </div>
        <label className="mt-4 block text-sm">
          <span className="font-medium text-gray-700 dark:text-gray-200">Test prompt</span>
          <input
            value={testPrompt}
            onChange={(event) => setTestPrompt(event.target.value)}
            className="mt-1.5 h-10 w-full rounded-lg border border-gray-200 bg-white px-3 text-sm text-gray-900 outline-none focus:border-brand-400 dark:border-gray-700 dark:bg-white/5 dark:text-white"
          />
          <span className="mt-1 block text-xs text-gray-500">Test connection sends this short prompt and shows the reply.</span>
        </label>
        <label className="mt-4 block text-sm">
          <span className="font-medium text-gray-700 dark:text-gray-200">Custom headers</span>
          <textarea
            value={headerText}
            onChange={(event) => setHeaderText(event.target.value)}
            rows={4}
            placeholder={'{\n  "X-Title": "WowRouter"\n}'}
            className="mt-1.5 w-full rounded-lg border border-gray-200 bg-white px-3 py-2 font-mono text-sm text-gray-900 outline-none focus:border-brand-400 dark:border-gray-700 dark:bg-white/5 dark:text-white"
          />
          <span className="mt-1 block text-xs text-gray-500">JSON object. These are added to this provider's requests. Built-in headers stay, and a name here replaces that built-in value.</span>
        </label>
      </section>

      {guide && (
        <section className="panel-card panel-card-body mt-6">
          <div className="flex flex-wrap items-center justify-between gap-3">
            <h2 className="text-sm font-semibold text-gray-900 dark:text-white">{guide.title}</h2>
            {guide.siteUrl && (
              <a href={guide.siteUrl} target="_blank" rel="noreferrer" className="inline-flex items-center gap-1 text-sm font-medium text-brand-600 hover:underline">
                Open site <ExternalLink className="h-3.5 w-3.5" />
              </a>
            )}
          </div>
          <ol className="mt-2 list-decimal space-y-1 pl-5 text-sm text-gray-600 dark:text-gray-300">
            {guide.steps.map((step) => (
              <li key={step}>{step}</li>
            ))}
          </ol>
          {guide.kind === "local" && (
            <div className="mt-3 space-y-2 text-sm">
              <p className={localStatus?.installed ? "text-success-600" : "text-gray-600 dark:text-gray-300"}>
                {!localChecked
                  ? "Checking for the local binary…"
                  : localStatus?.installed
                    ? `Found${guide.binary ? ` ${guide.binary}` : ""}${localStatus.path ? ` at ${localStatus.path}` : ""}${localStatus.version ? ` (${localStatus.version})` : ""}${localStatus.loggedIn === false ? " — not signed in yet" : localStatus.loggedIn ? " — signed in" : ""}.`
                    : localStatus
                      ? `Not found on this computer${localStatus.detail ? `: ${localStatus.detail}` : ""}. Install it, sign in, then test again.`
                      : "Could not check for the local binary (server has no local-status endpoint yet). Install and sign in, then use Test connection."}
              </p>
              {guide.installCommand && <p className="font-mono text-xs text-gray-700 dark:text-gray-200">Install: {guide.installCommand}</p>}
              {guide.loginCommand && <p className="font-mono text-xs text-gray-700 dark:text-gray-200">Sign in: {guide.loginCommand}</p>}
              {slug === "zed" && (
                <button type="button" onClick={importCredentials} disabled={busy} className="rounded-lg bg-brand-500 px-3 py-2 text-sm font-medium text-white hover:bg-brand-600 disabled:opacity-60">
                  Import from Zed keychain
                </button>
              )}
            </div>
          )}
          {(guide.kind === "cookie" || guide.kind === "token") && (
            <p className="mt-2 text-xs text-gray-500">Paste it in Accounts below, then Test connection. Driving a signed-in website from this router may violate that site's terms.</p>
          )}
        </section>
      )}

      {(provider?.protocol === "oauth_device" || provider?.oauthFlow === "device" || provider?.oauthFlow === "pkce") && (
        <section className="panel-card panel-card-body mt-6">
          <h2 className="text-sm font-semibold text-gray-900 dark:text-white">{provider?.slug === "github-copilot" || provider?.slug === "ghe-copilot" ? "Sign in with GitHub" : "Sign in"}</h2>
          <p className="mt-2 max-w-3xl text-sm text-gray-600 dark:text-gray-300">
            {provider?.slug === "github-copilot" || provider?.slug === "codex" || provider?.slug === "xai-oauth" || provider?.slug === "kimi-coding" || provider?.slug === "anthropic" || provider?.slug === "antigravity" || provider?.slug === "agy"
              ? "Leave the client id empty. WowRouter uses the same public client as the official CLI. Enter one, or set the provider's environment variable, only when you want a different app."
              : provider?.oauthFlow === "pkce"
                ? "This provider needs its own OAuth client id in the field. After you open sign-in, the provider redirects back to this computer."
                : "Save the enterprise base URL first. Leave the client id empty to use GitHub's published Copilot client, or enter the OAuth app id you created for this enterprise."}
          </p>
          {slug === "kilocode" && (
            <p className="mt-3 rounded-lg border border-amber-200 bg-amber-50 px-3 py-2 text-sm text-amber-800 dark:border-amber-500/30 dark:bg-amber-500/10 dark:text-amber-200">
              Kilo Code has no public OAuth client id. Sign-in here only works if the server has <span className="font-mono text-xs">KILOCODE_OAUTH_CLIENT_ID</span> set (or you enter your own below). The token-paste path in Accounts below always works — use that first.
            </p>
          )}
          <div className="mt-4 flex flex-wrap items-end gap-3">
            <label className="block min-w-64 flex-1 text-sm">
              <span className="font-medium text-gray-700 dark:text-gray-200">OAuth client id</span>
              <input
                value={clientId}
                onChange={(event) => setClientId(event.target.value)}
                placeholder="Iv1.…"
                autoComplete="off"
                className="mt-1.5 h-10 w-full rounded-lg border border-gray-200 bg-white px-3 font-mono text-sm text-gray-900 outline-none focus:border-brand-400 dark:border-gray-700 dark:bg-white/5 dark:text-white"
              />
            </label>
            <button type="button" onClick={signIn} disabled={busy} className="h-10 rounded-lg bg-brand-500 px-3 text-sm font-medium text-white hover:bg-brand-600 disabled:opacity-60">
              {provider?.oauthFlow === "pkce" ? "Open sign-in" : "Start device sign-in"}
            </button>
          </div>
          {pasteLogin && (
            <div className="mt-4">
              <label className="block text-sm">
                <span className="font-medium text-gray-700 dark:text-gray-200">Callback URL or code</span>
                <textarea value={callbackURL} onChange={(event) => setCallbackURL(event.target.value)} rows={3} placeholder="Paste the full URL from the address bar, or the code it contains" className="mt-1.5 w-full rounded-lg border border-gray-200 bg-white px-3 py-2 font-mono text-sm dark:border-gray-700 dark:bg-white/5 dark:text-white" />
              </label>
              <button type="button" onClick={finishPaste} disabled={busy} className="mt-3 rounded-lg border border-gray-200 px-3 py-2 text-sm font-medium text-gray-700 hover:bg-gray-50 disabled:opacity-60 dark:border-gray-700 dark:text-gray-200 dark:hover:bg-white/5">
                Save sign-in
              </button>
            </div>
          )}
          {device && (
            <div className="mt-4 rounded-lg border border-gray-200 p-3 text-sm dark:border-gray-700">
              <p className="text-gray-600 dark:text-gray-300">
                Open{" "}
                <a href={device.verificationUri} target="_blank" rel="noreferrer" className="font-medium text-brand-600 hover:underline">
                  {device.verificationUri}
                </a>{" "}
                and enter this code:
              </p>
              <p className="mt-2 font-mono text-lg tracking-widest text-gray-900 dark:text-white">{device.userCode}</p>
              <button type="button" onClick={finishSignIn} disabled={busy} className="mt-3 rounded-lg border border-gray-200 px-3 py-2 text-sm font-medium text-gray-700 hover:bg-gray-50 disabled:opacity-60 dark:border-gray-700 dark:text-gray-200 dark:hover:bg-white/5">
                I've signed in
              </button>
            </div>
          )}
        </section>
      )}

      {provider?.protocol === "session_token" && !guide && (
        <section className="panel-card panel-card-body mt-6">
          <h2 className="text-sm font-semibold text-gray-900 dark:text-white">Paste an access token</h2>
          <ol className="mt-2 list-decimal space-y-1 pl-5 text-sm text-gray-600 dark:text-gray-300">
            <li>Sign in at copilot.microsoft.com in your browser.</li>
            <li>Open DevTools, then Network, and pick a chat request.</li>
            <li>Copy only the value after Bearer in the Authorization header.</li>
            <li>Paste that token below. Leave the Cookie header alone. The token is encrypted on this computer.</li>
          </ol>
        </section>
      )}

      {provider?.protocol === "executor" && !guide && (
        <section className="panel-card panel-card-body mt-6">
          <h2 className="text-sm font-semibold text-gray-900 dark:text-white">Connect this provider</h2>
          <ol className="mt-2 list-decimal space-y-1 pl-5 text-sm text-gray-600 dark:text-gray-300">
            {executorSteps(provider.slug).map((step) => (
              <li key={step}>{step}</li>
            ))}
          </ol>
          <p className="mt-2 text-sm text-gray-600 dark:text-gray-300">
            Save the credential, then use Test connection. Web-login calls use a Chrome TLS fingerprint. Driving a signed-in website from this router may violate that site's terms.
          </p>
        </section>
      )}

      {provider?.protocol === "unsupported" && !guide && (
        <section className="panel-card panel-card-body mt-6">
          <h2 className="text-sm font-semibold text-gray-900 dark:text-white">No stable session API</h2>
          <p className="mt-2 text-sm text-gray-600 dark:text-gray-300">
            {provider.summary || "This site expects a browser session, a captcha, or a private websocket. Driving a signed-in website from this router may violate that site's terms."}
          </p>
        </section>
      )}

      <section className="panel-card panel-card-body mt-6">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <h2 className="text-sm font-semibold text-gray-900 dark:text-white">Accounts</h2>
          <p className="text-xs text-gray-500">{accounts.length} saved</p>
        </div>
        <div className="mt-4 space-y-2">
          {accounts.length === 0 ? (
            <p className="text-sm text-gray-500">
              {provider?.keyOptional ? "No account yet. This provider can run without one." : "No account yet."}
            </p>
          ) : (
            accounts.map((account) => (
              <div key={account.id} className="flex flex-wrap items-center justify-between gap-3 rounded-lg border border-gray-200 px-3 py-2 dark:border-gray-700">
                <div className="min-w-0">
                  <p className="truncate text-sm font-medium text-gray-900 dark:text-white">{account.name}</p>
                  <p className="mt-1 flex flex-wrap items-center gap-2 text-xs text-gray-500">
                    <label className="inline-flex items-center gap-1">
                      Priority
                      <input
                        type="number"
                        min={0}
                        max={1000}
                        defaultValue={account.priority}
                        key={`${account.id}-${account.priority}`}
                        onBlur={(event) => {
                          const priority = Number(event.target.value);
                          if (!Number.isFinite(priority) || priority === account.priority) return;
                          updateAccount(slug, account.id, { priority })
                            .then((next) => {
                              setAccounts((current) =>
                                current.map((item) => (item.id === next.id ? next : item)).sort((a, b) => a.priority - b.priority || a.createdAt.localeCompare(b.createdAt)),
                              );
                            })
                            .catch((err: Error) => setError(err.message));
                        }}
                        className="h-7 w-16 rounded-md border border-gray-200 bg-white px-2 text-xs text-gray-900 dark:border-gray-700 dark:bg-white/5 dark:text-white"
                      />
                    </label>
                    {account.apiKeyHint ? <span>{account.apiKeyHint}</span> : null}
                    {account.lastUsedAt ? <span>used {account.lastUsedAt.slice(0, 16).replace("T", " ")}</span> : null}
                  </p>
                </div>
                <div className="flex flex-wrap gap-2">
                  <button type="button" onClick={() => toggleAccount(account)} className={`rounded-full px-3 py-1 text-xs font-medium ${account.enabled ? "bg-brand-500 text-white" : "bg-gray-100 text-gray-600 dark:bg-white/10 dark:text-gray-300"}`}>
                    {account.enabled ? "On" : "Off"}
                  </button>
                  <button type="button" onClick={() => testAccount(account)} disabled={busy} className="rounded-lg border border-gray-200 px-3 py-1 text-xs font-medium text-gray-700 disabled:opacity-60 dark:border-gray-700 dark:text-gray-200">
                    Test
                  </button>
                  <button type="button" onClick={() => removeAccount(account)} className="rounded-lg border border-gray-200 px-3 py-1 text-xs font-medium text-gray-700 dark:border-gray-700 dark:text-gray-200">
                    Remove
                  </button>
                </div>
              </div>
            ))
          )}
        </div>
        {guide?.kind === "local" && guide.credentialLabel === "—" ? (
          <p className="mt-4 text-sm text-gray-500">No credential to paste — this provider uses the local app or CLI above.</p>
        ) : (
        <div className="mt-4 grid gap-3 lg:grid-cols-[1fr_1.4fr_auto] lg:items-end">
          <label className="block text-sm">
            <span className="font-medium text-gray-700 dark:text-gray-200">Name</span>
            <input
              value={accountName}
              onChange={(event) => setAccountName(event.target.value)}
              placeholder={`Account ${accounts.length + 1}`}
              className="mt-1.5 h-10 w-full rounded-lg border border-gray-200 bg-white px-3 text-sm text-gray-900 outline-none focus:border-brand-400 dark:border-gray-700 dark:bg-white/5 dark:text-white"
            />
          </label>
          <label className="block text-sm">
            <span className="font-medium text-gray-700 dark:text-gray-200">{credentialLabel(provider)}</span>
            <input
              type="password"
              value={accountKey}
              onChange={(event) => setAccountKey(event.target.value)}
              placeholder={credentialPlaceholder(provider)}
              autoComplete="off"
              className="mt-1.5 h-10 w-full rounded-lg border border-gray-200 bg-white px-3 font-mono text-sm text-gray-900 outline-none focus:border-brand-400 dark:border-gray-700 dark:bg-white/5 dark:text-white"
            />
          </label>
          <button type="button" onClick={addAccount} disabled={busy} className="h-10 rounded-lg bg-brand-500 px-3 text-sm font-medium text-white hover:bg-brand-600 disabled:opacity-60">
            Add account
          </button>
        </div>
        )}
      </section>

      <section className="mt-6">
        <div className="mb-3 flex flex-wrap items-center justify-between gap-3">
          <h2 className="text-sm font-semibold text-gray-900 dark:text-white">Models</h2>
          <label className="relative block w-full sm:w-72">
            <Search className="pointer-events-none absolute top-1/2 left-3 h-4 w-4 -translate-y-1/2 text-gray-400" />
            <input
              type="search"
              value={query}
              onChange={(event) => setQuery(event.target.value)}
              placeholder="Search models"
              className="h-10 w-full rounded-lg border border-gray-200 bg-white pr-9 pl-9 text-sm text-gray-900 outline-none focus:border-brand-400 dark:border-gray-700 dark:bg-white/5 dark:text-white"
            />
            {query && (
              <button
                type="button"
                onClick={() => setQuery("")}
                className="absolute top-1/2 right-2 -translate-y-1/2 rounded-md p-1 text-gray-400 hover:text-gray-700 dark:hover:text-white"
                aria-label="Clear model search"
              >
                <X className="h-3.5 w-3.5" />
              </button>
            )}
          </label>
        </div>
        <p className="mb-3 text-sm text-gray-500">
          {models.length} of {modelTotal}
        </p>
        <div className="panel-card overflow-hidden">
          <div className="overflow-x-auto">
            <table className="w-full table-fixed text-left text-sm">
              <thead className="border-b border-gray-200 text-xs tracking-wide text-gray-500 uppercase dark:border-gray-800">
                <tr>
                  <th className="w-[34%] px-4 py-3 font-medium">Model</th>
                  <th className="w-[26%] px-4 py-3 font-medium">Input → output</th>
                  <th className="w-[14%] px-4 py-3 font-medium">Context</th>
                  <th className="w-[16%] px-4 py-3 font-medium">Price / 1M</th>
                  <th className="w-[10%] px-4 py-3 font-medium">Active</th>
                </tr>
              </thead>
              <tbody>
                {modelsLoading && models.length === 0 ? (
                  <tr>
                    <td colSpan={5} className="px-4 py-6 text-sm text-gray-500">
                      Loading models…
                    </td>
                  </tr>
                ) : models.length === 0 ? (
                  <tr>
                    <td colSpan={5} className="px-4 py-6 text-sm text-gray-500">
                      {debounced ? "No models match that search." : "This provider has no models yet."}
                    </td>
                  </tr>
                ) : null}
                {models.map((model) => {
                  const blurb = modelNote(model.description);
                  return (
                  <tr key={model.id} className="border-b border-gray-100 last:border-0 dark:border-gray-800">
                    <td className="max-w-0 px-4 py-3">
                      <div className="flex min-w-0 items-center gap-2">
                        <p title={model.displayName} className="truncate font-medium text-gray-900 dark:text-white">
                          {model.displayName}
                        </p>
                        {model.kind && model.kind !== "chat" && (
                          <span className="shrink-0 rounded-full bg-gray-100 px-2 py-0.5 text-[10px] font-medium tracking-wide text-gray-500 uppercase dark:bg-white/10 dark:text-gray-300">
                            {model.kind}
                          </span>
                        )}
                      </div>
                      <p title={model.id} className="truncate font-mono text-xs text-gray-500">{model.id}</p>
                      {blurb && (
                        <p title={blurb} className="mt-1 truncate text-xs text-gray-500">
                          {blurb}
                        </p>
                      )}
                    </td>
                    <td className="px-4 py-3">
                      <ModalityFlow inputs={model.inputs} outputs={model.outputs} />
                    </td>
                    <td className="px-4 py-3 text-gray-600 dark:text-gray-300">
                      {formatTokens(model.contextWindow)}
                      <span className="block text-xs text-gray-400">out {formatTokens(model.maxOutputTokens)}</span>
                    </td>
                    <td className="px-4 py-3 text-gray-600 dark:text-gray-300">
                      {model.inputUsdPerMillion || model.outputUsdPerMillion || model.contextWindow ? (
                        <>
                          {formatPrice(model.inputUsdPerMillion)} in
                          <span className="block">{formatPrice(model.outputUsdPerMillion)} out</span>
                        </>
                      ) : (
                        "—"
                      )}
                    </td>
                    <td className="px-4 py-3">
                      <button
                        type="button"
                        aria-pressed={model.active}
                        onClick={() => toggle(model)}
                        className={`rounded-full px-3 py-1 text-xs font-medium ${
                          model.active
                            ? "bg-brand-500 text-white"
                            : "bg-gray-100 text-gray-600 dark:bg-white/10 dark:text-gray-300"
                        }`}
                      >
                        {model.active ? "On" : "Off"}
                      </button>
                    </td>
                  </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        </div>
        <div ref={bottomRef} className="h-8" />
        {modelsPaging && <p className="text-sm text-gray-500">Loading more models…</p>}
      </section>
    </div>
  );
}

function unofficial(provider: Provider) {
  return provider.protocol === "session_token" || provider.protocol === "duck_chat" || provider.summary.startsWith("Unofficial");
}

function canLoadModels(protocol: string | undefined) {
  return protocol === "openai_chat" || protocol === "anthropic" || protocol === "gemini" || protocol === "ollama_chat" || protocol === "cohere_chat";
}

function executorSteps(slug: string) {
  switch (slug) {
    case "cursor":
    case "cursor-api":
      return [
        "In Cursor, copy the account access token.",
        "If the value contains ::, paste only the part after it.",
        "Save it as the API key. Chat calls api2.cursor.sh with Cursor's agent protobuf.",
      ];
    case "kiro":
    case "amazon-q":
      return [
        "Paste the Kiro or Amazon Q access token.",
        "A Builder ID account can be JSON: {\"access_token\":\"…\",\"profileArn\":\"…\"}.",
        "Chat calls generateAssistantResponse and reads the EventStream reply.",
      ];
    case "antigravity":
    case "agy":
      return [
        "Use Sign in with Google above, or paste a token JSON.",
        "Include project_id when you already know the Cloud Code project.",
        "Chat calls cloudcode-pa.googleapis.com streamGenerateContent.",
      ];
    case "grok-web":
      return [
        "Sign in at grok.com.",
        "Copy the request Cookie header from a chat call.",
        "Paste that cookie below. The call goes to grok.com's app-chat API.",
      ];
    case "deepseek-web":
      return [
        "Sign in at chat.deepseek.com.",
        "Copy the bearer token from a chat request.",
        "Paste the token. WowRouter solves the DeepSeekHashV1 proof before completion.",
      ];
    case "claude-web":
      return [
        "Sign in at claude.ai.",
        "Copy the sessionKey cookie, or the whole Cookie header.",
        "Paste it below. Chat uses the claude.ai organizations API.",
      ];
    case "t3-web":
      return [
        "Sign in at t3.chat.",
        "Copy the Cookie header from a chat request.",
        "Paste it below. Chat posts to t3.chat/api/chat.",
      ];
    default:
      return ["Paste the access token or session cookie from the provider.", "Save, then use Test connection."];
  }
}

function credentialLabel(provider: Provider | null) {
  const guide = providerGuide(provider);
  if (guide && guide.credentialLabel !== "—") return guide.credentialLabel;
  if (provider?.protocol === "session_token") return "Access token";
  if (provider?.protocol === "executor" && provider.category === "Web Cookie") return "Session cookie";
  if (provider?.protocol === "executor") return "Access token";
  if (provider?.slug === "sap-ai-core") return "Service key JSON";
  if (provider?.slug === "bedrock") return "AWS access key";
  if (provider?.category === "Web Cookie") return "Session cookie";
  return "API key";
}

function credentialPlaceholder(provider: Provider | null) {
  const guide = providerGuide(provider);
  if (guide?.placeholder) return guide.placeholder;
  if (provider?.protocol === "session_token") return "Paste the bearer token";
  if (provider?.slug === "sap-ai-core") return '{"clientid":"…","clientsecret":"…","url":"…"}';
  if (provider?.slug === "bedrock") return "accessKeyId:secretAccessKey";
  if (provider?.protocol === "executor" && provider.category === "Web Cookie") return "Paste the session cookie or bearer token";
  if (provider?.protocol === "executor") return "Paste the access token";
  if (provider?.category === "Web Cookie") return "Paste the session cookie";
  return "sk-...";
}

function modelNote(description: string) {
  const text = description.trim();
  if (!text || text === "Loaded from the provider." || /^.+ model$/i.test(text)) return "";
  return text;
}

function appendModels(current: Model[], next: Model[]) {
  const seen = new Set(current.map((model) => model.id));
  const added = next.filter((model) => !seen.has(model.id));
  return added.length === 0 ? current : [...current, ...added];
}
