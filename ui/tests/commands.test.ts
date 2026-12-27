import { describe, expect, test } from "bun:test";
import type { Account } from "../kit/api";
import {
  accountCommands,
  accountSwitches,
  aliasOf,
  arrange,
  type Command,
  fold,
  MAX_PER_GROUP,
  MAX_RECENTS,
  marks,
  openKeys,
  opensMenu,
  opensShortcuts,
  pageCommands,
  pushRecent,
  rank,
  readRecents,
  shortcutRows,
  step,
} from "../kit/commands";
import { buildNav } from "../kit/nav";
import { corePages } from "../kit/pages/core";
import { ADD_ACCOUNT_WORDS } from "../kit/searchWords";

const NOW = Date.parse("2026-11-27T12:00:00Z");
const pages = pageCommands(buildNav(corePages()));
const account = (id: string, more: Partial<Account> = {}): Account => ({
  id,
  source: "login",
  state: "active",
  refreshable: false,
  extension: "pluxy/claude",
  ...more,
});
const accounts = accountCommands(
  [
    account("studio-max", { label: "Studio Max" }),
    account("pro-main", { extension: "pluxy/codex", disabled: true }),
    account("work@example.com", { label: "work@example.com" }),
  ],
  (a) => (a.id === "work@example.com" ? "wo***@e***.com" : (a.label ?? a.id)),
  NOW,
);
const everything = [...pages, ...accounts];
const labels = (list: Command[]) => list.map((c) => c.label);

describe("what it lists", () => {
  test("every place opens with its G shortcut, then Settings, its sections and its views", () => {
    const places = pages.filter((c) => c.id.startsWith("place:"));
    expect(labels(places)).toEqual([
      "Overview",
      "Accounts",
      "Devices",
      "Usage",
      "Requests",
      "Tools",
      "Extensions",
    ]);
    expect(places.map((c) => c.href)).toEqual([
      "#/home",
      "#/accounts",
      "#/devices",
      "#/usage",
      "#/requests",
      "#/tools",
      "#/extensions",
    ]);
    expect(places.map((c) => c.shortcut?.join(" "))).toEqual([
      "G O",
      "G A",
      "G D",
      "G U",
      "G R",
      "G T",
      "G E",
    ]);
    expect(pages.find((c) => c.id === "settings")).toMatchObject({
      label: "Settings",
      href: "#/settings/general",
      shortcut: ["G", "S"],
      suggested: true,
    });
    const sections = pages.filter((c) => c.id.startsWith("section:"));
    expect(labels(sections)).toEqual([
      "General",
      "Alerts",
      "Appearance",
      "Updates",
      "About",
      "Access",
      "History & logs",
      "What you changed",
      "Network",
      "Config file",
    ]);
    const views = pages.filter((c) => c.id.startsWith("view:"));
    expect(views.map((c) => [c.label, c.hint, c.href, c.kind])).toEqual([
      ["Order & fallbacks", "Accounts", "#/routing", "page"],
      ["Request logs", "Requests", "#/failed-requests", "page"],
      ["pluxy's log", "Requests", "#/logs", "page"],
      ["Models", "Tools", "#/models", "page"],
    ]);
    expect(sections.every((c) => c.kind === "setting")).toBe(true);
  });

  test("a setting's row is listed under the page it is on, and opens that page pointed at the row", () => {
    const row = pages.find((c) => c.label === "Keep a conversation on one account");
    expect(row).toMatchObject({
      kind: "setting",
      hint: "Accounts › Order & fallbacks",
      href: "#/routing",
      target: "Keep a conversation on one account",
    });
  });

  test("a page reached from another page is not listed: accounts are by name, adding is an action", () => {
    const hrefs = pages.map((c) => c.href);
    expect(hrefs).not.toContain("#/account");
    expect(hrefs).not.toContain("#/add-account");
    expect(hrefs).not.toContain("#/setup");
  });

  test("an extension's page is listed with the extension it comes from", () => {
    const withPage = pageCommands(
      buildNav([
        ...corePages(),
        {
          id: "ext/test/probe/probe",
          title: "Probe",
          group: "test/probe",
          render: () => null as never,
        },
      ]),
    );
    expect(withPage.find((c) => c.id === "extension:ext/test/probe/probe")).toMatchObject({
      label: "Probe",
      hint: "Probe",
      href: "#/ext/test/probe/probe",
    });
  });

  test("an account is listed by the name pages show, opens its page, and says its provider and condition", () => {
    expect(accounts.map((c) => [c.label, c.hint, c.href])).toEqual([
      ["Studio Max", "Claude · Ready", "#/accounts/studio-max"],
      ["pro-main", "ChatGPT (Codex) · Turned off", "#/accounts/pro-main"],
      ["wo***@e***.com", "Claude · Ready", "#/accounts/work%40example.com"],
    ]);
  });
});

