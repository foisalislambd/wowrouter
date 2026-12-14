import { useI18n } from "@/lib/i18n";
import { Check, CircleAlert, CircleCheck, Copy, X } from "lucide-react";
import { createContext, useContext, useEffect, useId, useRef, useState, type ReactNode } from "react";
import { createPortal } from "react-dom";

type Tone = "ok" | "err";
type Toast = { id: number; text: string; tone: Tone };

const ToastContext = createContext<(text: string, tone?: Tone) => void>(() => {});

export function ToastProvider({ children }: { children: ReactNode }) {
  const { t } = useI18n();
  const [toasts, setToasts] = useState<Toast[]>([]);

  function dismiss(id: number) {
    setToasts((current) => current.filter((item) => item.id !== id));
  }

  function push(text: string, tone: Tone = "ok") {
    const id = Date.now() + Math.random();
    setToasts((current) => [...current.slice(-3), { id, text, tone }]);
    window.setTimeout(() => dismiss(id), 3200);
  }

  return (
    <ToastContext.Provider value={push}>
      {children}
      <div
        className="pointer-events-none fixed right-4 bottom-4 z-[60] flex w-[min(20rem,calc(100vw-2rem))] flex-col gap-2"
        aria-live="polite"
      >
        {toasts.map((toast) => (
          <div
            key={toast.id}
            role="status"
            className={`panel-toast-in pointer-events-auto flex items-start gap-2.5 rounded-xl border px-3.5 py-3 text-sm shadow-popover ${
              toast.tone === "err"
                ? "border-error-200 bg-error-50 text-error-700 dark:border-error-500/40 dark:bg-gray-900 dark:text-error-300"
                : "border-gray-200 bg-white text-gray-900 dark:border-gray-700 dark:bg-gray-900 dark:text-white"
            }`}
          >
            {toast.tone === "err" ? (
              <CircleAlert className="mt-0.5 h-4 w-4 shrink-0 text-error-500" aria-hidden />
            ) : (
              <CircleCheck className="mt-0.5 h-4 w-4 shrink-0 text-success-600" aria-hidden />
            )}
            <span className="min-w-0 flex-1 break-words">{toast.text}</span>
            <button
              type="button"
              onClick={() => dismiss(toast.id)}
              className="-m-1 shrink-0 rounded-md p-1 text-gray-400 transition-colors hover:text-gray-700 dark:hover:text-gray-200"
              aria-label={t("common.close")}
            >
              <X className="h-3.5 w-3.5" aria-hidden />
            </button>
          </div>
        ))}
      </div>
    </ToastContext.Provider>
  );
}

export function useToast() {
  return useContext(ToastContext);
}

export function ConfirmDialog({
  open,
  title,
  body,
  confirmLabel,
  busy,
  onConfirm,
  onClose,
}: {
  open: boolean;
  title: string;
  body: string;
  confirmLabel: string;
  busy?: boolean;
  onConfirm: () => void;
  onClose: () => void;
}) {
  const { t } = useI18n();
  const titleId = useId();
  const confirmRef = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    if (!open) return;
    confirmRef.current?.focus();
    function onKey(event: KeyboardEvent) {
      if (event.key === "Escape") onClose();
    }
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [open, onClose]);
  if (!open) return null;
  return createPortal(
    <div
      className="panel-fade-in fixed inset-0 z-[70] flex items-end justify-center bg-gray-950/50 p-4 backdrop-blur-[2px] sm:items-center"
      onMouseDown={onClose}
    >
      <div
        role="alertdialog"
        aria-modal="true"
        aria-labelledby={titleId}
        className="panel-card panel-pop-in max-h-[calc(100dvh-2rem)] w-full max-w-md overflow-y-auto p-5 shadow-popover"
        onMouseDown={(event) => event.stopPropagation()}
      >
        <h2 id={titleId} className="text-base font-semibold tracking-tight text-gray-900 dark:text-white">
          {title}
        </h2>
        <p className="mt-2 text-sm leading-relaxed text-gray-600 dark:text-gray-300">{body}</p>
        <div className="mt-5 flex flex-col-reverse gap-2 sm:flex-row sm:justify-end">
          <button type="button" onClick={onClose} className="btn-secondary">
            {t("common.cancel")}
          </button>
          <button ref={confirmRef} type="button" disabled={busy} onClick={onConfirm} className="btn-danger">
            {busy && <span className="spinner border-white/40 border-t-white" aria-hidden />}
            {confirmLabel}
          </button>
        </div>
      </div>
    </div>,
    document.body,
  );
}

export function DangerButton({
  label,
  title,
  body,
  onConfirm,
}: {
  label: string;
  title: string;
  body: string;
  onConfirm: () => Promise<void>;
}) {
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState(false);
  const toast = useToast();
  return (
    <>
      <button
        type="button"
        className="btn-ghost btn-sm shrink-0 text-error-600 hover:bg-error-50 hover:text-error-700 dark:text-error-300 dark:hover:bg-error-500/10 dark:hover:text-error-300"
        onClick={() => setOpen(true)}
      >
        {label}
      </button>
      <ConfirmDialog
        open={open}
        title={title}
        body={body}
        confirmLabel={label}
        busy={busy}
        onClose={() => setOpen(false)}
        onConfirm={() => {
          setBusy(true);
          onConfirm()
            .then(() => {
              toast("Removed");
              setOpen(false);
            })
            .catch((err: Error) => toast(err.message || "Could not remove", "err"))
            .finally(() => setBusy(false));
        }}
      />
    </>
  );
}

export function EmptyState({
  title,
  body,
  action,
  icon,
}: {
  title: string;
  body: string;
  action?: ReactNode;
  icon?: ReactNode;
}) {
  return (
    <div className="empty-state">
      {icon}
      <p className="empty-state-title">{title}</p>
      <p className="empty-state-body">{body}</p>
      {action && <div className="mt-2.5 flex flex-wrap items-center justify-center gap-2">{action}</div>}
    </div>
  );
}

export function LoadingBlock({ label }: { label?: string }) {
  const { t } = useI18n();
  return (
    <p className="flex items-center gap-2.5 py-2 text-sm text-gray-500 dark:text-gray-400" role="status">
      <span className="spinner" aria-hidden />
      {label ?? t("common.loading")}
    </p>
  );
}

export function ErrorNote({ children }: { children: ReactNode }) {
  if (!children) return null;
  return (
    <p
      className="mb-3 flex items-start gap-2 rounded-lg border border-error-200 bg-error-50 px-3 py-2.5 text-sm text-error-700 dark:border-error-500/30 dark:bg-error-500/10 dark:text-error-300"
      role="alert"
    >
      <CircleAlert className="mt-0.5 h-4 w-4 shrink-0 text-error-500" aria-hidden />
      <span className="min-w-0 break-words">{children}</span>
    </p>
  );
}

export function CopyButton({ text, label }: { text: string; label?: string }) {
  const { t } = useI18n();
  const [copied, setCopied] = useState(false);
  const toast = useToast();
  return (
    <button
      type="button"
      className="btn-secondary"
      onClick={() => {
        navigator.clipboard
          .writeText(text)
          .then(() => {
            setCopied(true);
            toast(t("common.copied"));
            window.setTimeout(() => setCopied(false), 1500);
          })
          .catch(() => toast("Could not copy", "err"));
      }}
    >
      {copied ? (
        <Check className="text-success-600" aria-hidden />
      ) : (
        <Copy aria-hidden />
      )}
      {copied ? t("common.copied") : (label ?? t("common.copy"))}
    </button>
  );
}
