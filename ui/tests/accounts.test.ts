import { expect, test } from "bun:test";
import type { Account } from "../kit/api";
import {
  accountSearch,
  accountsAddress,
  accountsHash,
  arrange,
  batchTargets,
  factsLine,
  firstNeeding,
  linesOf,
  nameProblem,
  orderWord,
  providerAccountsHash,
  providerPick,
  sectionsOf,
  showOf,
  signsInWith,
} from "../kit/pages/accounts.helpers";
import type { Turns } from "../kit/pages/turns";
import { accountCondition } from "../kit/parts";
import { clockText } from "../kit/time";

const NOW = new Date(2026, 10, 27, 12).getTime();
const at = (minutes: number) => new Date(NOW + minutes * 60_000).toISOString();

const account = (id: string, more: Partial<Account> = {}): Account => ({
  id,
  source: "login",
  state: "active",
  refreshable: false,
  extension: "pluxy/claude",
  ...more,
});

const sectionsFor = (list: Account[], more: Partial<Parameters<typeof sectionsOf>[0]> = {}) =>
  sectionsOf({
    accounts: list,
    windows: new Map(),
    statusFailed: false,
    now: NOW,
    mask: (name) => name,
    ...more,
  });
const lineOf = (list: Account[], id: string, more: Partial<Parameters<typeof sectionsOf>[0]> = {}) => {
  const found = linesOf(sectionsFor(list, more)).find((l) => l.account.id === id);
  if (!found) throw new Error(`no line for ${id}`);
  return found;
};

test("sections follow the AI services; inside one, the pool serving requests comes first, then kept aside, then quota only", () => {
  const sections = sectionsFor([
    account("quota", { kind: "oauth", quota_only: true }),
    account("key", { kind: "api_key" }),
    account("sub", { kind: "oauth" }),
    account("gem", { extension: "pluxy/gemini", kind: "oauth" }),
  ]);
  expect(sections.map((s) => s.name)).toEqual(["Claude", "Gemini"]);
  expect(sections[0]?.groups.map((g) => [g.key, g.lines.map((l) => l.account.id)])).toEqual([
    ["main", ["sub"]],
    ["aside", ["key"]],
    ["quota", ["quota"]],
  ]);
});

test("rows come serving first by core's order, then waiting by when they are back, then needing you, then off", () => {
  const cooling = (minutes: number) => [
    { scope: "account" as const, kind: "rate_limit" as const, until: at(minutes) },
  ];
  const list = [
    account("off", { disabled: true, priority: 9 }),
    account("signed-out", { state: "reauth_required" }),
    account("late", { cooldowns: cooling(30) }),
    account("soon", { cooldowns: cooling(10) }),
    account("zeta"),
    account("alpha"),
    account("top", { priority: 5 }),
  ];
  const ids = (turns?: Map<string, Turns>) => linesOf(sectionsFor(list, { turns })).map((l) => l.account.id);
  const rest = ["soon", "late", "signed-out", "off"];
  expect(ids()).toEqual(["top", "zeta", "alpha", ...rest]);
  const groups = [["top"], ["alpha", "zeta"]];
  expect(ids(new Map([["pluxy/claude", { model: "opus", groups }]]))).toEqual([
    "top",
    "zeta",
    "alpha",
    ...rest,
  ]);
  const split = [["top"], ["alpha"], ["zeta"]];
  expect(ids(new Map([["pluxy/claude", { model: "opus", groups: split }]]))).toEqual([
    "top",
    "alpha",
    "zeta",
    ...rest,
  ]);
});

test("a line says when it is in use or next; a lone account and one that is out never do", () => {
  const turns = new Map([["pluxy/claude", { model: "opus", groups: [["a"], ["b"], ["c"]] }]]);
  const turnsFor = (list: Account[], ...using: string[]) =>
    linesOf(sectionsFor(list, { turns, inUse: (a) => using.includes(a.id) })).map((l) => [
      l.account.id,
      l.turn,
    ]);
  const three = [account("a"), account("b"), account("c")];
  expect(turnsFor(three, "a")).toEqual([
    ["a", "now"],
    ["b", "next"],
    ["c", undefined],
  ]);
  expect(turnsFor([account("a")], "a")).toEqual([["a", undefined]]);
  expect(turnsFor([account("a", { disabled: true }), account("b"), account("c")], "a", "b")).toEqual([
    ["b", "now"],
    ["c", "next"],
    ["a", undefined],
  ]);
  const aside = [
    account("a", { kind: "oauth" }),
    account("b", { kind: "oauth" }),
    account("k", { kind: "api_key" }),
  ];
  expect(turnsFor(aside, "k").at(-1)).toEqual(["k", "now"]);
});