describe("how a query finds things", () => {
  test("every word must be found, and the start of the label beats a word in it, which beats the middle", () => {
    const c = (label: string, extra: Partial<Command> = {}): Command => ({
      id: label,
      kind: "page",
      label,
      icon: "home",
      ...extra,
    });
    expect(rank("acc", c("Accounts"))).toBe(0);
    expect(rank("acc", c("Add an account"))).toBe(1);
    expect(rank("ount", c("Accounts"))).toBe(2);
    expect(rank("claude", c("Studio Max", { hint: "Claude · Ready" }))).toBe(3);
    expect(rank("add acc", c("Add an account"))).toBe(1);
    expect(rank("add xyz", c("Add an account"))).toBeUndefined();
    expect(rank("", c("Accounts"))).toBe(0);
  });

  test("accents and capitals do not matter", () => {
    expect(fold("Café")).toBe("cafe");
    expect(rank("CAFE", { id: "a", kind: "page", label: "Café", icon: "home" })).toBe(0);
  });

  test("it marks what was found in a name, and nothing when the folded text has another length", () => {
    expect(marks("Add an account", "add acc")).toEqual([
      [0, 3],
      [7, 10],
    ]);
    expect(marks("Accounts", "acc cou")).toEqual([[0, 5]]);
    expect(marks("Accounts", "")).toEqual([]);
    expect(marks("Straße", "stra")).toEqual([[0, 4]]);
    expect(marks("ﬁx", "fi")).toEqual([]);
  });
});

