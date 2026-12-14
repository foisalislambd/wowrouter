import { PanelPageHeader } from "@/components/layout/panel-page-header";
import { DangerButton, EmptyState, ErrorNote, LoadingBlock, useToast } from "@/components/ui/feedback";
import { localTabs, PageTabs } from "@/components/ui/page-tabs";
import { addMemory, deleteMemory, listMemories, type MemoryNote } from "@/lib/api";
import { useEffect, useState, type FormEvent } from "react";

export default function MemoryPage() {
  const [notes, setNotes] = useState<MemoryNote[]>([]);
  const [body, setBody] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [loading, setLoading] = useState(true);
  const toast = useToast();

  useEffect(() => {
    listMemories()
      .then((result) => setNotes(result.memories))
      .catch((err: Error) => setError(err.message))
      .finally(() => setLoading(false));
  }, []);

  async function onAdd(event: FormEvent) {
    event.preventDefault();
    setBusy(true);
    setError("");
    try {
      const saved = await addMemory(body.trim());
      setNotes((current) => [saved, ...current]);
      setBody("");
      toast("Note saved");
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not save the note");
    } finally {
      setBusy(false);
    }
  }

  async function onDelete(id: string) {
    await deleteMemory(id);
    setNotes((current) => current.filter((item) => item.id !== id));
  }

  return (
    <div>
      <PanelPageHeader title="Memory" />
      <PageTabs tabs={localTabs} />
      <div className="page-stack flex min-w-0 flex-col gap-4">
        <ErrorNote>{error}</ErrorNote>
        <form onSubmit={onAdd} className="panel-card panel-card-body space-y-4">
          <div>
            <label className="label mb-1 block text-xs font-medium text-gray-600 dark:text-gray-300" htmlFor="memory-note">New note</label>
            <textarea
              id="memory-note"
              value={body}
              onChange={(event) => setBody(event.target.value)}
              placeholder="e.g. Always reply in Bengali."
              className="textarea min-h-24 w-full min-w-0 rounded-lg border border-gray-200 bg-white px-3 py-2 text-sm outline-none focus:border-brand-400 focus-visible:ring-2 focus-visible:ring-brand-500/30 dark:border-gray-700 dark:bg-white/5 dark:text-white"
            />
          </div>
          <div className="toolbar flex flex-wrap items-center gap-3">
            <button type="submit" disabled={busy || body.trim() === ""} className="btn-primary inline-flex h-9 shrink-0 items-center justify-center rounded-lg bg-brand-500 px-3.5 text-sm font-medium text-white hover:bg-brand-600 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-brand-500/40 disabled:opacity-60">
              {busy ? "Saving…" : "Save note"}
            </button>
            <span className="hint text-xs text-gray-500">Sent with chats when Memory is on in Settings.</span>
          </div>
        </form>
        {loading && <LoadingBlock />}
        <div className="grid gap-3 sm:grid-cols-2">
          {notes.map((note) => (
            <section key={note.id} className="panel-card panel-card-body flex items-start justify-between gap-3">
              <p className="min-w-0 text-sm whitespace-pre-wrap break-words text-gray-800 dark:text-gray-100">{note.body}</p>
              <DangerButton label="Delete" title="Delete this note?" body="Later chats will not include it." onConfirm={() => onDelete(note.id)} />
            </section>
          ))}
        </div>
        {!loading && notes.length === 0 && <EmptyState title="No notes yet" body="Add a note above; turn Memory on in Settings to send it with chats." />}
      </div>
    </div>
  );
}