test("a section counts the accounts that share the work, without the ones turned off or kept aside", () => {
  const [section] = sectionsFor([
    account("one", { kind: "oauth", priority: 5 }),
    account("two", { kind: "oauth", state: "reauth_required" }),
    account("off", { kind: "oauth", disabled: true }),
    account("key", { kind: "api_key" }),
  ]);
  expect([section?.glance.serving, section?.glance.counted]).toEqual([1, 2]);
});

test("each line carries its state: the word, and the one fix", () => {
  const soon = at(5);
  const list = [
    account("signed-out", { state: "reauth_required", kind: "oauth" }),
    account("cooling", { kind: "oauth", cooldowns: [{ scope: "account", kind: "rate_limit", until: soon }] }),
    account("off", { kind: "oauth", disabled: true }),
    account("ok", { kind: "oauth" }),
  ];
  const summary = (id: string) => {
    const s = lineOf(list, id).status;
    return [s.word, s.group, s.fix?.label];
  };
  expect(summary("signed-out")).toEqual(["Needs sign-in", "needs", "Sign in again"]);
  expect(lineOf(list, "signed-out").status.sentence).toBe("Claude ended its sign-in.");
  expect(summary("cooling")).toEqual(["Paused", "waiting", "Try again now"]);
  expect(summary("off")).toEqual(["Turned off", "off", "Turn on"]);
  expect(summary("ok")).toEqual(["Ready", "serving", undefined]);
});

test("a refused sign-in whose token still serves says until when pluxy sends it requests", () => {
  const signedOut = (id: string, more: Partial<Account> = {}) =>
    account(id, { state: "reauth_required", kind: "oauth", expires_at: (NOW + 30 * 60_000) / 1000, ...more });
  const list = [
    signedOut("lasting", { serves_until: at(30) }),
    signedOut("ran-out", { serves_until: at(-1), expires_at: (NOW - 60_000) / 1000 }),
    signedOut("token-refused"),
    signedOut("taken-out", {
      serves_until: at(30),
      health: {
        state: "needs_login",
        failures: { count: 3, since: at(-10), last: at(-1), code: "auth", status: 401 },
        action: "sign_in",
      },
    }),
  ];
  const s = lineOf(list, "lasting").status;
  expect([s.word, s.group, s.fix?.label]).toEqual(["Needs sign-in", "needs", "Sign in again"]);
  expect(s.sentence).toBe(
    `Claude ended its sign-in. pluxy still sends it requests until its sign-in runs out at ${clockText(NOW + 30 * 60_000, NOW)}.`,
  );
  expect(lineOf(list, "ran-out").status.sentence).toBe("Claude ended its sign-in.");
  expect(lineOf(list, "token-refused").status.sentence).toBe("Claude ended its sign-in.");
  expect(lineOf(list, "taken-out").status.sentence).toBe(
    "Claude ended its sign-in. It was refused 3 times in a row. pluxy tries it again when a request needs it.",
  );
});

test("showOf puts each line in one list: kept aside and quota only apart, not checked when status is unread", () => {
  const list = [
    account("ok", { kind: "oauth" }),
    account("wait", { cooldowns: [{ scope: "account", kind: "rate_limit", until: at(10) }] }),
    account("need", { state: "reauth_required" }),
    account("off", { disabled: true }),
    account("key", { kind: "api_key" }),
    account("quota", { quota_only: true }),
  ];
  const shows = (statusFailed: boolean) =>
    Object.fromEntries(linesOf(sectionsFor(list, { statusFailed })).map((l) => [l.account.id, showOf(l)]));
  expect(shows(false)).toEqual({
    ok: "serving",
    wait: "waiting",
    need: "needs",
    off: "off",
    key: "aside",
    quota: "quota",
  });
  expect(shows(true)).toMatchObject({ ok: "unchecked", wait: "unchecked", need: "needs", off: "off" });
});

