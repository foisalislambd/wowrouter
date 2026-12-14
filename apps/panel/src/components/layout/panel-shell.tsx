import { PanelBackdrop } from "@/components/layout/panel-backdrop";
import { PanelHeader } from "@/components/layout/panel-header";
import { PanelSidebar } from "@/components/layout/panel-sidebar";
import { SIDEBAR_WIDTH_COLLAPSED, SIDEBAR_WIDTH_EXPANDED, useSidebar } from "@/context/sidebar-context";
import { useEffect, useRef } from "react";
import { Outlet, useLocation } from "react-router-dom";

export function PanelShell() {
  const { isExpanded, isDesktop } = useSidebar();
  const { pathname } = useLocation();
  const mainRef = useRef<HTMLElement>(null);
  const sidebarWidth = isDesktop ? (isExpanded ? SIDEBAR_WIDTH_EXPANDED : SIDEBAR_WIDTH_COLLAPSED) : 0;
  const chat = pathname === "/playground";

  // The scroll container is <main>, not the window, so a route change would
  // otherwise keep the previous page's scroll position.
  useEffect(() => {
    mainRef.current?.scrollTo({ top: 0 });
  }, [pathname]);

  return (
    <div className="panel-shell panel-main flex h-dvh w-full overflow-hidden">
      <a href="#panel-main" className="skip-link">
        Skip to content
      </a>
      <div
        aria-hidden
        className="hidden shrink-0 transition-[width] duration-300 ease-in-out motion-reduce:transition-none lg:block"
        style={{ width: sidebarWidth }}
      />
      <PanelSidebar />
      <PanelBackdrop />
      <div className="contain-paint flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden">
        <PanelHeader />
        <main
          ref={mainRef}
          id="panel-main"
          tabIndex={-1}
          className={
            chat
              ? "flex min-h-0 flex-1 flex-col overflow-hidden outline-none"
              : "panel-scrollbar min-h-0 flex-1 overflow-x-hidden overflow-y-auto outline-none"
          }
        >
          {chat ? (
            <Outlet />
          ) : (
            <div className="panel-content">
              <Outlet />
            </div>
          )}
        </main>
      </div>
    </div>
  );
}
