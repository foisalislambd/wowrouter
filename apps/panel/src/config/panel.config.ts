import type { LucideIcon } from "lucide-react";
import type { MessageKey } from "@/lib/i18n";
import { Activity, Boxes, Brain, CircleDollarSign, ClipboardCheck, Database, GitBranch, HeartPulse, Image, KeyRound, LayoutDashboard, ListTree, MessagesSquare, ScrollText, Server, Settings, Terminal, Waypoints, Webhook } from "lucide-react";

export const panelConfig = {
  brand: {
    name: "WowRouter",
    letter: "W",
  },
};

export type PanelNavItem = {
  /** English label; also the fallback when a locale lacks nameKey. */
  name: string;
  nameKey: MessageKey;
  href: string;
  icon: LucideIcon;
  section: string;
  sectionKey: MessageKey;
};

export const panelNavItems: PanelNavItem[] = [
  { name: "Overview", nameKey: "nav.overview", href: "/", icon: LayoutDashboard, section: "Router", sectionKey: "section.router" },
  { name: "Providers", nameKey: "nav.providers", href: "/providers", icon: Boxes, section: "Router", sectionKey: "section.router" },
  { name: "Custom providers", nameKey: "nav.customProviders", href: "/providers/custom", icon: Server, section: "Router", sectionKey: "section.router" },
  { name: "Models", nameKey: "nav.models", href: "/models", icon: ListTree, section: "Router", sectionKey: "section.router" },
  { name: "Routing", nameKey: "nav.routing", href: "/routing", icon: GitBranch, section: "Router", sectionKey: "section.router" },
  { name: "Endpoints", nameKey: "nav.endpoints", href: "/endpoints", icon: Waypoints, section: "Router", sectionKey: "section.router" },
  { name: "Clients", nameKey: "nav.clients", href: "/clients", icon: Terminal, section: "Router", sectionKey: "section.router" },
  { name: "Playground", nameKey: "nav.playground", href: "/playground", icon: MessagesSquare, section: "Work", sectionKey: "section.work" },
  { name: "Media", nameKey: "nav.media", href: "/media", icon: Image, section: "Work", sectionKey: "section.work" },
  { name: "Evals", nameKey: "nav.evals", href: "/evals", icon: ClipboardCheck, section: "Work", sectionKey: "section.work" },
  { name: "Agents", nameKey: "nav.agents", href: "/agents", icon: Waypoints, section: "Work", sectionKey: "section.work" },
  { name: "API keys", nameKey: "nav.apiKeys", href: "/keys", icon: KeyRound, section: "Access", sectionKey: "section.access" },
  { name: "Webhooks", nameKey: "nav.webhooks", href: "/webhooks", icon: Webhook, section: "Access", sectionKey: "section.access" },
  { name: "Batches", nameKey: "nav.batches", href: "/batches", icon: Database, section: "Access", sectionKey: "section.access" },
  { name: "Activity", nameKey: "nav.activity", href: "/activity", icon: Activity, section: "Observe", sectionKey: "section.observe" },
  { name: "Usage", nameKey: "nav.usage", href: "/usage", icon: CircleDollarSign, section: "Observe", sectionKey: "section.observe" },
  { name: "Costs", nameKey: "nav.costs", href: "/costs", icon: CircleDollarSign, section: "Observe", sectionKey: "section.observe" },
  { name: "Health", nameKey: "nav.health", href: "/status", icon: HeartPulse, section: "Observe", sectionKey: "section.observe" },
  { name: "Local", nameKey: "nav.local", href: "/memory", icon: Brain, section: "System", sectionKey: "section.system" },
  { name: "Services", nameKey: "nav.services", href: "/services", icon: Waypoints, section: "System", sectionKey: "section.system" },
  { name: "Changelog", nameKey: "nav.changelog", href: "/changelog", icon: ScrollText, section: "System", sectionKey: "section.system" },
  { name: "Settings", nameKey: "nav.settings", href: "/settings", icon: Settings, section: "System", sectionKey: "section.system" },
];

const hiddenKey = "wowrouter-hidden-nav";

export function hiddenNavHrefs() {
  try {
    const parsed = JSON.parse(localStorage.getItem(hiddenKey) || "[]") as string[];
    return new Set(Array.isArray(parsed) ? parsed : []);
  } catch {
    return new Set<string>();
  }
}

export function saveHiddenNav(hrefs: string[]) {
  localStorage.setItem(hiddenKey, JSON.stringify(hrefs));
  window.dispatchEvent(new Event("wowrouter-nav"));
}

const navAliases: Record<string, string[]> = {
  "/routing": ["/quota"],
  "/endpoints": ["/translator"],
  "/models": ["/search"],
  "/keys": ["/limits"],
  "/activity": ["/audit"],
  "/status": ["/console"],
  "/agents": ["/skills"],
  "/memory": ["/cache", "/compression"],
};

export function isNavActive(pathname: string, href: string) {
  if (href === "/") return pathname === "/";
  if (href === "/providers" && pathname === "/providers/custom") return false;
  if (pathname === href || pathname.startsWith(`${href}/`)) return true;
  return (navAliases[href] ?? []).some((alias) => pathname === alias || pathname.startsWith(`${alias}/`));
}
