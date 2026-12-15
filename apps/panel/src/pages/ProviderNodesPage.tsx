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

const inputClass = "input";
const labelClass = "label";
const primaryClass = "btn-primary";
const secondaryClass = "btn-secondary";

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
    <div className="page-stack">
      <PanelPageHeader title="Custom providers" />
      <p className="hint -mt-2!">
        Your own OpenAI-/Anthropic-compatible endpoint (Ollama, LAN box, gateway). Models:{" "}
        <code className="text-gray-700 dark:text-gray-200">slug/model</code>
      </p>
      <ErrorNote>{error}</ErrorNote>

      <form onSubmit={onSave} className="panel-card panel-card-body space-y-4">
        <h2 className="section-title">
          {draft.id ? `Edit ${draft.name || "custom provider"}` : "Add a custom provider"}
        </h2>
        <div className="form-grid">
          <div>
            <label className={labelClass} htmlFor="node-name">Name</label>
            <input
              id="node-name"
              value={draft.name}
              onChange={(event) => setDraft({ ...draft, name: event.target.value })}
              placeholder="My LAN box"
              required
              className={`${inputClass} mt-1.5`}
            />
          </div>
          <div>
            <label className={labelClass} htmlFor="node-slug">Slug (model prefix)</label>
            <input
              id="node-slug"
              value={draft.slug}
              onChange={(event) => setDraft({ ...draft, slug: event.target.value })}
              placeholder="Derived from the name"
              className={`${inputClass} mt-1.5`}
            />
            <p className="hint mt-1">
              Called as slug/model; must not match a built-in.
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
              className="select mt-1.5"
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
              className={`${inputClass} mt-1.5`}
            />
            <p className="hint mt-1">
              https anywhere; http only for localhost / LAN / .local.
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
              className={`${inputClass} mt-1.5`}
            />
            {draft.id && draft.hasApiKey && (
              <label className="mt-2 flex min-h-9 cursor-pointer items-center gap-2 text-sm text-gray-600 dark:text-gray-300">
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
              className="textarea mt-1.5 min-h-20"
            />
            <p className="hint mt-1">
              Or save first, then Discover models below.
            </p>
          </div>
        </div>
        <label className="flex min-h-9 cursor-pointer items-center gap-2 text-sm text-gray-700 dark:text-gray-200">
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

      {!loading && nodes.length > 0 && (
        <h2 className="section-title">
          Your providers <span className="font-normal text-gray-500">({nodes.length})</span>
        </h2>
      )}
      <div className="grid gap-3">
        {nodes.map((node) => (
          <section key={node.id} className="panel-card panel-card-body space-y-3">
            <div className="flex flex-wrap items-start justify-between gap-3">
              <div>
                <p className="flex flex-wrap items-center gap-2 text-sm font-medium text-gray-900 dark:text-white">
                  {node.name}
                  <span className="badge">{node.slug}/…</span>
                  <span className="badge">{node.protocol === "anthropic" ? "Anthropic" : "OpenAI"}</span>
                  {!node.enabled && <span className="badge">Off</span>}
                </p>
                <p className="mt-1.5 font-mono text-xs break-all text-gray-500">{node.baseUrl}</p>
                <p className="mt-1 text-xs break-words text-gray-500">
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
              <p className="rounded-lg bg-gray-50 px-3 py-2 text-sm break-words text-gray-600 dark:bg-white/5 dark:text-gray-300" role="status">
                {results[node.id]}
              </p>
            )}
          </section>
        ))}
        {loading && <LoadingBlock />}
        {!loading && nodes.length === 0 && (
          <EmptyState
            title="No custom providers yet"
            body="Add one above — e.g. Ollama at http://127.0.0.1:11434/v1, no key."
          />
        )}
      </div>
    </div>
  );
}
