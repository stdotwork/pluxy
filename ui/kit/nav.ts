import type { PageDef } from "./destinations";
import type { IconName } from "./icons";
import { strings } from "./strings";

const t = strings("nav", {
  "place.home": "Overview",
  "place.accounts": "Accounts",
  "place.devices": "Devices",
  "place.usage": "Usage",
  "place.requests": "Requests",
  "place.tools": "Tools",
  "place.extensions": "Extensions",
  settings: "Settings",
  "group.top": "Basics",
  "group.core": "This pluxy",
  "group.bottom": "Advanced",
  "section.alerts": "Alerts",
  "section.general": "General",
  "section.themes": "Appearance",
  "section.logging": "History & logs",
  "section.updates": "Updates",
  "section.network": "Network",
  "section.access": "Access",
  "section.changed": "What you changed",
  "section.config-file": "Config file",
  "section.about": "About",
  "view.accounts": "All accounts",
  "view.requests": "All requests",
  "view.tools": "Coding tools",
  "view.models": "Models",
  "view.launcher": "Launcher",
  "view.extensions": "On pluxy",
  "view.device": "On this computer",
  "view.routing": "Order & fallbacks",
  "view.logs": "pluxy's log",
  "view.failed-requests": "Request logs",
  "view.updates": "Checks",
  "view.versions": "Versions",
  extensionPages: "From extensions",
  goHint: "G then {key}",
});

export const PLACES = ["home", "accounts", "devices", "usage", "requests", "tools", "extensions"] as const;
export type Place = (typeof PLACES)[number];
export type GoTarget = Place | "settings";

export const PLACE_ICONS: Record<Place, IconName> = {
  home: "home",
  accounts: "accounts",
  devices: "devices",
  usage: "usage",
  requests: "activity",
  tools: "tools",
  extensions: "extensions",
};

const PLACE_VIEWS: Partial<Record<Place, string[]>> = {
  accounts: ["routing"],
  requests: ["failed-requests", "logs"],
  tools: ["models", "launcher"],
  extensions: ["device"],
};

export const placeLabel = (place: Place): string => t(`place.${place}`);
export const settingsLabel = (): string => t("settings");
export const extensionPagesLabel = (): string => t("extensionPages");

export const SETTINGS_GROUPS = ["top", "core", "bottom"] as const;
export type SettingsGroup = (typeof SETTINGS_GROUPS)[number];

export const groupLabel = (group: SettingsGroup): string => t(`group.${group}`);

const SECTION_IDS = [
  "general",
  "alerts",
  "themes",
  "updates",
  "about",
  "connection",
  "access",
  "logging",
  "changed",
  "network",
  "config-file",
] as const;
export type SectionId = (typeof SECTION_IDS)[number];

interface SectionDef {
  id: SectionId;
  group: SettingsGroup;
  icon: IconName;
  views: { id: string; page: string }[];
}

const SECTIONS: SectionDef[] = [
  { id: "general", group: "top", icon: "settings", views: [{ id: "", page: "settings" }] },
  { id: "alerts", group: "top", icon: "bell", views: [{ id: "", page: "alerts" }] },
  { id: "themes", group: "top", icon: "appearance", views: [{ id: "", page: "themes" }] },
  {
    id: "updates",
    group: "top",
    icon: "download",
    views: [
      { id: "", page: "updates" },
      { id: "app", page: "versions" },
    ],
  },
  { id: "about", group: "top", icon: "info", views: [{ id: "", page: "about" }] },
  { id: "connection", group: "core", icon: "computer", views: [{ id: "", page: "connection" }] },
  { id: "access", group: "core", icon: "key", views: [{ id: "", page: "access" }] },
  { id: "logging", group: "core", icon: "log", views: [{ id: "", page: "logging" }] },
  { id: "changed", group: "core", icon: "pencil", views: [{ id: "", page: "changed-settings" }] },
  { id: "network", group: "bottom", icon: "globe", views: [{ id: "", page: "network" }] },
  { id: "config-file", group: "bottom", icon: "file", views: [{ id: "", page: "config" }] },
];

export const SETUP_PAGE = "setup";

export interface View {
  id: string;
  label: string;
  page: PageDef;
  address: string;
}

export interface PlaceEntry {
  place: Place;
  label: string;
  icon: IconName;
  address: string;
  page: PageDef;
  views: View[];
}

export interface Section {
  id: string;
  group: SettingsGroup;
  label: string;
  icon: IconName;
  address: string;
  views: View[];
}

export interface ExtensionEntry {
  page: PageDef;
  label: string;
  from: string;
  address: string;
}

export interface Nav {
  pages: PageDef[];
  places: PlaceEntry[];
  sections: Section[];
  extensions: ExtensionEntry[];
  setup?: PageDef;
}