describe("what the menu shows", () => {
  const act = (id: string, label: string, more: Partial<Command> = {}): Command => ({
    id: `action:${id}`,
    kind: "action",
    label,
    icon: "plus",
    suggested: true,
    ...more,
  });
  const all = [
    ...everything,
    act("add-account", "Add an account", { keywords: ["new", ...ADD_ACCOUNT_WORDS] }),
    act("appearance", "Switch to dark appearance"),
  ];

  test("with nothing typed: the places, Settings and the actions, not the sections, the rows or the accounts", () => {
    const groups = arrange("", all, []);
    expect(groups.map((g) => g.id)).toEqual(["pages", "actions"]);
    expect(labels(groups[0]?.items ?? [])).toEqual([
      "Overview",
      "Accounts",
      "Devices",
      "Usage",
      "Requests",
      "Tools",
      "Extensions",
      "Settings",
    ]);
    expect(labels(groups[1]?.items ?? [])).toEqual(["Add an account", "Switch to dark appearance"]);
    expect(arrange("   ", all, [])).toEqual(groups);
  });

  test("with nothing typed, the recents come first, once, in the order they were last used", () => {
    const groups = arrange("", all, ["account:studio-max", "view:routing", "page:gone", "place:home"]);
    expect(groups.map((g) => g.id)).toEqual(["recent", "pages", "actions"]);
    expect(labels(groups[0]?.items ?? [])).toEqual(["Studio Max", "Order & fallbacks", "Overview"]);
    expect(labels(groups[1]?.items ?? [])).toEqual([
      "Accounts",
      "Devices",
      "Usage",
      "Requests",
      "Tools",
      "Extensions",
      "Settings",
    ]);
  });

  test("a query shows each group's matches, and the group with the best match comes first", () => {
    const groups = arrange("acc", all, []);
    expect(groups.map((g) => g.id)).toEqual(["pages", "settings", "actions"]);
    expect(labels(groups[0]?.items ?? [])[0]).toBe("Accounts");
    expect(labels(groups[1]?.items ?? [])[0]).toBe("Access");
    expect(labels(groups[2]?.items ?? [])).toEqual(["Add an account"]);
    const both = [...all, ...accountCommands([account("accra")], (a) => a.id, NOW)];
    expect(arrange("acc", both, []).map((g) => g.id)).toEqual(["pages", "accounts", "settings", "actions"]);
    const lead = [
      { id: "page:a", kind: "page" as const, label: "Open the dark room", icon: "home" as const },
      act("dark-mode", "Dark mode"),
    ];
    expect(arrange("dark", lead, []).map((g) => g.id)).toEqual(["actions", "pages"]);
  });

  test("the names CLIProxyAPI and EasyCLIProxyAPI use find pluxy's place, section or action first", () => {
    const first = (query: string) => arrange(query, all, []).flatMap((g) => g.items)[0];
    const firstLabel = (query: string) => first(query)?.label;
    expect(firstLabel("auth files")).toBe("Accounts");
    expect(firstLabel("oauth login")).toBe("Add an account");
    expect(firstLabel("plugin store")).toBe("Extensions");
    expect(firstLabel("agent configuration")).toBe("Tools");
    expect(firstLabel("manage keys")).toBe("Keys for coding tools");
    expect(firstLabel("management key")).toBe("Management key");
    expect(firstLabel("client api keys")).toBe("Keys for coding tools");
    expect(firstLabel("logs viewer")).toBe("pluxy's log");
    for (const query of [
      "fallback chain",
      "which account is used first",
      "routing strategy",
      "fill first",
      "session affinity",
    ])
      expect(first(query)?.href).toBe("#/routing");
    for (const query of ["disable cooling", "retry", "advanced rules"])
      expect(first(query)?.href).toBe("#/routing-rules");
    const quota = arrange("quota management", all, []).flatMap((g) => g.items);
    expect(labels(quota).slice(0, 2)).toEqual(["Overview", "Accounts"]);
  });

  test("a match on a synonym shows the synonym beside the name, and a match on the name shows none", () => {
    const accounts = pages.find((c) => c.id === "place:accounts");
    expect(accounts && aliasOf("auth files", accounts)).toBe("auth files");
    expect(accounts && aliasOf("acc", accounts)).toBeUndefined();
    expect(accounts && aliasOf("", accounts)).toBeUndefined();
  });

  test("an account is found by the name it shows, and by the real name behind a masked one", () => {
    expect(labels(arrange("studio", all, []).flatMap((g) => g.items))).toEqual(["Studio Max"]);
    const masked = arrange("work@example", all, []).flatMap((g) => g.items);
    expect(labels(masked)).toEqual(["wo***@e***.com"]);
    expect(masked.map((c) => aliasOf("work@example", c))).toEqual([undefined]);
    const codex = arrange("codex", all, []);
    expect(labels(codex.find((g) => g.id === "accounts")?.items ?? [])).toEqual(["pro-main"]);
    expect(labels(codex.find((g) => g.id === "pages")?.items ?? [])).toEqual(["Tools"]);
  });

  test("resume finds only turn-on actions, with the named account ahead of a longer match", async () => {
    const turned: unknown[] = [];
    const switches = accountSwitches(
      [
        account("active", { label: "Resume Work" }),
        account("paused", { label: "Workshop", disabled: true, disabled_until: "2026-11-28T00:00:00Z" }),
        account("disabled", { label: "Work", disabled: true }),
      ],
      (a) => a.label ?? a.id,
      async (a, off, until) => {
        turned.push([a.id, off, until]);
        return undefined;
      },
      NOW,
    );
    const found = (query: string) => arrange(query, switches, []).flatMap((g) => g.items);
    expect(found("Work")).toEqual([]);
    expect(labels(found("resume"))).toEqual(["Turn on Workshop", "Turn on Work"]);
    expect(labels(found("resu workshop"))).toEqual(["Turn on Workshop"]);
    const matches = found("RÉSUMÉ Work");
    expect(labels(matches)).toEqual(["Turn on Work", "Turn on Workshop"]);
    await matches[0]?.run?.();
    expect(turned).toEqual([["disabled", false, undefined]]);
  });

  test("a hidden account name finds its turn-on action without becoming a visible alias", () => {
    const switches = accountSwitches(
      [account("private", { label: "work@example.com", disabled: true })],
      () => "wo***@e***.com",
      async () => undefined,
      NOW,
    );
    const query = "resume work@example";
    const matches = arrange(query, switches, []).flatMap((g) => g.items);
    expect(labels(matches)).toEqual(["Turn on wo***@e***.com"]);
    expect(matches.map((c) => aliasOf(query, c))).toEqual([undefined]);
  });

  test("matching account names keep their provider and public ID in the action hint", () => {
    const switches = accountSwitches(
      [
        account("one", { label: "Work", public_id: "acc_12345678", disabled: true }),
        account("two", { label: "Work", public_id: "acc_87654321", disabled: true }),
      ],
      () => "Work",
      async () => undefined,
      NOW,
    );
    const query = "resume Work";
    const matches = arrange(query, switches, []).flatMap((g) => g.items);
    expect(matches.map((c) => aliasOf(query, c) ?? c.hint)).toEqual([
      "Claude · acc_12345678",
      "Claude · acc_87654321",
    ]);
  });

  test("a group shows at most a few matches and says how many more there are", () => {
    const many = Array.from({ length: 12 }, (_, i) => ({
      ...accounts[0],
      id: `account:team-${i}`,
      label: `team-${i}`,
    })) as Command[];
    const [group] = arrange("team", many, []);
    expect(group?.items).toHaveLength(MAX_PER_GROUP);
    expect(group?.more).toBe(12 - MAX_PER_GROUP);
  });

  test("nothing matching is no groups", () => {
    expect(arrange("zzzq", all, [])).toEqual([]);
  });
});

