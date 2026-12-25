import { describe, expect, test } from "bun:test";
import { pageCommands } from "../kit/commands";
import type { PageDef } from "../kit/destinations";
import {
  buildNav,
  goAddress,
  goStep,
  type KeyPress,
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
  test("six places, in the order a person meets them, each on today's page for it", () => {
    expect(panel.places.map((p) => [p.label, p.address, p.page.id])).toEqual([
      ["Home", "home", "home"],
      ["Accounts", "accounts", "accounts"],
      ["Usage", "usage", "usage"],
      ["Requests", "requests", "requests"],
      ["Tools", "tools", "tools"],
      ["Extensions", "extensions", "extensions"],
    ]);
  });

  test("in the panel a place has one view; in the app Tools adds the Launcher and Extensions this computer's add-ons", () => {
    expect(panel.places.every((p) => p.views.length === 0)).toBe(true);
    const views = (nav: typeof app, place: string) =>
      nav.places.find((p) => p.place === place)?.views.map((v) => [v.label, v.address]);
    expect(views(app, "tools")).toEqual([
      ["Coding tools", "tools"],
      ["Launcher", "launcher"],
    ]);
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
    expect(nav.places).toHaveLength(6);
    expect(where(routeOf(nav, "#/ext/test/probe/probe"))).toBe("extension ext/test/probe/probe");
  });

  test("in the app a device package's page joins the same group", () => {
    expect(app.extensions.map((e) => [e.label, e.from])).toEqual([["Notes", "Notes"]]);
  });
});

describe("Settings", () => {
  test("its sections in the panel, grouped: top, pluxy, Connections, bottom", () => {
    expect(panel.sections.map((s) => [s.group, s.label])).toEqual([
      ["top", "General"],
      ["top", "Appearance"],
      ["core", "Routing"],
      ["core", "Models"],
      ["core", "Logs & history"],
      ["core", "Updates"],
      ["connections", "Network"],
      ["connections", "Remote access"],
      ["connections", "Keys & access"],
      ["connections", "Devices"],
      ["bottom", "Config file"],
      ["bottom", "About"],
    ]);
    expect(SETTINGS_GROUPS).toEqual(["top", "core", "connections", "bottom"]);
  });

  test("the app adds Updates to pluxy, and where pluxy runs to Connections", () => {
    expect(app.sections.map((s) => s.label)).toEqual([
      "General",
      "Appearance",
      "Routing",
      "Models",
      "Logs & history",
      "Updates",
      "Network",
      "Remote access",
      "Keys & access",
      "Devices",
      "Where pluxy runs",
      "Config file",
      "About",
    ]);
  });

  test("each section hosts its own page, and multi-view sections name their views, Logs in one row of three", () => {
    const hosts = Object.fromEntries(panel.sections.map((s) => [s.id, s.views.map((v) => v.page.id)]));
    expect(hosts).toEqual({
      general: ["settings"],
      themes: ["themes"],
      routing: ["routing", "routing-rules"],
      models: ["models"],
      logging: ["logging", "logs", "failed-requests"],
      updates: ["updates"],
      network: ["network"],
      remote: ["remote-access"],
      access: ["access"],
      devices: ["devices"],
      "config-file": ["config"],
      about: ["about"],
    });
    expect(panel.sections.find((s) => s.id === "routing")?.views.map((v) => [v.id, v.label])).toEqual([
      ["", "Order & fallbacks"],
      ["rules", "Rules"],
    ]);
    expect(panel.sections.find((s) => s.id === "logging")?.views.map((v) => [v.id, v.label])).toEqual([
      ["", "Settings"],
      ["log", "Log"],
      ["failed", "Failed requests"],
    ]);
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
    expect(at("#/settings/routing")).toBe("settings routing");
    expect(at("#/settings/routing/rules")).toBe("settings routing/rules");
    expect(at("#/settings/logging/log")).toBe("settings logging/log");
    expect(at("#/settings/logging/log/trace-1")).toBe("settings logging/log +trace-1");
    expect(at("#/settings/logging/failed")).toBe("settings logging/failed");
    expect(at("#/settings/logging/failed/trace-1")).toBe("settings logging/failed +trace-1");
    expect(at("#/settings/updates")).toBe("settings updates");
    expect(at("#/settings/updates/app")).toBe("settings updates/app");
    expect(at("#/settings/nowhere")).toBe("settings general");
    expect(at("#/device/pluxy/notes/notes")).toBe("extension device/pluxy/notes/notes");
    expect(at("#/nowhere")).toBe("place home");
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
    for (const query of [
      "fill first",
      "session affinity",
      "disable cooling",
      "retry",
      "cooldown",
      "paid credits",
    ])
      expect(firstHref(query)).toBe("#/settings/routing/rules");
    expect(firstHref("routing strategy")).toBe("#/settings/routing");
    expect(firstHref("round-robin")).toBe("#/settings/routing");
    expect(firstHref("client api keys")).toBe("#/settings/access");
    expect(firstHref("logs viewer")).toBe("#/settings/logging");
    expect(firstHref("config panel")).toBe("#/settings/config-file");
    expect(firstHref("remote management")).toBe("#/settings/access");
    expect(firstHref("allow lan")).toBe("#/settings/network");
    expect(firstHref("model list")).toBe("#/settings/models");
    expect(firstHref("start at boot")).toBe("#/settings/about");
  });

  test("a row that matches as well as its section comes first", () => {
    expect(findSettings("session affinity", settings)[0]).toMatchObject({
      label: "Keep a conversation on one account",
      href: "#/settings/routing/rules",
    });
  });

  test("nothing typed finds nothing, and the list is kept short", () => {
    expect(findSettings("", settings)).toEqual([]);
    expect(findSettings("e", settings).length).toBeLessThanOrEqual(12);
  });
});
