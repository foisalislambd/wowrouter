import type { ReactNode } from "react";

export function PanelPageHeader({
  title,
  description,
  actions,
  leading,
}: {
  title: string;
  /** Optional one-line hint under the title. */
  description?: string;
  actions?: ReactNode;
  leading?: ReactNode;
}) {
  return (
    <div className="mb-3.5 flex flex-col gap-2 sm:flex-row sm:items-center sm:justify-between">
      <div className="flex min-w-0 items-center gap-3">
        {leading}
        <div className="min-w-0">
          <h1 className="page-title truncate">{title}</h1>
          {description && <p className="hint mt-0.5">{description}</p>}
        </div>
      </div>
      {actions && <div className="flex shrink-0 flex-wrap items-center gap-2">{actions}</div>}
    </div>
  );
}
