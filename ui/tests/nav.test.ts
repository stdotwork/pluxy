import { describe, expect, test } from "bun:test";
import { pageCommands } from "../kit/commands";
import type { PageDef } from "../kit/destinations";
import {
  buildNav,
  goAddress,
  goStep,
  type KeyPress,
  movedAddress,
  type Route,
  routeOf,
  routePage,
  SETTINGS_GROUPS,
} from "../kit/nav";
import { corePages } from "../kit/pages/core";
import { findSettings } from "../kit/settingsModal";

const page = (id: string, more: Partial<PageDef> = {}): PageDef => ({
  id,
  title: id,
  render: () => null as never,
  ...more,
});

const panel = buildNav(corePages());
const appPages = [
  ...corePages(),
  page("connection", { title: "Where pluxy runs" }),
  page("versions", { title: "Updates" }),
  page("device", { title: "Add-ons" }),
  page("launcher", { title: "Launcher" }),
  page("claude-code", { title: "Claude Code", under: "tools" }),
  page("device/pluxy/notes/notes", { title: "Notes", group: "pluxy/notes" }),
];
const app = buildNav(appPages);

const where = (route: Route | undefined): string => {
  if (!route) return "nothing";
  switch (route.kind) {
    case "place":
      return `place ${route.place.place}${route.view ? ` view ${route.view.id}` : ""}`;
    case "under":
      return `under ${route.place.place}: ${route.page.id}`;
    case "settings":
      return `settings ${route.section.id}${route.view.id ? `/${route.view.id}` : ""}${route.rest ? ` +${route.rest}` : ""}`;
    case "flow":
      return `flow ${route.page.id}`;
    case "extension":
      return `extension ${route.entry.page.id}`;
    default: {
      const _exhaustive: never = route;
      return _exhaustive;
    }
  }
};

describe("the places", () => {
  test("seven places, in the order a person meets them, each on today's page for it", () => {
    expect(panel.places.map((p) => [p.label, p.address, p.page.id])).toEqual([
      ["Home", "home", "home"],
      ["Accounts", "accounts", "accounts"],
      ["Devices", "devices", "devices"],
      ["Usage", "usage", "usage"],
      ["Requests", "requests", "requests"],
      ["Tools", "tools", "tools"],
      ["Extensions", "extensions", "extensions"],
    ]);
  });

  test("Accounts holds the order, the fallbacks; Requests the logs; Tools the models", () => {
    const views = (nav: typeof app, place: string) =>
      nav.places.find((p) => p.place === place)?.views.map((v) => [v.label, v.address]);
    expect(views(panel, "accounts")).toEqual([
      ["All accounts", "accounts"],
      ["Order & fallbacks", "routing"],
    ]);
    expect(views(panel, "requests")).toEqual([
      ["All requests", "requests"],
      ["Failed requests", "failed-requests"],
      ["pluxy's log", "logs"],
    ]);
    expect(views(panel, "tools")).toEqual([
      ["Coding tools", "tools"],
      ["Models", "models"],
    ]);
    expect(views(app, "tools")).toEqual([
      ["Coding tools", "tools"],
      ["Models", "models"],
      ["Launcher", "launcher"],
    ]);
    expect(views(panel, "extensions")).toEqual([]);
    expect(views(app, "extensions")).toEqual([
      ["On pluxy", "extensions"],
      ["On this computer", "device"],
    ]);
  });

  test("a place with no page is left out, and Setup is a flow outside them", () => {
    const nav = buildNav([page("home"), page("setup")]);
    expect(nav.places.map((p) => p.place)).toEqual(["home"]);
    expect(nav.setup?.id).toBe("setup");
    expect(where(routeOf(nav, "#/setup"))).toBe("flow setup");
  });
});

describe("the extension group", () => {
  test("is empty with no extension page, so the sidebar shows no group", () => {
    expect(panel.extensions).toEqual([]);
  });

  test("lists each extension's page with the extension it comes from, after the places", () => {
    const nav = buildNav([
      ...corePages(),
      page("ext/test/probe/probe", { title: "Probe page", group: "test/probe" }),
      page("ext/demo/aurora-tools/usage", { title: "Usage chart", group: "demo/aurora-tools" }),
    ]);
    expect(nav.extensions.map((e) => [e.label, e.from, e.address])).toEqual([
      ["Probe page", "Probe", "ext/test/probe/probe"],
      ["Usage chart", "Aurora tools", "ext/demo/aurora-tools/usage"],
    ]);
    expect(nav.places).toHaveLength(7);
    expect(where(routeOf(nav, "#/ext/test/probe/probe"))).toBe("extension ext/test/probe/probe");
  });

  test("in the app a device package's page joins the same group", () => {
    expect(app.extensions.map((e) => [e.label, e.from])).toEqual([["Notes", "Notes"]]);
  });
});