test("the facts line leaves out every zero count", () => {
  const facts = (list: Account[], statusFailed = false) =>
    factsLine({ lines: linesOf(sectionsFor(list, { statusFailed })) }).map((f) => [f.text, f.count]);
  expect(
    facts([
      account("a"),
      account("b", { extension: "pluxy/gemini" }),
      account("c", { state: "reauth_required" }),
      account("d", { disabled: true }),
    ]),
  ).toEqual([
    ["Needs you", 1],
    ["Ready", 2],
    ["Turned off", 1],
  ]);
  expect(facts([account("a")])).toEqual([["Ready", 1]]);
  expect(
    facts([
      account("a", { state: "reauth_required" }),
      account("b", { health: { state: "banned" } }),
      account("c", { cooldowns: [{ scope: "account", kind: "rate_limit", until: at(5) }] }),
    ]),
  ).toEqual([
    ["Needs you", 2],
    ["Waiting", 1],
  ]);
  expect(facts([account("a"), account("b")], true)).toEqual([["Not checked", 2]]);
});

test("the facts line counts kept aside and quota only apart, and counts every account waiting", () => {
  const list = [
    account("sub", { kind: "oauth" }),
    account("key", { kind: "api_key" }),
    account("quota", { kind: "oauth", quota_only: true }),
    account("w1", { kind: "oauth", cooldowns: [{ scope: "account", kind: "rate_limit", until: at(30) }] }),
    account("w2", { kind: "oauth", cooldowns: [{ scope: "account", kind: "rate_limit", until: at(10) }] }),
  ];
  expect(factsLine({ lines: linesOf(sectionsFor(list)) }).map((f) => [f.text, f.count])).toEqual([
    ["Ready", 1],
    ["Waiting", 2],
    ["Kept aside", 1],
    ["Quota only", 1],
  ]);
});

test("each count in the facts line names the list it shows, and the list being shown stays at zero", () => {
  const list = [account("a"), account("b", { state: "reauth_required" }), account("c", { disabled: true })];
  const lines = linesOf(sectionsFor(list));
  expect(factsLine({ lines })).toEqual([
    { text: "Needs you", count: 1, show: "needs" },
    { text: "Ready", count: 1, show: "serving" },
    { text: "Turned off", count: 1, show: "off" },
  ]);
  const fixed = linesOf(sectionsFor([account("a"), account("c", { disabled: true })]));
  expect(factsLine({ lines: fixed, showing: "needs" })).toEqual([
    { text: "Needs you", count: 0, show: "needs" },
    { text: "Ready", count: 1, show: "serving" },
    { text: "Turned off", count: 1, show: "off" },
  ]);
});

test("arrange keeps only the list asked for, across AI services, and keeps search on top of it", () => {
  const sections = sectionsFor([
    account("ok"),
    account("need-claude", { state: "reauth_required" }),
    account("gem-ok", { extension: "pluxy/gemini" }),
    account("gem-need", { extension: "pluxy/gemini", health: { state: "banned" } }),
  ]);
  const ids = (s: ReturnType<typeof arrange>) => linesOf(s).map((l) => l.account.id);
  expect(ids(arrange(sections, { query: "", show: "needs", sort: "order" }))).toEqual([
    "need-claude",
    "gem-need",
  ]);
  expect(ids(arrange(sections, { query: "gem", show: "needs", sort: "order" }))).toEqual(["gem-need"]);
  expect(arrange(sections, { query: "", show: "off", sort: "order" })).toEqual([]);
  expect(ids(arrange(sections, { query: "", sort: "order" }))).toHaveLength(4);
});