const VIEW_PAGES = [
  "accounts",
  "requests",
  "tools",
  "models",
  "launcher",
  "extensions",
  "device",
  "routing",
  "logs",
  "failed-requests",
  "updates",
  "versions",
] as const;
type ViewPage = (typeof VIEW_PAGES)[number];
const isViewPage = (id: string): id is ViewPage => (VIEW_PAGES as readonly string[]).includes(id);
const viewLabel = (page: PageDef): string =>
  isViewPage(page.id) ? t(`view.${page.id}`) : (page.label ?? page.title);

const titledByPage = (id: SectionId): id is "connection" => id === "connection";
const sectionLabel = (id: SectionId, page: PageDef): string =>
  titledByPage(id) ? (page.label ?? page.title) : t(`section.${id}`);

export const sectionAddress = (section: string, view = ""): string =>
  view ? `settings/${section}/${view}` : `settings/${section}`;

export const SHOW_LOG_SETTING = "show";
export const requestLogSetting = `#/settings/logging?${SHOW_LOG_SETTING}=logs.request_log`;

export const TRACE_LOG_ADDRESS = "#/failed-requests/";

export const traceLogAddress = (trace: string): string => `${TRACE_LOG_ADDRESS}${encodeURIComponent(trace)}`;

const MOVED: readonly [from: string, to: string][] = [
  ["overview", "home"],
  ["settings/routing/rules", "routing-rules"],
  ["settings/routing", "routing"],
  ["settings/models", "models"],
  ["settings/devices", "devices"],
  ["settings/remote", "settings/access"],
  ["settings/logging/log/", "failed-requests/"],
  ["logs/", "failed-requests/"],
  ["settings/logging/log", "logs"],
  ["settings/logging/failed", "failed-requests"],
];

export function movedAddress(hash: string): string | undefined {
  const { path, query } = splitHash(hash);
  for (const [from, to] of MOVED) {
    if (path === from) return `#/${to}${query}`;
    const under = from.endsWith("/") ? from : `${from}/`;
    if (path.startsWith(under)) return `#/${to}${path.slice(from.length)}${query}`;
  }
  return undefined;
}

export function packageName(id: string): string {
  const own = id
    .slice(id.lastIndexOf("/") + 1)
    .replace(/[-_]+/g, " ")
    .trim();
  return own ? own.charAt(0).toUpperCase() + own.slice(1) : id;
}

export function buildNav(pages: PageDef[]): Nav {
  const byId = new Map(pages.map((p) => [p.id, p]));
  const places: PlaceEntry[] = [];
  for (const place of PLACES) {
    const page = byId.get(place);
    if (!page) continue;
    const views: View[] = [];
    for (const id of PLACE_VIEWS[place] ?? []) {
      const view = byId.get(id);
      if (view) views.push({ id, label: viewLabel(view), page: view, address: id });
    }
    if (views.length > 0) views.unshift({ id: "", label: viewLabel(page), page, address: place });
    places.push({ place, label: placeLabel(place), icon: PLACE_ICONS[place], address: place, page, views });
  }

  const sections: Section[] = [];
  for (const def of SECTIONS) {
    const views: View[] = [];
    for (const v of def.views) {
      const page = byId.get(v.page);
      if (page)
        views.push({
          id: v.id,
          label: viewLabel(page),
          page,
          address: sectionAddress(def.id, v.id),
        });
    }
    const first = views[0];
    if (first?.id !== "") continue;
    sections.push({
      id: def.id,
      group: def.group,
      label: sectionLabel(def.id, first.page),
      icon: def.icon,
      address: sectionAddress(def.id),
      views,
    });
  }

  const extensions: ExtensionEntry[] = pages.flatMap((page) =>
    page.group === undefined
      ? []
      : [{ page, label: page.label ?? page.title, from: packageName(page.group), address: page.id }],
  );

  return { pages, places, sections, extensions, setup: byId.get(SETUP_PAGE) };
}

export type Route =
  | { kind: "place"; place: PlaceEntry; view?: View }
  | { kind: "under"; place: PlaceEntry; page: PageDef }
  | { kind: "settings"; section: Section; view: View; rest: string; query: string }
  | { kind: "flow"; page: PageDef }
  | { kind: "extension"; entry: ExtensionEntry };