describe("Settings", () => {
  test("its sections in the panel, grouped as a person thinks of them", () => {
    expect(panel.sections.map((s) => [s.group, s.label])).toEqual([
      ["top", "General"],
      ["top", "Appearance"],
      ["top", "Updates"],
      ["top", "About"],
      ["core", "Access"],
      ["core", "History & logs"],
      ["core", "What you changed"],
      ["bottom", "Network"],
      ["bottom", "Config file"],
    ]);
    expect(SETTINGS_GROUPS).toEqual(["top", "core", "bottom"]);
  });

  test("the app adds where pluxy runs, first under This pluxy", () => {
    expect(app.sections.filter((s) => s.group === "core").map((s) => s.label)).toEqual([
      "Where pluxy runs",
      "Access",
      "History & logs",
      "What you changed",
    ]);
  });

  test("the old Remote access address opens Access", () => {
    expect(movedAddress("#/settings/remote")).toBe("#/settings/access");
  });

  test("each section hosts its own page, and multi-view sections name their views", () => {
    const hosts = Object.fromEntries(panel.sections.map((s) => [s.id, s.views.map((v) => v.page.id)]));
    expect(hosts).toEqual({
      general: ["settings"],
      themes: ["themes"],
      logging: ["logging"],
      updates: ["updates"],
      network: ["network"],
      access: ["access"],
      changed: ["changed-settings"],
      "config-file": ["config"],
      about: ["about"],
    });
    expect(panel.sections.find((s) => s.id === "updates")?.views.map((v) => [v.id, v.label])).toEqual([
      ["", "Checks"],
    ]);
    expect(app.sections.find((s) => s.id === "updates")?.views.map((v) => [v.id, v.label])).toEqual([
      ["", "Checks"],
      ["app", "Versions"],
    ]);
  });
});

describe("a page under a place", () => {
  test("opens under the place it names", () => {
    const nav = buildNav([
      ...corePages(),
      page("probe", { under: "tools" }),
      page("clock", { under: "extensions" }),
    ]);
    expect(where(routeOf(nav, "#/probe"))).toBe("under tools: probe");
    expect(where(routeOf(nav, "#/clock"))).toBe("under extensions: clock");
  });

  test("a page in no place opens under Home", () => {
    const nav = buildNav([...corePages(), page("stray")]);
    expect(where(routeOf(nav, "#/stray"))).toBe("under home: stray");
  });

  test("the extension's own page is under Extensions", () => {
    const route = routeOf(panel, "#/extensions/acme/sunset-themes");
    expect(route?.kind === "under" && [route.place.place, route.page.id]).toEqual([
      "extensions",
      "extension",
    ]);
  });

  test("is kept out of the Settings sections, and out of the group of extension pages", () => {
    const nav = buildNav([...corePages(), page("probe", { title: "Probe", under: "tools" })]);
    expect(nav.sections.map((s) => s.id)).not.toContain("probe");
    expect(nav.sections.map((s) => s.id)).not.toContain("extension");
    expect(nav.sections.map((s) => s.id)).toEqual(panel.sections.map((s) => s.id));
    expect(nav.extensions).toEqual([]);
    expect(nav.pages.map((p) => p.id)).toContain("probe");
  });
});

describe("addresses", () => {
  test("each place, view, settings section and page opens where it now lives", () => {
    const at = (hash: string) => where(routeOf(app, hash));
    expect(at("")).toBe("place home");
    expect(at("#/")).toBe("place home");
    expect(at("#/home")).toBe("place home");
    expect(at("#/usage")).toBe("place usage");
    expect(at("#/requests?failed=1")).toBe("place requests");
    expect(at("#/launcher")).toBe("place tools view launcher");
    expect(at("#/device")).toBe("place extensions view device");
    expect(at("#/accounts/acc_1/sign-in")).toBe("under accounts: account");
    expect(at("#/add-account")).toBe("under accounts: add-account");
    expect(at("#/claude-code")).toBe("under tools: claude-code");
    expect(at("#/extensions")).toBe("place extensions");
    expect(at("#/extensions?view=add&q=clock")).toBe("place extensions");
    expect(at("#/extensions/acme/sunset-themes")).toBe("under extensions: extension");
    expect(at("#/settings")).toBe("settings general");
    expect(at("#/routing")).toBe("place accounts view routing");
    expect(at("#/routing-rules")).toBe("under accounts: routing-rules");
    expect(at("#/models")).toBe("place tools view models");
    expect(at("#/logs")).toBe("place requests view logs");
    expect(at("#/failed-requests/trace-1")).toBe("place requests view failed-requests");
    expect(at("#/settings/updates")).toBe("settings updates");
    expect(at("#/settings/updates/app")).toBe("settings updates/app");
    expect(at("#/settings/nowhere")).toBe("settings general");
    expect(at("#/device/pluxy/notes/notes")).toBe("extension device/pluxy/notes/notes");
    expect(at("#/nowhere")).toBe("place home");
  });

  test("what left Settings keeps its old addresses, with what followed them", () => {
    expect(movedAddress("#/settings/routing")).toBe("#/routing");
    expect(movedAddress("#/settings/routing/")).toBe("#/routing");
    expect(movedAddress("#/settings/routing/rules")).toBe("#/routing-rules");
    expect(movedAddress("#/settings/models?q=gpt")).toBe("#/models?q=gpt");
    expect(movedAddress("#/settings/logging/log")).toBe("#/logs");
    expect(movedAddress("#/settings/logging/log/trace%2F1")).toBe("#/failed-requests/trace%2F1");
    expect(movedAddress("#/logs/trace-1")).toBe("#/failed-requests/trace-1");
    expect(movedAddress("#/settings/logging/failed/trace-1")).toBe("#/failed-requests/trace-1");
    for (const stays of ["", "#/settings", "#/settings/logging", "#/settings/modelsets", "#/routing"])
      expect(movedAddress(stays)).toBeUndefined();
  });

  test("a settings address keeps what follows its question mark for the hosted page", () => {
    const route = routeOf(panel, "#/settings/config-file?account=acc_1");
    expect(route?.kind === "settings" && route.query).toBe("?account=acc_1");
    expect(route && routePage(route).id).toBe("config");
  });
});

