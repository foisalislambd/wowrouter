import { hiddenNavHrefs, isNavActive, panelConfig, panelNavItems } from "@/config/panel.config";
import {
  SIDEBAR_WIDTH_COLLAPSED,
  SIDEBAR_WIDTH_EXPANDED,
  useSidebar,
} from "@/context/sidebar-context";
import { useI18n } from "@/lib/i18n";
import { providersListPath } from "@/lib/provider-list-view";
import { ChevronLeft, ChevronRight, X } from "lucide-react";
import { useEffect, useRef, useState, type KeyboardEvent } from "react";
import { Link, useLocation } from "react-router-dom";

export function PanelSidebar() {
  const { t } = useI18n();
  const { pathname } = useLocation();
  const { isExpanded, isMobileOpen, isDesktop, toggleSidebar, closeMobileSidebar } = useSidebar();
  const asideRef = useRef<HTMLElement>(null);
  const navRef = useRef<HTMLElement>(null);
  const closeRef = useRef<HTMLButtonElement>(null);
  const wasMobileOpen = useRef(false);

  useEffect(() => {
    closeMobileSidebar();
  }, [pathname, closeMobileSidebar]);

  const [hidden, setHidden] = useState(() => hiddenNavHrefs());
  useEffect(() => {
    const sync = () => setHidden(hiddenNavHrefs());
    window.addEventListener("wowrouter-nav", sync);
    return () => window.removeEventListener("wowrouter-nav", sync);
  }, []);

  // Drawer focus: move into the drawer on open, back to the hamburger on
  // close, so keyboard users never land behind the overlay.
  useEffect(() => {
    if (!isDesktop && isMobileOpen) {
      wasMobileOpen.current = true;
      closeRef.current?.focus({ preventScroll: true });
    } else if (wasMobileOpen.current && !isMobileOpen) {
      wasMobileOpen.current = false;
      document
        .querySelector<HTMLElement>('[aria-controls="panel-sidebar"]')
        ?.focus({ preventScroll: true });
    }
  }, [isDesktop, isMobileOpen]);

  // Keep the active item visible inside the nav's own scroll area without
  // scrolling the page behind it.
  useEffect(() => {
    const nav = navRef.current;
    const active = nav?.querySelector<HTMLElement>('[aria-current="page"]');
    if (!nav || !active) return;
    const top = active.offsetTop - nav.offsetTop;
    if (top < nav.scrollTop || top + active.offsetHeight > nav.scrollTop + nav.clientHeight) {
      nav.scrollTop = Math.max(0, top - nav.clientHeight / 2);
    }
  }, [pathname, hidden]);

  const showLabels = !isDesktop || isExpanded || isMobileOpen;
  const desktopWidth = isExpanded ? SIDEBAR_WIDTH_EXPANDED : SIDEBAR_WIDTH_COLLAPSED;
  const mobileClosed = !isDesktop && !isMobileOpen;
  const sections = groupNav(
    panelNavItems.filter((item) => item.href === "/settings" || !hidden.has(item.href)),
  );

  function trapTab(event: KeyboardEvent<HTMLElement>) {
    if (isDesktop || !isMobileOpen || event.key !== "Tab") return;
    const focusable = asideRef.current?.querySelectorAll<HTMLElement>(
      'a[href], button:not(:disabled), [tabindex]:not([tabindex="-1"])',
    );
    if (!focusable || focusable.length === 0) return;
    const first = focusable[0];
    const last = focusable[focusable.length - 1];
    if (event.shiftKey && document.activeElement === first) {
      event.preventDefault();
      last.focus();
    } else if (!event.shiftKey && document.activeElement === last) {
      event.preventDefault();
      first.focus();
    }
  }

  return (
    <aside
      ref={asideRef}
      id="panel-sidebar"
      onKeyDown={trapTab}
      style={isDesktop ? { width: desktopWidth } : { width: "min(85vw, 18rem)" }}
      className={`panel-sidebar fixed top-0 left-0 z-50 flex h-dvh flex-col border-r border-gray-200 shadow-popover transition-[width,transform] duration-300 ease-in-out motion-reduce:transition-none dark:border-gray-800 lg:shadow-none ${
        isMobileOpen ? "translate-x-0" : "-translate-x-full"
      } lg:translate-x-0`}
      aria-label={t("common.navigation")}
      aria-hidden={mobileClosed || undefined}
      inert={mobileClosed || undefined}
    >
      <div className="panel-topbar flex items-center gap-2 px-3">
        <Link
          to="/"
          className={`flex min-w-0 flex-1 items-center gap-2.5 rounded-lg ${showLabels ? "" : "justify-center"}`}
          aria-label={panelConfig.brand.name}
        >
          <span className="flex h-8 w-8 shrink-0 items-center justify-center rounded-lg bg-gradient-to-br from-brand-400 to-brand-600 text-sm font-bold text-white shadow-sm shadow-brand-500/30">
            {panelConfig.brand.letter}
          </span>
          {showLabels && (
            <span className="truncate text-[15px] font-semibold tracking-tight text-gray-900 dark:text-white">
              {panelConfig.brand.name}
            </span>
          )}
        </Link>
        {!isDesktop && (
          <button
            ref={closeRef}
            type="button"
            onClick={closeMobileSidebar}
            className="btn-ghost h-9 w-9 shrink-0 px-0"
            aria-label={t("common.closeMenu")}
          >
            <X className="h-5 w-5" />
          </button>
        )}
      </div>

      <nav
        ref={navRef}
        className="panel-scrollbar flex min-h-0 flex-1 flex-col gap-4 overflow-y-auto px-2.5 py-3"
      >
        {sections.map((group, index) => (
          <div key={group.section} className="flex flex-col gap-0.5">
            {showLabels ? (
              <p className="px-3 pt-1 pb-1.5 text-[11px] font-semibold tracking-[0.08em] text-gray-400 uppercase dark:text-gray-500">
                {t(group.items[0].sectionKey)}
              </p>
            ) : (
              index > 0 && <div aria-hidden className="mx-2 my-1.5 h-px bg-gray-200 dark:bg-gray-800" />
            )}
            {group.items.map((item) => {
              const active = isNavActive(pathname, item.href);
              const Icon = item.icon;
              const label = t(item.nameKey);
              return (
                <Link
                  key={item.href}
                  to={item.href === "/providers" ? providersListPath() : item.href}
                  title={showLabels ? undefined : label}
                  aria-label={showLabels ? undefined : label}
                  aria-current={active ? "page" : undefined}
                  className={`group flex min-h-10 items-center gap-2.5 rounded-lg px-3 text-sm transition-colors duration-150 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-brand-500/50 ${
                    active
                      ? "bg-brand-500 font-semibold text-white shadow-sm shadow-brand-500/25"
                      : "font-medium text-gray-600 hover:bg-gray-100 hover:text-gray-900 dark:text-gray-300 dark:hover:bg-white/5 dark:hover:text-white"
                  } ${showLabels ? "" : "justify-center px-0"}`}
                >
                  <Icon
                    aria-hidden
                    className={`h-[18px] w-[18px] shrink-0 transition-colors ${
                      active
                        ? "text-white"
                        : "text-gray-500 group-hover:text-gray-700 dark:text-gray-400 dark:group-hover:text-gray-200"
                    }`}
                  />
                  {showLabels && <span className="min-w-0 flex-1 truncate">{label}</span>}
                  {showLabels && active && (
                    <span aria-hidden className="h-1.5 w-1.5 shrink-0 rounded-full bg-white/80" />
                  )}
                </Link>
              );
            })}
          </div>
        ))}
      </nav>

      {isDesktop && (
        <div className="shrink-0 border-t border-gray-200 p-2.5 dark:border-gray-800">
          <button
            type="button"
            onClick={toggleSidebar}
            className={`btn-secondary w-full ${showLabels ? "justify-start" : "px-0"}`}
            aria-label={isExpanded ? t("common.collapseSidebar") : t("common.expandSidebar")}
            aria-expanded={isExpanded}
            title={isExpanded ? undefined : t("common.expandSidebar")}
          >
            {isExpanded ? (
              <>
                <ChevronLeft className="h-4 w-4 shrink-0" />
                <span>{t("common.collapse")}</span>
              </>
            ) : (
              <ChevronRight className="h-4 w-4 shrink-0" />
            )}
          </button>
        </div>
      )}
    </aside>
  );
}

function groupNav(items: typeof panelNavItems) {
  const groups: { section: string; items: typeof panelNavItems }[] = [];
  for (const item of items) {
    const last = groups[groups.length - 1];
    if (last?.section === item.section) last.items.push(item);
    else groups.push({ section: item.section, items: [item] });
  }
  return groups;
}
