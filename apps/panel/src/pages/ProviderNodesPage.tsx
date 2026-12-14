import { PanelPageHeader } from "@/components/layout/panel-page-header";
import { DangerButton, EmptyState, ErrorNote, LoadingBlock, useToast } from "@/components/ui/feedback";
import {
  createProviderNode,
  deleteProviderNode,
  discoverProviderNodeModels,
  listProviderNodes,
  testProviderNode,
  updateProviderNode,
  type ProviderNode,
} from "@/lib/api";
import { useEffect, useState, type FormEvent } from "react";

const inputClass =
  "w-full rounded-lg border border-gray-200 bg-white px-3 py-2 text-sm outline-none focus:border-brand-400 dark:border-gray-700 dark:bg-white/5 dark:text-white";
const labelClass = "block text-sm font-medium text-gray-700 dark:text-gray-200";
const primaryClass =
  "rounded-lg bg-brand-500 px-3 py-2 text-sm font-medium text-white hover:bg-brand-600 disabled:opacity-60";
const secondaryClass =
  "rounded-lg border border-gray-200 px-3 py-2 text-sm font-medium text-gray-700 hover:bg-gray-50 disabled:opacity-60 dark:border-gray-700 dark:text-gray-200 dark:hover:bg-white/5";

type Draft = {
  id: string | null;
  name: string;
  slug: string;
  protocol: "openai" | "anthropic";
  baseUrl: string;
  apiKey: string;
  clearKey: boolean;
  hasApiKey: boolean;
  apiKeyHint: string;
  models: string;
  enabled: boolean;
};

const emptyDraft: Draft = {
  id: null,
  name: "",
  slug: "",
  protocol: "openai",
  baseUrl: "",
  apiKey: "",
  clearKey: false,
  hasApiKey: false,
  apiKeyHint: "",
  models: "",
  enabled: true,
};

function draftFromNode(node: ProviderNode): Draft {
  return {
    id: node.id,
    name: node.name,
    slug: node.slug,
    protocol: node.protocol,
    baseUrl: node.baseUrl,
    apiKey: "",
    clearKey: false,
    hasApiKey: node.hasApiKey,
    apiKeyHint: node.apiKeyHint,
    models: node.models.join("\n"),
    enabled: node.enabled,
  };
}