test("arrange sorts by name or need, and shows services with an account that needs the person first, except by name", () => {
  const sections = sectionsFor([
    account("b-ok", { priority: 9 }),
    account("a-off", { disabled: true, priority: 5 }),
    account("c-wait", { cooldowns: [{ scope: "account", kind: "rate_limit", until: at(10) }] }),
    account("gem-ok", { extension: "pluxy/gemini" }),
    account("gem-need", { extension: "pluxy/gemini", state: "reauth_required" }),
  ]);
  const ids = (sort: "order" | "name" | "needs") =>
    arrange(sections, { query: "", sort }).map((s) => [s.name, linesOf([s]).map((l) => l.account.id)]);
  expect(ids("order")).toEqual([
    ["Gemini", ["gem-ok", "gem-need"]],
    ["Claude", ["b-ok", "c-wait", "a-off"]],
  ]);
  expect(ids("name")).toEqual([
    ["Claude", ["a-off", "b-ok", "c-wait"]],
    ["Gemini", ["gem-need", "gem-ok"]],
  ]);
  expect(ids("needs")).toEqual([
    ["Gemini", ["gem-need", "gem-ok"]],
    ["Claude", ["c-wait", "b-ok", "a-off"]],
  ]);
  expect(linesOf(sections).map((l) => l.account.id)).toEqual([
    "b-ok",
    "c-wait",
    "a-off",
    "gem-ok",
    "gem-need",
  ]);
});

test("a provider is picked only among several, and one with no accounts left still has its name", () => {
  const both = sectionsFor([account("c"), account("g", { extension: "pluxy/gemini" })]);
  const picked = providerPick(both, "pluxy/gemini");
  expect(picked?.name).toBe("Gemini");
  expect(linesOf(picked?.sections ?? []).map((l) => l.account.id)).toEqual(["g"]);
  expect(providerPick(both, undefined)).toBeUndefined();
  expect(providerPick(sectionsFor([account("c")]), "pluxy/claude")).toBeUndefined();
  expect(providerPick(both, "pluxy/codex")).toEqual({
    extension: "pluxy/codex",
    name: "ChatGPT (Codex)",
    sections: [],
  });
});

test("the Accounts address keeps the list and the sort, and drops what it does not know", () => {
  expect(accountsAddress("#/accounts")).toEqual({ show: undefined, sort: "order" });
  expect(accountsAddress("#/accounts?show=needs&sort=name")).toEqual({ show: "needs", sort: "name" });
  expect(accountsAddress("#/accounts?show=broken&sort=sideways")).toEqual({ show: undefined, sort: "order" });
  expect(accountsAddress("#/accounts?provider=pluxy%2Fclaude").provider).toBe("pluxy/claude");
  expect(providerAccountsHash("pluxy/claude")).toBe("#/accounts?provider=pluxy%2Fclaude");
  expect(accountsHash({ show: "needs", sort: "order" })).toBe("#/accounts?show=needs");
  expect(accountsHash({ provider: "pluxy/claude", sort: "name" })).toBe(
    "#/accounts?provider=pluxy%2Fclaude&sort=name",
  );
  expect(accountsAddress("#/accounts?show=needs&provider=pluxy%2Fclaude")).toEqual({
    show: "needs",
    sort: "order",
  });
  expect(accountsHash({ sort: "needs" })).toBe("#/accounts?sort=needs");
  expect(accountsHash({ sort: "order" })).toBe("#/accounts");
});

test("firstNeeding is the first line that needs the person and has a primary fix", () => {
  const list = [
    account("fine"),
    account("closed", { health: { state: "banned" } }),
    account("signed-out", { state: "reauth_required", kind: "oauth" }),
  ];
  expect(firstNeeding(sectionsFor(list))?.account.id).toBe("signed-out");
  expect(firstNeeding(sectionsFor([account("fine")]))).toBeUndefined();
});

test("Find an account matches the public ID, the provider's name, the name, the plan and the state word", () => {
  const list = [
    account("work-01", { public_id: "acc_1a2b3c4d", label: "me@example.com", extension: "pluxy/codex" }),
  ];
  const line = lineOf(list, "work-01");
  expect(accountSearch("acc_1A2B")(line)).toBe(true);
  expect(accountSearch("codex")(line)).toBe(true);
  expect(accountSearch("EXAMPLE")(line)).toBe(true);
  expect(accountSearch("work-01")(line)).toBe(true);
  expect(accountSearch("ready")(line)).toBe(true);
  expect(accountSearch("gemini")(line)).toBe(false);
  expect(accountSearch("   ")(line)).toBe(true);
  const failing = lineOf([account("x", { state: "reauth_required", kind: "oauth" })], "x");
  expect(accountSearch("needs sign-in")(failing)).toBe(true);
  expect(accountSearch("ready")(failing)).toBe(false);
});