describe("moving, and the recents kept", () => {
  test("arrow keys go round at the ends, and an empty list stays at the first", () => {
    expect(step(0, 1, 3)).toBe(1);
    expect(step(2, 1, 3)).toBe(0);
    expect(step(0, -1, 3)).toBe(2);
    expect(step(0, 1, 0)).toBe(0);
  });

  test("the recents are the last few used, newest first, each once", () => {
    let list: string[] = [];
    for (const id of ["a", "b", "c", "a", "d", "e", "f"]) list = pushRecent(list, id);
    expect(list).toEqual(["f", "e", "d", "a", "c"]);
    expect(list).toHaveLength(MAX_RECENTS);
  });

  test("what was stored is read back, and anything that is not a list of texts is none", () => {
    expect(readRecents(JSON.stringify(["a", "b"]))).toEqual(["a", "b"]);
    expect(readRecents(JSON.stringify(["a", 3, null, "b"]))).toEqual(["a", "b"]);
    expect(readRecents(null)).toEqual([]);
    expect(readRecents("not json")).toEqual([]);
    expect(readRecents('{"a":1}')).toEqual([]);
  });
});

describe("the key that opens it", () => {
  const press = (
    key: string,
    mods: Partial<Record<"ctrlKey" | "metaKey" | "altKey" | "shiftKey", boolean>>,
  ) => ({
    key,
    ctrlKey: false,
    metaKey: false,
    altKey: false,
    shiftKey: false,
    ...mods,
  });

  test("Command K on an Apple computer, Control K elsewhere, and no other chord", () => {
    expect(opensMenu(press("k", { metaKey: true }), true)).toBe(true);
    expect(opensMenu(press("K", { metaKey: true }), true)).toBe(true);
    expect(opensMenu(press("k", { ctrlKey: true }), true)).toBe(false);
    expect(opensMenu(press("k", { ctrlKey: true }), false)).toBe(true);
    expect(opensMenu(press("k", { metaKey: true }), false)).toBe(false);
    expect(opensMenu(press("k", {}), false)).toBe(false);
    expect(opensMenu(press("k", { ctrlKey: true, shiftKey: true }), false)).toBe(false);
    expect(opensMenu(press("j", { ctrlKey: true }), false)).toBe(false);
  });

  test("the Search field shows the keys of this computer", () => {
    expect(openKeys(true)).toEqual(["⌘", "K"]);
    expect(openKeys(false)).toEqual(["Ctrl", "K"]);
  });
});

describe("the shortcut list", () => {
  const press = (key: string, more: Partial<Record<"ctrlKey" | "metaKey" | "altKey", boolean>> = {}) => ({
    key,
    ctrlKey: false,
    metaKey: false,
    altKey: false,
    ...more,
  });

  test("lists the menu, the list itself and every G shortcut the menu shows, in the menu's own words", () => {
    const rows = shortcutRows(pages, false);
    expect(rows.slice(0, 3).map((r) => [r.label, r.keys, r.sequence])).toEqual([
      ["Search pluxy and run actions", ["Ctrl", "K"], false],
      ["Refresh this page", ["R"], false],
      ["Show keyboard shortcuts", ["?"], false],
    ]);
    const fromMenu = pages.flatMap((c) => (c.shortcut ? [[c.label, c.shortcut]] : []));
    expect(rows.slice(3).map((r) => [r.label.replace("Go to ", ""), r.keys])).toEqual(fromMenu);
    expect(rows.slice(3).every((r) => r.sequence)).toBe(true);
    expect(rows.map((r) => r.keys.join(" ")).join("|")).toContain("G R");
  });

  test("a page that is not in the panel is not listed, and the Mac menu key is its own", () => {
    const rows = shortcutRows(
      pages.filter((c) => c.id !== "place:requests"),
      true,
    );
    expect(rows.some((r) => r.label === "Go to Requests")).toBe(false);
    expect(rows[0]?.keys).toEqual(["⌘", "K"]);
  });

  test("? opens it, with or without Shift, and a chord does not", () => {
    expect(opensShortcuts(press("?"))).toBe(true);
    expect(opensShortcuts(press("/"))).toBe(false);
    expect(opensShortcuts(press("?", { ctrlKey: true }))).toBe(false);
    expect(opensShortcuts(press("?", { metaKey: true }))).toBe(false);
    expect(opensShortcuts(press("?", { altKey: true }))).toBe(false);
  });
});

test("the palette finds Devices by devices, home, link and pair", () => {
  const devices = pages.find((c) => c.id === "place:devices");
  if (!devices) throw new Error("no Devices among the commands");
  for (const query of ["devices", "home", "link", "pair"]) {
    expect(rank(query, devices)).toBeDefined();
  }
});
