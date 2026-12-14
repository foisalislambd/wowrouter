import { ThemeToggle } from "@/components/ui/theme-toggle";
import { isNavActive, panelConfig, panelNavItems } from "@/config/panel.config";
import { useSidebar } from "@/context/sidebar-context";
import { useI18n } from "@/lib/i18n";
import { ChevronRight, Menu } from "lucide-react";
import { Link, useLocation } from "react-router-dom";

export function PanelHeader() {
  const { t } = useI18n();
  const { pathname } = useLocation();
  const { isMobileOpen, toggleMobileSidebar } = useSidebar();

  // Longest matching href wins, so /providers/custom reads as Custom
  // providers, not Providers. Aliases resolve inside isNavActive.
  const current = [...panelNavItems]
    .sort((a, b) => b.href.length - a.href.length)
    .find((item) => isNavActive(pathname, item.href));

  return (
    <header className="panel-topbar sticky top-0 z-30 w-full">
      <div className="mx-auto flex h-full w-full max-w-6xl items-center gap-3 px-4 sm:px-6">
        <button
          type="button"
          onClick={toggleMobileSidebar}
          className="icon-btn lg:hidden"
          aria-label={isMobileOpen ? t("common.closeMenu") : t("common.openMenu")}
          aria-expanded={isMobileOpen}
          aria-controls="panel-sidebar"
        >
          <Menu className="h-5 w-5" />
        </button>

        <Link
          to="/"
          className="flex min-w-0 items-center gap-2 rounded-lg md:hidden"
          aria-label={panelConfig.brand.name}
        >
          <span className="flex h-8 w-8 shrink-0 items-center justify-center rounded-lg bg-gradient-to-br from-brand-400 to-brand-600 text-sm font-bold text-white shadow-sm shadow-brand-500/30">
            {panelConfig.brand.letter}
          </span>
          <span className="truncate text-base font-semibold tracking-tight text-gray-900 dark:text-white">
            {panelConfig.brand.name}
          </span>
        </Link>

        {current && (
          <nav aria-label="Breadcrumb" className="hidden min-w-0 items-center gap-1.5 text-sm md:flex">
            <span className="shrink-0 text-gray-500 dark:text-gray-400">{t(current.sectionKey)}</span>
            <ChevronRight className="h-3.5 w-3.5 shrink-0 text-gray-400 dark:text-gray-500" aria-hidden />
            <span className="truncate font-medium text-gray-900 dark:text-white">{t(current.nameKey)}</span>
          </nav>
        )}

        <div className="ml-auto shrink-0">
          <ThemeToggle />
        </div>
      </div>
    </header>
  );
}