test("Remove leaves out accounts set in the settings file or lent by your home; Turn off, Turn on and Clear cooldown reach every one", () => {
  const selected = [
    account("login-1"),
    account("config-1", { source: "config" }),
    account("home-1", { source: "home" }),
    account("login-2"),
  ];
  const ids = (list: Account[]) => list.map((a) => a.id);
  const all = ["login-1", "config-1", "home-1", "login-2"];
  expect(ids(batchTargets(selected, "turnOff"))).toEqual(all);
  expect(ids(batchTargets(selected, "remove"))).toEqual(["login-1", "login-2"]);
  expect(ids(batchTargets(selected, "turnOn"))).toEqual(all);
  expect(ids(batchTargets(selected, "clearCooldown"))).toEqual(all);
});

test("an account's place in its provider's order, and how it signs in", () => {
  const all = [
    account("a", { priority: 10 }),
    account("b", { priority: 10 }),
    account("c", { priority: 5 }),
    account("d", { priority: 0 }),
    account("other", { extension: "pluxy/gemini", priority: 100 }),
  ];
  const find = (id: string) => all.find((a) => a.id === id) as Account;
  expect(orderWord(find("a"), all)).toBe("First among Claude accounts");
  expect(orderWord(find("b"), all)).toBe("First among Claude accounts");
  expect(orderWord(find("c"), all)).toBe("Backup 1");
  expect(orderWord(find("d"), all)).toBe("Backup 2");
  expect(orderWord(find("other"), all)).toBe("First among Gemini accounts");

  expect(signsInWith(account("x", { kind: "oauth" }))).toBe("a sign-in with Claude");
  expect(signsInWith(account("x", { kind: "api_key" }))).toBe("an API key");
  expect(signsInWith(account("x", { kind: "api_key", source: "config" }))).toBe(
    "an API key, set in pluxy's settings file",
  );
  expect(signsInWith(account("x", { kind: "cookie" }))).toBe("cookie");
  expect(signsInWith(account("x", { kind: "oauth", source: "home" }))).toBe(
    "a sign-in with Claude, from your home",
  );
});

test("a name over 64 characters, trimmed, is refused", () => {
  expect(nameProblem("a".repeat(64))).toBeUndefined();
  expect(nameProblem(`  ${"a".repeat(64)}  `)).toBeUndefined();
  expect(nameProblem("a".repeat(65))).toBe("Use at most 64 characters.");
  expect(nameProblem("")).toBeUndefined();
});

test("a used-up limit on one model leaves the account serving; one on the whole account waits", () => {
  const oneModel = account("a", {
    health: { state: "exhausted", until: at(30) },
    cooldowns: [{ scope: "model", model: "m", kind: "quota", until: at(30) }],
  });
  const c = accountCondition(oneModel, undefined, NOW);
  expect(c.kind).toBe("serving");
  expect(c.resting.map((r) => r.model)).toEqual(["m"]);
  const whole = account("b", {
    health: { state: "exhausted", until: at(30) },
    cooldowns: [{ scope: "account", kind: "quota", until: at(30) }],
  });
  expect(accountCondition(whole, undefined, NOW).kind).toBe("exhausted");
  expect(accountCondition(account("c", { health: { state: "exhausted" } }), undefined, NOW).kind).toBe(
    "exhausted",
  );
});

test("a fix is offered only where it can work: no Check now for a used-up API key, and a quota-only account set in the settings file is changed there", () => {
  const later = at(60);
  const used = { cooldowns: [{ scope: "credential", kind: "quota", until: later }] } as Partial<Account>;
  const list = [
    account("sub-used", { kind: "oauth", ...used }),
    account("key-used", { kind: "api_key", ...used }),
    account("file-quota", { kind: "oauth", source: "config", quota_only: true }),
    account("login-quota", { kind: "oauth", quota_only: true }),
  ];
  const fix = (id: string) => {
    const f = lineOf(list, id).status.fix;
    return f && (f.kind === "link" ? [f.label, f.href] : [f.label, f.run]);
  };
  expect(lineOf(list, "key-used").status.kind).toBe("exhausted");
  expect(fix("sub-used")).toEqual(["Check now", "checkQuota"]);
  expect(fix("key-used")).toBeUndefined();
  expect(fix("file-quota")).toEqual([
    "Change in the settings file",
    "#/settings/config-file?account=file-quota",
  ]);
  expect(fix("login-quota")).toEqual(["Use for requests", "useForRequests"]);
});

