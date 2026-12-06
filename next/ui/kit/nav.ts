import type { PageDef } from "./destinations";
import type { IconName } from "./icons";
import { strings } from "./strings";

const t = strings("nav", {
  "place.home": "Home",
  "place.accounts": "Accounts",
  "place.usage": "Usage",
  "place.requests": "Requests",
  "place.tools": "Tools",
  "place.extensions": "Extensions",
  settings: "Settings",
  "group.core": "pluxy",
  "group.connections": "Connections",
  "section.general": "General",
  "section.themes": "Appearance",
  "section.routing": "Routing",
  "section.models": "Models",
  "section.logging": "Logs & history",
  "section.updates": "Updates",
  "section.network": "Network",
  "section.access": "Keys & access",
  "section.config-file": "Config file",
  "section.about": "About",
  "view.tools": "Coding tools",
  "view.launcher": "Launcher",
  "view.extensions": "On pluxy",
  "view.device": "On this computer",
  "view.routing": "Order & fallbacks",
  "view.routing-rules": "Rules",
  "view.logging": "Settings",
  "view.logs": "Log",
  "view.updates": "Checks",
  "view.versions": "Versions",
  extensionPages: "From extensions",
  goHint: "G then {key}",
});

export const PLACES = ["home", "accounts", "usage", "requests", "tools", "extensions"] as const;
export type Place = (typeof PLACES)[number];
const isPlace = (s: string): s is Place => (PLACES as readonly string[]).includes(s);
export type GoTarget = Place | "settings";

export const PLACE_ICONS: Record<Place, IconName> = {
  home: "home",
  accounts: "accounts",
  usage: "usage",
  requests: "activity",
  tools: "tools",
  extensions: "extensions",
};

const PLACE_PAGES: Record<Place, string> = {
  home: "status",
  accounts: "accounts",
  usage: "activity/usage",
  requests: "usage",
  tools: "tools",
  extensions: "extensions",
};

const PLACE_VIEWS: Partial<Record<Place, string[]>> = {
  tools: ["launcher"],
  extensions: ["device"],
};

export const placeLabel = (place: Place): string => t(`place.${place}`);
export const settingsLabel = (): string => t("settings");
export const extensionPagesLabel = (): string => t("extensionPages");

export const SETTINGS_GROUPS = ["top", "core", "connections", "bottom"] as const;
export type SettingsGroup = (typeof SETTINGS_GROUPS)[number];

export function groupLabel(group: SettingsGroup): string | undefined {
  if (group === "core") return t("group.core");
  if (group === "connections") return t("group.connections");
  return undefined;
}

const SECTION_IDS = [
  "general",
  "themes",
  "routing",
  "models",
  "logging",
  "updates",
  "network",
  "access",
  "connection",
  "sharing",
  "config-file",
  "about",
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
  { id: "themes", group: "top", icon: "appearance", views: [{ id: "", page: "themes" }] },
  {
    id: "routing",
    group: "core",
    icon: "routing",
    views: [
      { id: "", page: "routing" },
      { id: "rules", page: "routing-rules" },
    ],
  },
  { id: "models", group: "core", icon: "extensions", views: [{ id: "", page: "models" }] },
  {
    id: "logging",
    group: "core",
    icon: "log",
    views: [
      { id: "", page: "logging" },
      { id: "log", page: "logs" },
    ],
  },
  {
    id: "updates",
    group: "core",
    icon: "download",
    views: [
      { id: "", page: "updates" },
      { id: "app", page: "versions" },
    ],
  },
  {
    id: "network",
    group: "connections",
    icon: "globe",
    views: [{ id: "", page: "network" }],
  },
  { id: "access", group: "connections", icon: "key", views: [{ id: "", page: "access" }] },
  { id: "connection", group: "connections", icon: "computer", views: [{ id: "", page: "connection" }] },
  { id: "sharing", group: "connections", icon: "share", views: [{ id: "", page: "sharing" }] },
  { id: "config-file", group: "bottom", icon: "file", views: [{ id: "", page: "config" }] },
  { id: "about", group: "bottom", icon: "info", views: [{ id: "", page: "about" }] },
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
  "tools",
  "launcher",
  "extensions",
  "device",
  "routing",
  "routing-rules",
  "logging",
  "logs",
  "updates",
  "versions",
] as const;
type ViewPage = (typeof VIEW_PAGES)[number];
const isViewPage = (id: string): id is ViewPage => (VIEW_PAGES as readonly string[]).includes(id);
const viewLabel = (page: PageDef): string =>
  isViewPage(page.id) ? t(`view.${page.id}`) : (page.label ?? page.title);

