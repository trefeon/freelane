import {
  LayoutDashboard,
  Cpu,
  Settings as SettingsIcon,
  ScrollText,
  SquareTerminal,
} from "@lucide/svelte";
import Overview from "./pages/Overview.svelte";
import Models from "./pages/Models.svelte";
import Activity from "./pages/Activity.svelte";
import Settings from "./pages/Settings.svelte";
import Playground from "./pages/Playground.svelte";

// Single source of truth for the dashboard page set (keyless-lane era, S4:
// the pooled-era pages died with their backend). Both the sidebar's tab list
// (lib/Sidebar.svelte) and App.svelte's page mount derive from this array,
// so a page added here appears consistently everywhere.
//
// Fields:
//   id         hash/path segment that selects the page
//   component  the page component to mount
//   label      sidebar label (optional for deep-link-only pages)
//   icon       sidebar icon (optional - sidebar items always carry one)
//   inSidebar  false for pages reachable by URL but not listed in the sidebar
//
// Removed pages redirect via LEGACY_PAGE_REDIRECTS below (consumed by
// App.svelte): tokens/accounts/pool -> overview, plans -> models,
// metrics/traces/keys -> activity (their tabs), devtools -> playground,
// config -> settings.
export const NAV_ITEMS = [
  {
    id: "overview",
    component: Overview,
    label: "Overview",
    icon: LayoutDashboard,
  },
  { id: "models", component: Models, label: "Models", icon: Cpu },
  { id: "activity", component: Activity, label: "Logs", icon: ScrollText },
  {
    id: "settings",
    component: Settings,
    label: "Settings",
    icon: SettingsIcon,
  },
  {
    id: "playground",
    component: Playground,
    label: "Playground",
    icon: SquareTerminal,
  },
];

/**
 * Legacy page ids removed by earlier dashboard reshapes, mapped to their
 * redirect target. A string value redirects to that page with no tab
 * one-shot; an object also carries the tab the target page opens on
 * (delivered one-shot via sessionStorage "fp-page-tab:<page>").
 *
 * Lane era (S4): the pooled-era ids (tokens/accounts/pool, maturity, quota,
 * usage, plans, ads, setup) have no lane-era page of their own; they land on
 * the closest surviving view instead of a NotFound.
 */
export const LEGACY_PAGE_REDIRECTS = {
  pool: "overview",
  tokens: "overview",
  accounts: "overview",
  setup: "overview",
  maturity: "overview",
  quota: "overview",
  ads: "overview",
  plans: "models",
  usage: { page: "activity", tab: "metrics" },
  logs: "activity",
  metrics: { page: "activity", tab: "metrics" },
  traces: { page: "activity", tab: "traces" },
  team: { page: "activity", tab: "keys" },
  devtools: "playground",
  review: "overview",
  config: "settings",
};

/**
 * Resolve a page id (hash or path segment) to its redirect target when the
 * id is a removed legacy page, or null when it is not a legacy id.
 * @param {string} id
 * @returns {{ page: string, tab: string | null } | null}
 */
export function resolveLegacyPage(id) {
  const target = LEGACY_PAGE_REDIRECTS[id];
  if (!target) return null;
  if (typeof target === "string") return { page: target, tab: null };
  return { page: target.page, tab: target.tab ?? null };
}

/**
 * Resolve a page id (hash or path segment) to its component, or null when the
 * id is not a known page (the App shell renders a NotFound fallback).
 * @param {string} id
 * @returns {any | null}
 */
export function pageComponentFor(id) {
  return NAV_ITEMS.find((n) => n.id === id)?.component ?? null;
}