test("a check at local midnight is described as tomorrow", () => {
  const now = new Date(2026, 10, 27, 23).getTime();
  const midnight = new Date(2026, 10, 28);
  const credit = account("credit", {
    kind: "api_key",
    health: { state: "banned", next_check: midnight.toISOString(), action: "check_provider" },
  });
  const status = lineOf([credit], credit.id, { now }).status;
  expect(status.sentence).toContain("checks again tomorrow ");
});

test("an account pluxy took out says how often it was refused and when pluxy tries it again", () => {
  const failures = (code: string) => ({ count: 3, since: at(-10), last: at(-1), code, status: 401 });
  const list = [
    account("key", {
      kind: "api_key",
      health: { state: "needs_login", next_check: at(30), failures: failures("auth"), action: "new_key" },
    }),
    account("sub", {
      kind: "oauth",
      health: { state: "needs_login", next_check: at(30), failures: failures("auth"), action: "sign_in" },
    }),
    account("credit", {
      kind: "api_key",
      health: {
        state: "banned",
        next_check: at(60),
        failures: failures("permission"),
        action: "check_provider",
      },
    }),
    account("shut", {
      kind: "oauth",
      health: { state: "banned", next_check: at(60), failures: failures("account_closed") },
    }),
  ];
  const said = (id: string) => {
    const s = lineOf(list, id).status;
    return [s.word, s.sentence, s.fix?.label];
  };
  expect(said("key")).toEqual([
    "Key refused",
    `Claude no longer accepts its key. It was refused 3 times in a row. pluxy tries it again at ${clockText(Date.parse(at(30)), NOW)}.`,
    "Enter a new key",
  ]);
  expect(said("sub")).toEqual([
    "Needs sign-in",
    `Claude ended its sign-in. It was refused 3 times in a row. pluxy tries it again at ${clockText(Date.parse(at(30)), NOW)}.`,
    "Sign in again",
  ]);
  expect(said("credit")).toEqual([
    "Refused",
    `Claude refused the account. It was refused 3 times in a row. pluxy checks again at ${clockText(Date.parse(at(60)), NOW)}.`,
    "Turn back on",
  ]);
  const waiting = account("waiting", {
    kind: "api_key",
    health: { state: "needs_login", failures: failures("auth"), action: "new_key" },
  });
  expect(lineOf([waiting], "waiting").status.sentence).toBe(
    "Claude no longer accepts its key. It was refused 3 times in a row. pluxy tries it again when a request needs it.",
  );
  const lent = (state: string) =>
    lineOf(
      [account("lent", { source: "home", kind: "oauth", health: { state, failures: failures("auth") } })],
      "lent",
    ).status;
  expect([lent("needs_login").word, lent("needs_login").fix]).toEqual([
    "Needs sign-in",
    { kind: "link", label: "See what to do", href: "#/accounts/lent", primary: true },
  ]);
  const away = lent("waiting_for_home");
  expect([away.kind, away.group, away.word, away.fix]).toEqual([
    "waiting_for_home",
    "waiting",
    "Waiting for your home",
    undefined,
  ]);
  expect(away.sentence).toBe(
    "Claude is waiting for your home to send a new sign-in. Check that your home is online. It comes back by itself.",
  );
  expect(said("shut")[0]).toBe("Closed by provider");
  expect(said("shut")[1]).toStartWith("Claude closed or suspended it. It was refused 3 times in a row.");
  const held = lineOf(
    [
      account("held", {
        kind: "oauth",
        state: "on_hold",
        health: { state: "banned", action: "check_provider" },
      }),
    ],
    "held",
  ).status;
  expect([held.kind, held.group, held.word, held.sentence, held.fix]).toEqual([
    "closed",
    "needs",
    "On hold",
    "Claude put it on hold. Appeal it with Claude, then sign in again.",
    { kind: "link", label: "Sign in again", href: "#/accounts/held/sign-in", primary: false },
  ]);
});