export function splitHash(hash: string): { path: string; query: string } {
  const raw = hash.replace(/^#\/?/, "");
  const at = raw.indexOf("?");
  const path = (at < 0 ? raw : raw.slice(0, at)).replace(/\/$/, "");
  return { path, query: at < 0 ? "" : raw.slice(at) };
}

function matched(path: string, address: string): number {
  if (address.endsWith("/"))
    return path.length > address.length && path.startsWith(address) ? address.length : 0;
  return path === address || path.startsWith(`${address}/`) ? address.length : 0;
}

function homeRoute(nav: Nav): Route | undefined {
  const first = nav.places[0];
  return first ? { kind: "place", place: first } : undefined;
}

function settingsRoute(nav: Nav, path: string, query: string): Route | undefined {
  const [, id = "", ...rest] = path.split("/");
  const section = nav.sections.find((s) => s.id === id) ?? nav.sections[0];
  if (!section) return homeRoute(nav);
  const named = section.id === id ? (rest[0] ?? "") : "";
  const view = section.views.find((v) => v.id !== "" && v.id === named) ?? section.views[0];
  if (!view) return homeRoute(nav);
  const left = view.id === "" ? rest : rest.slice(1);
  return { kind: "settings", section, view, rest: section.id === id ? left.join("/") : "", query };
}

export function routeOf(nav: Nav, hash: string): Route | undefined {
  const { path, query } = splitHash(hash);
  if (path === "") return homeRoute(nav);
  if (path === "settings" || path.startsWith("settings/")) return settingsRoute(nav, path, query);
  let best: PageDef | undefined;
  let length = 0;
  for (const p of nav.pages) {
    for (const address of [p.id, ...(p.addresses ?? [])]) {
      const n = matched(path, address);
      if (n > length) {
        best = p;
        length = n;
      }
    }
  }
  for (const p of nav.places) {
    const n = matched(path, p.address);
    if (n >= length && n > 0) return { kind: "place", place: p };
  }
  if (!best) return homeRoute(nav);
  const page = best;
  if (page.id === SETUP_PAGE) return { kind: "flow", page };
  const entry = nav.extensions.find((e) => e.page === page);
  if (entry) return { kind: "extension", entry };
  for (const p of nav.places) {
    if (p.page === page) return { kind: "place", place: p };
    const view = p.views.find((v) => v.page === page);
    if (view) return { kind: "place", place: p, view };
  }
  for (const s of nav.sections) {
    const view = s.views.find((v) => v.page === page);
    if (view) return { kind: "settings", section: s, view, rest: "", query };
  }
  const place = nav.places.find((p) => p.place === page.under) ?? nav.places[0];
  return place ? { kind: "under", place, page } : undefined;
}

export function routePage(route: Route): PageDef {
  switch (route.kind) {
    case "place":
      return route.view?.page ?? route.place.page;
    case "under":
    case "flow":
      return route.page;
    case "settings":
      return route.view.page;
    case "extension":
      return route.entry.page;
    default: {
      const _exhaustive: never = route;
      return _exhaustive;
    }
  }
}

export function routeKey(route: Route): string {
  switch (route.kind) {
    case "place":
      return `place:${route.place.place}`;
    case "under":
      return `under:${route.page.id}`;
    case "settings":
      return `settings:${route.section.id}`;
    case "flow":
      return `flow:${route.page.id}`;
    case "extension":
      return `extension:${route.entry.page.id}`;
    default: {
      const _exhaustive: never = route;
      return _exhaustive;
    }
  }
}

export const GO_KEYS: Readonly<Record<string, GoTarget>> = {
  o: "home",
  h: "home",
  a: "accounts",
  d: "devices",
  u: "usage",
  r: "requests",
  t: "tools",
  e: "extensions",
  s: "settings",
};

export const GO_KEY_OF: Record<GoTarget, string> = {
  home: "O",
  accounts: "A",
  devices: "D",
  usage: "U",
  requests: "R",
  tools: "T",
  extensions: "E",
  settings: "S",
};

export const GO_WAIT_MS = 1500;

export interface KeyPress {
  key: string;
  ctrlKey: boolean;
  metaKey: boolean;
  altKey: boolean;
  shiftKey: boolean;
}

export type GoStep = { kind: "ignore" } | { kind: "wait" } | { kind: "go"; to: GoTarget } | { kind: "drop" };

export function goStep(waiting: boolean, e: KeyPress): GoStep {
  if (e.ctrlKey || e.metaKey || e.altKey) return waiting ? { kind: "drop" } : { kind: "ignore" };
  const key = e.key.toLowerCase();
  if (waiting) {
    const to = Object.hasOwn(GO_KEYS, key) && !e.shiftKey ? GO_KEYS[key] : undefined;
    return to ? { kind: "go", to } : { kind: "drop" };
  }
  return key === "g" && !e.shiftKey ? { kind: "wait" } : { kind: "ignore" };
}

export const goHint = (to: GoTarget): string => t("goHint", { key: GO_KEY_OF[to] });

export function goAddress(nav: Nav, to: GoTarget): string | undefined {
  if (to === "settings") return nav.sections[0]?.address;
  return nav.places.find((p) => p.place === to)?.address;
}

export function isTyping(target: EventTarget | null): boolean {
  if (!(target instanceof Element)) return false;
  if (target.closest("[contenteditable=''], [contenteditable='true']")) return true;
  const field = target.closest("input, textarea, select");
  if (!field) return false;
  if (!(field instanceof HTMLInputElement)) return true;
  return !["checkbox", "radio", "button", "submit", "reset", "range", "color", "file"].includes(field.type);
}
