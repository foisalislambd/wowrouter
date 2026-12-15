import { useSidebar } from "@/context/sidebar-context";
import { useI18n } from "@/lib/i18n";
import { useEffect } from "react";

export function PanelBackdrop() {
  const { t } = useI18n();
  const { isMobileOpen, isDesktop, closeMobileSidebar } = useSidebar();

  useEffect(() => {
    if (!isMobileOpen || isDesktop) return;
    function onKeyDown(event: KeyboardEvent) {
      if (event.key === "Escape") closeMobileSidebar();
    }
    document.addEventListener("keydown", onKeyDown);
    return () => document.removeEventListener("keydown", onKeyDown);
  }, [isMobileOpen, isDesktop, closeMobileSidebar]);

  if (!isMobileOpen || isDesktop) return null;

  return (
    <button
      type="button"
      tabIndex={-1}
      className="panel-fade-in fixed inset-0 z-40 cursor-default bg-gray-950/50 backdrop-blur-[2px] lg:hidden"
      onClick={closeMobileSidebar}
      aria-label={t("common.closeMenu")}
    />
  );
}