const isSectionId = (id: string): id is SectionId => (SECTION_IDS as readonly string[]).includes(id);
const titledByPage = (id: SectionId): id is "connection" | "sharing" =>
  id === "connection" || id === "sharing";
const sectionLabel = (id: string, page: PageDef): string =>
  isSectionId(id) && !titledByPage(id) ? t(`section.${id}`) : (page.label ?? page.title);

export const sectionAddress = (section: string, view = ""): string =>
  view ? `settings/${section}/${view}` : `settings/${section}`;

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
    const page = byId.get(PLACE_PAGES[place]);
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
  const known = new Set<string>([
    ...Object.values(PLACE_PAGES),
    ...Object.values(PLACE_VIEWS).flat(),
    ...SECTIONS.flatMap((s) => s.views.map((v) => v.page)),
    SETUP_PAGE,
  ]);
  for (const page of pages) {
    if (
      known.has(page.id) ||
      page.group !== undefined ||
      page.under !== undefined ||
      page.dest !== "settings"
    )
      continue;
    const label = page.label ?? page.title;
    sections.push({
      id: page.id,
      group: "bottom",
      label,
      icon: "settings",
      address: sectionAddress(page.id),
      views: [{ id: "", label, page, address: sectionAddress(page.id) }],
    });
  }
  sections.sort((a, b) => SETTINGS_GROUPS.indexOf(a.group) - SETTINGS_GROUPS.indexOf(b.group));

  const extensions: ExtensionEntry[] = pages.flatMap((page) =>
    page.group === undefined
      ? []
      : [{ page, label: page.label ?? page.title, from: packageName(page.group), address: page.id }],
  );

  return { pages, places, sections, extensions, setup: byId.get(SETUP_PAGE) };
}

const DEST_PLACE: Record<PageDef["dest"], Place> = {
  home: "home",
  accounts: "accounts",
  activity: "requests",
  tools: "tools",
  settings: "home",
};

export type Route =
  | { kind: "place"; place: PlaceEntry; view?: View }
  | { kind: "under"; place: PlaceEntry; page: PageDef }
  | { kind: "settings"; section: Section; view: View; rest: string; query: string }
  | { kind: "flow"; page: PageDef }
  | { kind: "extension"; entry: ExtensionEntry };

const REDIRECTS: [RegExp, string][] = [
  [/^status$/, "home"],
  [/^quota$/, "accounts"],
  [/^activity$/, "requests"],
  [/^activity\/usage$/, "usage"],
  [/^settings$/, "settings/general"],
  [/^settings\/client-keys(?:\/.*)?$/, "settings/access"],
  [/^settings\/remote-access(?:\/.*)?$/, "settings/network"],
  [/^settings\/diagnostics\/log(?:\/.*)?$/, "settings/logging/log"],
  [/^settings\/diagnostics(?:\/.*)?$/, "settings/about"],
  [/^themes$/, "settings/themes"],
  [/^routing$/, "settings/routing"],
  [/^config\/source(?:\/.*)?$/, "settings/config-file"],
  [/^config\/logging(?:\/.*)?$/, "settings/logging"],
  [/^config\/(?:connectivity|advanced|keys)(?:\/.*)?$/, "settings/access"],
  [/^config(?:\/.*)?$/, "settings/network"],
  [/^logs$/, "settings/logging/log"],
  [/^system$/, "settings/about"],
  [/^connection$/, "settings/connection"],
  [/^versions$/, "settings/updates/app"],
];

export function splitHash(hash: string): { path: string; query: string } {
  const raw = hash.replace(/^#\/?/, "");
  const at = raw.indexOf("?");
  const path = (at < 0 ? raw : raw.slice(0, at)).replace(/\/$/, "");
  return { path, query: at < 0 ? "" : raw.slice(at) };
}

export function redirectOf(hash: string): string | undefined {
  const { path, query } = splitHash(hash);
  for (const [from, to] of REDIRECTS) if (from.test(path)) return `#/${to}${query}`;
  return undefined;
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
  const home = page.under !== undefined && isPlace(page.under) ? page.under : DEST_PLACE[page.dest];
  const place = nav.places.find((p) => p.place === home) ?? nav.places[0];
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
  h: "home",
  a: "accounts",
  u: "usage",
  r: "requests",
  t: "tools",
  e: "extensions",
  s: "settings",
};

export const GO_KEY_OF: Record<GoTarget, string> = {
  home: "H",
  accounts: "A",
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