describe("G then a letter", () => {
  const key = (k: string, more: Partial<KeyPress> = {}): KeyPress => ({
    key: k,
    ctrlKey: false,
    metaKey: false,
    altKey: false,
    shiftKey: false,
    ...more,
  });

  test("G waits for the next key, which names a place or Settings", () => {
    expect(goStep(false, key("g"))).toEqual({ kind: "wait" });
    for (const [k, to] of [
      ["h", "home"],
      ["a", "accounts"],
      ["u", "usage"],
      ["r", "requests"],
      ["t", "tools"],
      ["e", "extensions"],
      ["s", "settings"],
    ] as const)
      expect(goStep(true, key(k))).toEqual({ kind: "go", to });
    expect(goStep(true, key("H"))).toEqual({ kind: "go", to: "home" });
  });

  test("any other key, a chord or a shifted G does nothing", () => {
    expect(goStep(false, key("h"))).toEqual({ kind: "ignore" });
    expect(goStep(false, key("g", { ctrlKey: true }))).toEqual({ kind: "ignore" });
    expect(goStep(false, key("G", { shiftKey: true }))).toEqual({ kind: "ignore" });
    expect(goStep(true, key("x"))).toEqual({ kind: "drop" });
    expect(goStep(true, key("h", { metaKey: true }))).toEqual({ kind: "drop" });
  });

  test("each target has an address in the panel", () => {
    expect(goAddress(panel, "usage")).toBe("usage");
    expect(goAddress(panel, "settings")).toBe("settings/general");
    expect(goAddress(buildNav([]), "settings")).toBeUndefined();
  });
});

describe("settings search", () => {
  const settings = pageCommands(panel).filter((c) => c.kind === "setting");
  const firstHref = (query: string) => findSettings(query, settings)[0]?.href;

  test("finds sections and rows by their own words", () => {
    expect(firstHref("logging")).toBe("#/settings/logging");
    expect(findSettings("hide names", settings)[0]).toMatchObject({
      label: "Hide names",
      href: "#/settings/general",
      target: "Hide names",
    });
  });

  test("finds them by the words CLIProxyAPI and EasyCLIProxyAPI use, and by plain synonyms", () => {
    for (const query of ["disable cooling", "retry", "cooldown"])
      expect(firstHref(query)).toBe("#/routing-rules");
    for (const query of ["fill first", "session affinity", "paid credits", "routing strategy", "round-robin"])
      expect(firstHref(query)).toBe("#/routing");
    expect(firstHref("client api keys")).toBe("#/tools");
    expect(firstHref("config panel")).toBe("#/settings/config-file");
    expect(firstHref("remote management")).toBe("#/settings/access");
    expect(firstHref("allow lan")).toBe("#/settings/access");
    expect(firstHref("model list")).toBe("#/models");
    expect(firstHref("start at boot")).toBe("#/settings/general");
  });

  test("a config file key finds its row only when it is typed as one", () => {
    expect(findSettings("usage.max_events", settings).map((c) => c.label)).toEqual([
      "Recent requests kept in memory",
    ]);
    expect(findSettings("max_events", settings)).toHaveLength(1);
    expect(findSettings("catalogue_refresh", settings)[0]?.label).toBe(
      "Keep model prices and limits up to date",
    );
    expect(findSettings("refresh", settings)).toEqual([]);
  });

  test("a row that matches as well as its section comes first", () => {
    expect(findSettings("session affinity", settings)[0]).toMatchObject({
      label: "Keep a conversation on one account",
      href: "#/routing",
    });
  });

  test("nothing typed finds nothing, and the list is kept short", () => {
    expect(findSettings("", settings)).toEqual([]);
    expect(findSettings("e", settings).length).toBeLessThanOrEqual(12);
  });
});