export default function ProviderNodesPage() {
  const [nodes, setNodes] = useState<ProviderNode[]>([]);
  const [draft, setDraft] = useState<Draft>(emptyDraft);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [loading, setLoading] = useState(true);
  const [results, setResults] = useState<Record<string, string>>({});
  const toast = useToast();

  useEffect(() => {
    listProviderNodes()
      .then((result) => setNodes(result.nodes))
      .catch((err: Error) => setError(err.message))
      .finally(() => setLoading(false));
  }, []);

  function replaceNode(saved: ProviderNode) {
    setNodes((current) => {
      const exists = current.some((node) => node.id === saved.id);
      const next = exists
        ? current.map((node) => (node.id === saved.id ? saved : node))
        : [...current, saved];
      return next.sort((a, b) => a.name.localeCompare(b.name));
    });
  }

  async function onSave(event: FormEvent) {
    event.preventDefault();
    setBusy(true);
    setError("");
    const models = draft.models
      .split(/[\n,]/)
      .map((model) => model.trim())
      .filter(Boolean);
    const body = {
      name: draft.name.trim(),
      slug: draft.slug.trim() || undefined,
      protocol: draft.protocol,
      baseUrl: draft.baseUrl.trim(),
      models,
      enabled: draft.enabled,
      ...(draft.apiKey.trim()
        ? { apiKey: draft.apiKey.trim() }
        : draft.clearKey
          ? { apiKey: "" }
          : {}),
    };
    try {
      const saved = draft.id
        ? await updateProviderNode(draft.id, body)
        : await createProviderNode(body);
      replaceNode(saved);
      setDraft(draftFromNode(saved));
      toast(draft.id ? "Custom provider saved" : "Custom provider added");
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not save the custom provider");
    } finally {
      setBusy(false);
    }
  }

  async function onToggle(node: ProviderNode) {
    try {
      const saved = await updateProviderNode(node.id, { enabled: !node.enabled });
      replaceNode(saved);
      if (draft.id === saved.id) setDraft(draftFromNode(saved));
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not update the custom provider");
    }
  }

  async function onTest(node: ProviderNode) {
    setResults((current) => ({ ...current, [node.id]: "Testing…" }));
    try {
      const result = await testProviderNode(node.id);
      const detail = result.reply
        ? `${result.model} replied “${result.reply}” in ${result.latencyMs} ms`
        : `Connected in ${result.latencyMs} ms; the provider lists ${result.upstreamModels ?? 0} models`;
      setResults((current) => ({ ...current, [node.id]: detail }));
    } catch (err) {
      setResults((current) => ({
        ...current,
        [node.id]: err instanceof Error ? err.message : "Test failed",
      }));
    }
  }

  async function onDiscover(node: ProviderNode) {
    setResults((current) => ({ ...current, [node.id]: "Loading models…" }));
    try {
      const result = await discoverProviderNodeModels(node.id);
      replaceNode(result.node);
      if (draft.id === result.node.id) setDraft(draftFromNode(result.node));
      setResults((current) => ({
        ...current,
        [node.id]: `Found ${result.discovered.length} models; ${result.models} saved on this provider`,
      }));
    } catch (err) {
      setResults((current) => ({
        ...current,
        [node.id]: err instanceof Error ? err.message : "Could not load models",
      }));
    }
  }

  async function onDelete(node: ProviderNode) {
    await deleteProviderNode(node.id);
    setNodes((current) => current.filter((item) => item.id !== node.id));
    if (draft.id === node.id) setDraft(emptyDraft);
  }

  return (
    <div>
      <PanelPageHeader title="Custom providers" />
      <p className="mb-4 max-w-3xl text-sm text-gray-500">
        Add your own OpenAI- or Anthropic-compatible endpoint — a local server such as Ollama or
        LM Studio, a LAN box, or another gateway. Its models are called as{" "}
        <code className="text-gray-700 dark:text-gray-200">slug/model</code> and also appear under
        Providers, in combos, and in <code className="text-gray-700 dark:text-gray-200">/v1/models</code>.
      </p>
      <ErrorNote>{error}</ErrorNote>

      <form onSubmit={onSave} className="panel-card panel-card-body mb-4 space-y-4">
        <h2 className="text-sm font-semibold text-gray-900 dark:text-white">
          {draft.id ? `Edit ${draft.name || "custom provider"}` : "Add a custom provider"}
        </h2>
        <div className="grid gap-4 sm:grid-cols-2">
          <div>
            <label className={labelClass} htmlFor="node-name">Name</label>
            <input
              id="node-name"
              value={draft.name}
              onChange={(event) => setDraft({ ...draft, name: event.target.value })}
              placeholder="My LAN box"
              required
              className={inputClass}
            />
          </div>
          <div>
            <label className={labelClass} htmlFor="node-slug">Slug (model prefix)</label>
            <input
              id="node-slug"
              value={draft.slug}
              onChange={(event) => setDraft({ ...draft, slug: event.target.value })}
              placeholder="Derived from the name"
              className={inputClass}
            />
            <p className="mt-1 text-xs text-gray-500">
              Models are called as slug/model. It cannot match a built-in provider.
            </p>
          </div>
          <div>
            <label className={labelClass} htmlFor="node-protocol">Protocol</label>
            <select
              id="node-protocol"
              value={draft.protocol}
              onChange={(event) =>
                setDraft({ ...draft, protocol: event.target.value as Draft["protocol"] })
              }
              className={inputClass}
            >
              <option value="openai">OpenAI-compatible (chat completions)</option>
              <option value="anthropic">Anthropic-compatible (Messages)</option>
            </select>
          </div>
          <div>
            <label className={labelClass} htmlFor="node-base-url">Base URL</label>
            <input
              id="node-base-url"
              value={draft.baseUrl}
              onChange={(event) => setDraft({ ...draft, baseUrl: event.target.value })}
              placeholder={
                draft.protocol === "anthropic"
                  ? "https://api.example.com or http://127.0.0.1:8080"
                  : "https://api.example.com/v1 or http://127.0.0.1:11434/v1"
              }
              required
              className={inputClass}
            />
            <p className="mt-1 text-xs text-gray-500">
              https anywhere; http only for localhost, a private/LAN address, or a .local name.
            </p>
          </div>
          <div>
            <label className={labelClass} htmlFor="node-api-key">API key</label>
            <input
              id="node-api-key"
              type="password"
              autoComplete="off"
              value={draft.apiKey}
              onChange={(event) => setDraft({ ...draft, apiKey: event.target.value })}
              placeholder={
                draft.hasApiKey
                  ? `Saved (${draft.apiKeyHint}) — leave blank to keep`
                  : "Optional for local servers"
              }
              className={inputClass}
            />
            {draft.id && draft.hasApiKey && (
              <label className="mt-2 flex items-center gap-2 text-sm text-gray-600 dark:text-gray-300">
                <input
                  type="checkbox"
                  checked={draft.clearKey}
                  onChange={(event) => setDraft({ ...draft, clearKey: event.target.checked })}
                />
                Remove the saved key
              </label>
            )}
          </div>
          <div>
            <label className={labelClass} htmlFor="node-models">Models (one per line)</label>
            <textarea
              id="node-models"
              value={draft.models}
              onChange={(event) => setDraft({ ...draft, models: event.target.value })}
              placeholder={"llama-3.1-8b\nqwen3-32b"}
              className={`${inputClass} min-h-20`}
            />
            <p className="mt-1 text-xs text-gray-500">
              Or save first, then use Discover models on the provider below.
            </p>
          </div>
        </div>
        <label className="flex items-center gap-2 text-sm text-gray-700 dark:text-gray-200">
          <input
            type="checkbox"
            checked={draft.enabled}
            onChange={(event) => setDraft({ ...draft, enabled: event.target.checked })}
          />
          Enabled
        </label>
        <div className="flex flex-wrap gap-2">
          <button type="submit" disabled={busy} className={primaryClass}>
            {draft.id ? "Save changes" : "Add provider"}
          </button>
          {draft.id && (
            <button type="button" className={secondaryClass} onClick={() => setDraft(emptyDraft)}>
              Add another
            </button>
          )}
        </div>
      </form>

      <div className="grid gap-3">
        {nodes.map((node) => (
          <section key={node.id} className="panel-card panel-card-body space-y-2">
            <div className="flex flex-wrap items-start justify-between gap-3">
              <div>
                <p className="text-sm font-medium text-gray-900 dark:text-white">
                  {node.name}{" "}
                  <span className="font-normal text-gray-500">
                    {node.slug}/… · {node.protocol === "anthropic" ? "Anthropic" : "OpenAI"}-compatible
                    {node.enabled ? "" : " · off"}
                  </span>
                </p>
                <p className="mt-1 text-sm break-all text-gray-500">{node.baseUrl}</p>
                <p className="mt-1 text-sm text-gray-500">
                  {node.hasApiKey ? `Key saved (${node.apiKeyHint})` : "No API key"} ·{" "}
                  {node.models.length === 0
                    ? "No models yet"
                    : node.models.map((model) => `${node.slug}/${model}`).join(", ")}
                </p>
              </div>
              <DangerButton
                label="Delete"
                title={`Delete ${node.name}?`}
                body="Its models stop working in chat, combos, and /v1/models. The upstream server is not touched."
                onConfirm={() => onDelete(node)}
              />
            </div>
            <div className="flex flex-wrap gap-2">
              <button type="button" className={secondaryClass} onClick={() => setDraft(draftFromNode(node))}>
                Edit
              </button>
              <button type="button" className={secondaryClass} onClick={() => void onTest(node)}>
                Test connection
              </button>
              <button type="button" className={secondaryClass} onClick={() => void onDiscover(node)}>
                Discover models
              </button>
              <button type="button" className={secondaryClass} onClick={() => void onToggle(node)}>
                {node.enabled ? "Disable" : "Enable"}
              </button>
            </div>
            {results[node.id] && (
              <p className="text-sm text-gray-600 dark:text-gray-300" role="status">
                {results[node.id]}
              </p>
            )}
          </section>
        ))}
        {loading && <LoadingBlock />}
        {!loading && nodes.length === 0 && (
          <EmptyState
            title="No custom providers yet"
            body="Add one above. A local Ollama server is http://127.0.0.1:11434/v1 with no API key; then Discover models to fill the model list."
          />
        )}
      </div>
    </div>
  );
}
