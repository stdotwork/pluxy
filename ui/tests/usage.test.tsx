import { afterEach, expect, test } from "bun:test";
import type { Account, ClientKey, UsageBucket, UsageEvent, UsageEventsReply, UsageSummary } from "../kit/api";
import type { Reply } from "../kit/host";
import {
  accountValue,
  byDay,
  coreFilters,
  csvName,
  csvOf,
  dayFrom,
  dayHeading,
  daySpan,
  dayValue,
  decisionOf,
  detourOf,
  FIND_PAGES,
  figuresOf,
  filtersOf,
  hotspotOf,
  localDays,
  NO_FILTERS,
  queryOf,
  readDownTo,
  readNewest,
  SAVE_LIMIT,
  traceMode,
  usageSince,
  whyOf,
} from "../kit/pages/activity";
import { breakdowns, usageKeyName } from "../kit/pages/usage";
import { keyName, timeTaken } from "../kit/parts";
import { backWhen } from "../kit/parts/account";
import { currentId, type PageDef } from "../kit/shell";

const event = (fields: Partial<UsageEvent> = {}): UsageEvent => ({
  seq: 1,
  timestamp: "2026-01-01T00:00:00Z",
  model: "fake-model",
  failed: false,
  status: 200,
  latency_ms: 12,
  tokens: { total_tokens: 3 },
  ...fields,
});

const name = (id: string) => ({ a: "aurora", b: "borealis", c: "cirrus" })[id] ?? id;
const story = (e: UsageEvent) => whyOf(e, name, Date.parse("2026-01-01T12:00:00Z"));

test("a request that succeeded on its one attempt has no story", () => {
  const s = story(
    event({ account: "a", attempts: 1, tried: [{ account: "a", provider: "pluxy/claude", result: "ok" }] }),
  );
  expect(s.lines).toEqual([]);
  expect(s.note).toBeUndefined();
  expect(s.next).toBeUndefined();
});

test("a request that succeeded says why pluxy chose its account, linking the order when that is why", () => {
  const why = (w: string, fields: Partial<UsageEvent> = {}) =>
    story(event({ account: "a", why: w, ...fields })).reason;
  expect(why("only")).toEqual({ text: "aurora is the only account that serves fake-model.", order: false });
  expect(why("session")).toEqual({
    text: "aurora answered this conversation's last request, so pluxy kept the conversation there.",
    order: false,
  });
  expect(why("pinned")).toEqual({ text: "The request asked for aurora by name.", order: false });
  expect(why("first")).toEqual({ text: "aurora comes first in its provider's account order.", order: true });
  expect(why("backup")).toEqual({
    text: "aurora is a backup in its provider's account order: no account above it could take the request then.",
    order: true,
  });
  expect(why("only-free")?.text).toBe(
    "aurora was the only account in the first group that could take it then.",
  );
  expect(why("round-robin")?.text).toBe("It was aurora's turn: the accounts in the first group take turns.");
  expect(why("weighted")?.text).toBe("aurora was next by weight: the first group splits requests by weight.");
  expect(why("fill-first")?.text).toBe(
    "aurora is the first account in the first group that could take it: the group fills one first.",
  );
  expect(why("least-active")?.text).toBe("aurora had the fewest requests running in the first group.");
  expect(why("soonest-reset")?.text).toBe(
    "aurora's limit resets soonest in the first group, so pluxy spends it first.",
  );
  expect(
    why("only", { chain_step: 2, tried: [{ account: "a", provider: "p", model: "m2", result: "ok" }] })?.text,
  ).toBe("aurora is the only account that serves m2.");
  expect(why("something-new")).toBeUndefined();
  expect(why("only", { failed: true, error_code: "upstream" })).toBeUndefined();
  expect(story(event({ account: "a", why: "backup" })).note).toBe("backup");
  expect(story(event({ account: "a", why: "first" })).note).toBeUndefined();
});

test("a request that succeeded after others failed says how many, and the row says after N others", () => {
  const tried = (n: number) => [
    ...Array.from({ length: n }, () => ({ account: "b", provider: "pluxy/claude", result: "rate_limit" })),
    { account: "a", provider: "pluxy/claude", result: "ok" },
  ];
  expect(story(event({ account: "a", tried: tried(1) })).lines).toEqual([
    "aurora succeeded after 1 other account failed.",
  ]);
  const two = story(event({ account: "a", tried: tried(2) }));
  expect(two.lines).toEqual(["aurora succeeded after 2 other accounts failed."]);
  expect(two.note).toBe("after 2 others");
  expect(two.next).toBeUndefined();
  const backup = story(
    event({
      account: "a",
      why: "backup",
      tried: [
        { account: "b", provider: "pluxy/claude", result: "rate_limit" },
        { account: "a", provider: "pluxy/claude", result: "ok" },
      ],
    }),
  );
  expect(backup.note).toBe("after 1 other");
  expect(backup.reason?.text).toBe(
    "aurora is a backup in its provider's account order: no account above it could take the request then.",
  );
});

test("a request that went to a fallback says so before the line about the accounts", () => {
  const e = event({
    account: "a",
    chain_step: 2,
    tried: [
      { account: "b", provider: "pluxy/claude", model: "fake-model", result: "quota" },
      { account: "a", provider: "pluxy/codex", model: "fallback-model", result: "ok" },
    ],
  });
  const s = story(e);
  expect(s.lines).toEqual([
    "fake-model did not work, so pluxy used its fallback fallback-model (step 2).",
    "aurora succeeded after 1 other account failed.",
  ]);
  expect(s.note).toBe("after 1 other, fallback (step 2)");
  expect(
    story(event({ chain_step: 3, tried: [{ account: "a", provider: "p", model: "m2", result: "ok" }] }))
      .lines,
  ).toEqual(["fake-model did not work, so pluxy used its fallback m2 (step 3)."]);
});

test("the pane's decision sentence names what was tried, what each came to, and who answered", () => {
  const tried = [
    { account: "b", provider: "p", result: "rate_limit" },
    { account: "c", provider: "p", result: "quota" },
    { account: "a", provider: "p", result: "ok" },
  ];
  expect(decisionOf(event({ account: "a", tried }), name, "2.4 s")).toBe(
    "Tried borealis: rate limited; cirrus: limit used up. Then aurora answered in 2.4 s.",
  );
  expect(decisionOf(event({ account: "a" }), name, "2.4 s")).toBe("aurora answered in 2.4 s.");
  expect(decisionOf(event({}), name, "2.4 s")).toBeUndefined();
  expect(
    decisionOf(
      event({ failed: true, status: 429, tried: [{ account: "a", provider: "p", result: "rate_limit" }] }),
      name,
      "1 s",
    ),
  ).toBe("Tried aurora: rate limited. No account answered.");
  expect(decisionOf(event({ failed: true, error_code: "not_found" }), name, "1 s")).toBeUndefined();
  expect(timeTaken(0)).toBe("<1 ms");
  expect(timeTaken(0.4)).toBe("<1 ms");
  expect(timeTaken(1)).toBe("1 ms");
  expect(decisionOf(event({ account: "a" }), name, timeTaken(0))).toBe("aurora answered in <1 ms.");
});

test("the story's rest leaves out the sentences the decision says, and keeps the others", () => {
  const e = event({
    account: "a",
    chain_step: 2,
    tried: [
      { account: "b", provider: "p", model: "fake-model", result: "quota" },
      { account: "a", provider: "p", model: "fallback-model", result: "ok" },
    ],
  });
  expect(story(e).rest).toEqual([
    "fake-model did not work, so pluxy used its fallback fallback-model (step 2).",
  ]);
  expect(story(event({ failed: true, error_code: "not_found" })).rest).toEqual([
    "No account serves fake-model.",
  ]);
  const every = story(
    event({
      failed: true,
      tried: [
        { account: "a", provider: "p", result: "rate_limit" },
        { account: "b", provider: "p", result: "upstream" },
      ],
    }),
  );
  expect(every.rest).toEqual([]);
});

test("the list notes a detour in two words: 2nd, 3rd, via backup, fallback 2", () => {
  const tried = (n: number) => [
    ...Array.from({ length: n }, () => ({ account: "b", provider: "p", result: "rate_limit" })),
    { account: "a", provider: "p", result: "ok" },
  ];
  expect(detourOf(event({ account: "a", tried: tried(1) }))).toBe("2nd try");
  expect(detourOf(event({ account: "a", tried: tried(2) }))).toBe("3rd try");
  expect(detourOf(event({ account: "a", tried: tried(3) }))).toBe("4th try");
  expect(detourOf(event({ account: "a", tried: tried(4) }))).toBe("5th try or later");
  expect(detourOf(event({ account: "a", why: "backup" }))).toBe("via backup");
  expect(detourOf(event({ account: "a", chain_step: 2 }))).toBe("fallback 2");
  expect(detourOf(event({ account: "a", why: "first" }))).toBeUndefined();
  expect(detourOf(event({ failed: true, tried: tried(1) }))).toBeUndefined();
});

test("a request that failed on its one attempt names the account and the failure, and links the account", () => {
  const s = story(
    event({
      failed: true,
      status: 429,
      error_code: "rate_limit",
      tried: [{ account: "a", provider: "pluxy/claude", result: "rate_limit" }],
    }),
  );
  expect(s.lines).toEqual(["aurora failed: Rate limited."]);
  expect(s.next).toEqual({ kind: "account", account: "a" });
});

test("a request that failed on every attempt says so, and links the last account tried", () => {
  const s = story(
    event({
      failed: true,
      error_code: "upstream",
      tried: [
        { account: "a", provider: "p", result: "rate_limit" },
        { account: "b", provider: "p", result: "upstream" },
      ],
    }),
  );
  expect(s.lines).toEqual(["Every account pluxy tried failed."]);
  expect(s.leftOut).toEqual([]);
  expect(s.next).toEqual({ kind: "account", account: "b" });
});

test("a request that failed after trying some accounts also lists those it left out", () => {
  const s = story(
    event({
      failed: true,
      error_code: "rate_limit",
      tried: [{ account: "a", provider: "p", result: "rate_limit" }],
      left_out: [{ account: "b", state: "busy" }],
    }),
  );
  expect(s.lines).toEqual(["aurora failed: Rate limited."]);
  expect(s.leftOut).toEqual([{ account: "borealis", text: "busy with other requests" }]);
});

test("a request refused while its AI service was paused says so, and still lists the accounts held back", () => {
  const s = story(
    event({
      failed: true,
      status: 503,
      error_code: "provider_paused",
      left_out: [{ account: "a", state: "cooling" }],
    }),
  );
  expect(s.lines).toEqual([
    "pluxy paused this AI service after it kept failing, so it sent the request to none of its accounts.",
  ]);
  expect(s.leftOut).toEqual([{ account: "aurora", text: "cooling down" }]);
});

test("a request whose failure paused its AI service says so after the account it tried", () => {
  const s = story(
    event({
      failed: true,
      status: 503,
      error_code: "provider_paused",
      tried: [{ account: "a", provider: "pluxy/claude", result: "extension_timeout" }],
    }),
  );
  expect(s.lines).toEqual([
    "aurora failed: Timed out.",
    "pluxy paused this AI service after it kept failing, so it sent the request to none of its accounts.",
  ]);
});

test("a request no account could take lists each account left out, and why", () => {
  const soon = new Date(Date.parse("2026-01-01T12:00:00Z") + 3_600_000).toISOString();
  const s = story(
    event({
      failed: true,
      error_code: "unavailable",
      left_out: [
        { account: "a", state: "cooling", until: soon },
        { account: "b", state: "needs_login" },
        { account: "c", state: "exhausted" },
        { account: "u", state: "waiting_for_home" },
        { account: "x", state: "disabled" },
        { account: "y", state: "banned" },
        { account: "z", state: "busy" },
        { account: "w", state: "skipped" },
        { account: "v", state: "ok" },
        { account: "u", state: "paused", until: soon },
        { account: "s", state: "paused" },
        { account: "o", state: "other_pool" },
      ],
    }),
  );
  expect(s.lines).toEqual(["No account could take it."]);
  const text = s.leftOut.map((l) => `${l.account}: ${l.text}`);
  expect(text[0]).toBe(
    `aurora: cooling down, back ${backWhen(Date.parse(soon), Date.parse("2026-01-01T12:00:00Z"))}`,
  );
  expect(text.slice(1)).toEqual([
    "borealis: needs sign-in",
    "cirrus: limit used up",
    "u: waiting for home",
    "x: turned off",
    "y: closed by provider",
    "z: busy with other requests",
    "w: not reached before the request gave up",
    "v: not tried",
    `u: its AI service is paused, back ${backWhen(Date.parse(soon), Date.parse("2026-01-01T12:00:00Z"))}`,
    "s: its AI service is paused",
    "o: other kind of access, not used unless a fallback names it",
  ]);
  expect(s.next).toEqual({ kind: "log" });
});

test("a request with no attempt and nothing left out says what went wrong, by its code", () => {
  expect(story(event({ failed: true, error_code: "not_found" }))).toMatchObject({
    lines: ["No account serves fake-model."],
    noServe: true,
    next: { kind: "log" },
  });
  expect(story(event({ failed: true, error_code: "auth" })).lines).toEqual([
    "pluxy did not accept the key this request came with.",
  ]);
  expect(story(event({ failed: true, error_code: "permission" })).lines).toEqual([
    "pluxy did not accept the key this request came with.",
  ]);
  expect(story(event({ failed: true, error_code: "unsupported" })).lines).toEqual([
    "pluxy could not send it to any account: Not supported.",
  ]);
});

test("a failed request's trace links to its log; one that succeeded links only while every request is logged", () => {
  expect(traceMode({ failed: true }, false)).toBe("link");
  expect(traceMode({ failed: true }, undefined)).toBe("link");
  expect(traceMode({ failed: false }, true)).toBe("link");
  expect(traceMode({ failed: false }, false)).toBe("text");
  expect(traceMode({ failed: false }, undefined)).toBe("text");
});

test("a key is shown by its label, else as Key sk…48, and a key not on this pluxy says so", () => {
  const keys: ClientKey[] = [
    { id: "k1", masked: "sk******48", label: "Claude Code" },
    { id: "k2", masked: "sk******77" },
  ];
  expect(keyName("k1", keys)).toBe("Claude Code");
  expect(keyName("k2", keys)).toBe("Key sk…77");
  expect(keyName("k3", keys, "Old tool")).toBe("Old tool");
  expect(keyName(undefined, keys)).toBeUndefined();
  expect(usageKeyName("k1", keys)).toBe("Claude Code");
  expect(usageKeyName("3fa9c1d2e4b5a6c7d8e9f0a1", keys)).toBe("A key not on this pluxy (3fa9c1)");
});

test("while the key list is not read, Usage does not say a key is missing from this pluxy", () => {
  expect(usageKeyName("3fa9c1d2e4b5a6c7d8e9f0a1", undefined)).toBe("Key 3fa9c1");
  expect(usageKeyName("3fa9c1d2e4b5a6c7d8e9f0a1", undefined, "Old tool")).toBe("Old tool");
});

test("filters go into the address and come back out of it", () => {
  const f = {
    ...NO_FILTERS,
    failed: true,
    provider: "pluxy/claude",
    account: "acc_0123abcd",
    model: "opus",
    key: "k1",
    device: "laptop",
  };
  const q = queryOf(f);
  expect(q).toBe("failed=1&provider=pluxy%2Fclaude&account=acc_0123abcd&model=opus&key=k1&device=laptop");
  expect(filtersOf(new URLSearchParams(q))).toEqual(f);
  expect(queryOf(NO_FILTERS)).toBe("");
  expect(filtersOf(new URLSearchParams("failed=true")).failed).toBe(true);
  expect(filtersOf(new URLSearchParams("failed=0")).failed).toBe(false);
});

test("an account in the address is asked of core by its ID, whichever ID the address holds", () => {
  const accounts = [{ id: "work", public_id: "acc_aaaa1111" } as Account, { id: "acc_bbbb2222" } as Account];
  expect(accountValue("work", accounts)).toBe("work");
  expect(accountValue("acc_aaaa1111", accounts)).toBe("work");
  expect(accountValue("acc_bbbb2222", accounts)).toBe("acc_bbbb2222");
  expect(accountValue("gone", accounts)).toBe("gone");
  const asked = coreFilters({ ...NO_FILTERS, failed: true, key: "k1", account: "acc_aaaa1111" }, accounts);
  expect(asked).toEqual({
    since: "",
    model: "",
    provider: "",
    account: "work",
    key_id: "k1",
    device: "",
    failed: "true",
    error_code: "",
  });
  expect(coreFilters({ ...NO_FILTERS, device: "d".repeat(32) }).device).toBe("d".repeat(32));
});

test("usage breaks down by device only when devices sent requests", () => {
  const laptop = {
    name: "d".repeat(32),
    label: "laptop",
    total_requests: 2,
    success_count: 2,
    failure_count: 0,
    success_rate: 1,
  };
  expect(breakdowns([]).map((b) => b.value)).toEqual(["keys", "accounts", "models", "providers"]);
  expect(breakdowns([laptop]).map((b) => [b.value, b.label])).toContainEqual(["devices", "Device"]);
});

test("a failure reason in the address asks core for every error code of that reason, and implies Failed", () => {
  const filters = filtersOf(new URLSearchParams("reason=auth&model=m"));
  expect(filters.failed).toBe(true);
  expect(filters.reason).toBe("auth");
  expect(coreFilters(filters).error_code).toBe("auth,permission");
  expect(queryOf(filters)).toBe("failed=1&reason=auth&model=m");
  expect(queryOf({ ...filters, failed: false })).toBe("model=m");
  expect(filtersOf(new URLSearchParams("reason=nonsense")).reason).toBeUndefined();
  expect(filtersOf(new URLSearchParams("reason=nonsense")).failed).toBe(false);
  expect(coreFilters(filtersOf(new URLSearchParams("reason=providerStopped"))).error_code).toBe(
    "extension_crashed,extension_protocol,extension_unavailable",
  );
});

const page = (id: string): PageDef => ({
  id,
  title: id,
  render: () => null as never,
});
const pages = [page("home"), page("requests"), page("usage"), page("config")];
const at = (hash: string) => {
  (globalThis as { location?: unknown }).location = { hash };
  return currentId(pages);
};

test("Requests and Usage are two places", () => {
  const had = (globalThis as { location?: unknown }).location;
  try {
    expect(at("#/requests")).toBe("requests");
    expect(at("#/requests?failed=1")).toBe("requests");
    expect(at("#/usage")).toBe("usage");
    expect(at("#/usage?account=acc_1")).toBe("usage");
    expect(at("#/nowhere")).toBe("home");
  } finally {
    (globalThis as { location?: unknown }).location = had;
  }
});

function record(n: number, calls: { before: number; limit: number }[] = []) {
  return async (before: number, limit: number): Promise<Reply<UsageEventsReply>> => {
    calls.push({ before, limit });
    const top = before === 0 ? n : before - 1;
    const events: UsageEvent[] = [];
    for (let seq = top; seq >= 1 && events.length < limit; seq--) events.push(event({ seq, id: `t${seq}` }));
    const last = events[events.length - 1]?.seq ?? before;
    return { status: 200, body: { events, next: last, more: last > 1, lost: false } };
  };
}

test("opening a request reads down to it and shows the list as far as it", async () => {
  const calls: { before: number; limit: number }[] = [];
  const found = await readDownTo({ trace: "t1500" }, 50, record(3000, calls));
  if (!("rows" in found)) throw new Error("not read");
  expect(found.found).toBe(true);
  expect(found.rows).toHaveLength(1501);
  expect(found.rows[0]?.id).toBe("t3000");
  expect(found.rows[1500]?.id).toBe("t1500");
  expect(found.more).toBe(true);
  expect(calls).toEqual([
    { before: 0, limit: 1000 },
    { before: 2001, limit: 1000 },
  ]);
});

test("a request that is not kept is not found, and the list shows its first 50", async () => {
  const calls: { before: number; limit: number }[] = [];
  const missing = await readDownTo({ trace: "nope" }, 50, record(25_000, calls));
  if (!("rows" in missing)) throw new Error("not read");
  expect(missing.found).toBe(false);
  expect(missing.rows).toHaveLength(50);
  expect(missing.more).toBe(true);
  expect(calls).toHaveLength(FIND_PAGES);
  const small = await readDownTo({ trace: "nope" }, 50, record(20));
  if (!("rows" in small)) throw new Error("not read");
  expect(small).toMatchObject({ found: false, more: false });
  expect(small.rows).toHaveLength(20);
});

test("a request named by its number is read down to, and its trace finds it when the number names another", async () => {
  const numbered = await readDownTo({ trace: "", seq: 12 }, 50, record(20));
  expect(numbered).toMatchObject({ found: true, more: true });
  expect("rows" in numbered && numbered.rows.at(-1)?.seq).toBe(12);
  const renumbered = await readDownTo({ trace: "t7", seq: 900 }, 50, record(20));
  expect(renumbered).toMatchObject({ found: true });
  expect("rows" in renumbered && renumbered.rows.at(-1)?.id).toBe("t7");
});

test("a save reads the newest requests first and stops at 10,000", async () => {
  const calls: { before: number; limit: number }[] = [];
  const r = await readNewest(record(25_000, calls));
  if (!("events" in r)) throw new Error("not read");
  expect(r.events).toHaveLength(SAVE_LIMIT);
  expect(r.capped).toBe(true);
  expect(r.events[0]?.seq).toBe(25_000);
  expect(r.events[SAVE_LIMIT - 1]?.seq).toBe(25_000 - SAVE_LIMIT + 1);
  expect(calls).toHaveLength(10);
  expect(calls.every((c) => c.limit === 1000)).toBe(true);
  const all = await readNewest(record(1500));
  if (!("events" in all)) throw new Error("not read");
  expect(all).toMatchObject({ capped: false });
  expect(all.events).toHaveLength(1500);
});

test("a save that cannot read says so, and a refused key is not an error to show", async () => {
  const failing = async (): Promise<Reply<UsageEventsReply>> => ({
    status: 500,
    error: { code: "internal", message: "disk gone" },
  });
  expect(await readNewest(failing)).toEqual({ error: "disk gone" });
  expect(await readNewest(async () => ({ status: 401 }))).toEqual({ unauthorized: true });
});

test("the file keeps its columns, newest first, and is named by the local date", () => {
  const csv = csvOf([
    event({
      seq: 2,
      id: "t2",
      account: "a",
      account_name: "Jane",
      provider: "p",
      key_id: "k1",
      failed: true,
      status: 500,
      latency_ms: 40,
    }),
    event({ seq: 1, id: "t1", model: "=bad" }),
    event({ seq: 3, id: "t3", account: "k", ttft_ms: 120, cost_usd: 0.0042 }),
    event({ seq: 4, id: "t4", account: "s", account_kind: "oauth", ttft_ms: 90, cost_usd: 0.25 }),
  ]);
  const lines = csv.trim().split("\r\n");
  expect(lines[0]).toBe(
    "Time,Model,Provider,Account,Account name,Client key,Failed,Status,Latency,Tokens,Trace ID,First token,Cost (USD),Subscription at API prices (USD)",
  );
  expect(lines[1]).toBe("2026-01-01T00:00:00Z,fake-model,p,a,Jane,k1,true,500,40,3,t2,,,");
  expect(lines[2]).toContain("'=bad");
  expect(lines[3]).toMatch(/,t3,120,0\.0042,$/);
  expect(lines[4]).toMatch(/,t4,90,,0\.25$/);
  expect(csvName(new Date(2026, 10, 5))).toBe("pluxy-requests-2026-11-05.csv");
});

const hourly = (start: string, requests: number, failure_count: number): UsageBucket => ({
  start,
  requests,
  failure_count,
  total_tokens: requests * 10,
});

const zone = process.env.TZ;
afterEach(() => {
  if (zone === undefined) delete process.env.TZ;
  else process.env.TZ = zone;
});

test("30 days in Sydney add hourly steps into local days, not UTC days", () => {
  process.env.TZ = "Australia/Sydney";
  const now = new Date("2026-11-25T23:00:00Z");
  const series = [
    hourly("2026-11-24T13:00:00Z", 4, 1),
    hourly("2026-11-25T12:00:00Z", 3, 0),
    hourly("2026-11-25T13:00:00Z", 5, 2),
    hourly("2026-10-27T13:00:00Z", 7, 0),
  ];
  const days = localDays(series, 30, now);
  expect(days).toHaveLength(31);
  const day = (i: number) => days[i];
  expect(day(30)?.start.getDate()).toBe(26);
  expect(day(30)).toMatchObject({ requests: 5, failed: 2, tokens: 50 });
  expect(day(29)?.start.getDate()).toBe(25);
  expect(day(29)).toMatchObject({ requests: 7, failed: 1 });
  expect(day(28)?.requests).toBe(0);
  expect(day(1)?.start.getDate()).toBe(28);
  expect(day(1)?.requests).toBe(7);
  expect(days.reduce((n, d) => n + d.requests, 0)).toBe(19);
  expect(usageSince("30d", now)).toBe("30d");
  expect(usageSince("7d", now)).toBe("7d");
  expect(usageSince("24h", now)).toBe("24h");
});

const summary = (fields: Partial<UsageSummary> = {}): UsageSummary => ({
  enabled: true,
  total_requests: 1234,
  success_count: 1148,
  failure_count: 86,
  success_rate: 0.93,
  average_latency_ms: 420,
  tokens: {
    input_tokens: 0,
    output_tokens: 0,
    reasoning_tokens: 0,
    cached_tokens: 1_500_000,
    cache_creation_tokens: 0,
    total_tokens: 4_200_000,
  },
  models: [],
  providers: [],
  accounts: [],
  keys: [],
  bucket_seconds: 3600,
  series: [],
  ...fields,
});

test("the figures say requests, share that succeeded, tokens, cache and average time; a part core lacks is left out", () => {
  expect(figuresOf(summary(), timeTaken)).toBe(
    "1,234 requests · 93% succeeded · 4.2M tokens, 1.5M from cache · 420 ms avg time",
  );
  expect(figuresOf(summary({ tokens: undefined, average_latency_ms: undefined }), timeTaken)).toBe(
    "1,234 requests · 93% succeeded",
  );
  expect(
    figuresOf(summary({ total_requests: 1000, success_count: 999, failure_count: 1 }), timeTaken),
  ).toContain("99.9% succeeded");
  expect(
    figuresOf(summary({ total_requests: 1, success_count: 1, failure_count: 0 }), timeTaken),
  ).toStartWith("1 request · 100% succeeded");
});

test("the hotspot needs 3 failures and one model with half of them", () => {
  const model = (n: string, failure_count: number) => ({
    name: n,
    total_requests: 10,
    success_count: 10 - failure_count,
    failure_count,
    success_rate: 0,
  });
  expect(hotspotOf({ failure_count: 2, models: [model("a", 2)] })).toBeUndefined();
  expect(hotspotOf({ failure_count: 4, models: [model("a", 3), model("b", 1)] })?.text).toBe(
    "3 of the 4 failed requests asked for a.",
  );
  expect(hotspotOf({ failure_count: 4, models: [model("a", 2), model("b", 2)] })?.model).toBe("a");
  expect(
    hotspotOf({ failure_count: 4, models: [model("a", 1), model("b", 1), model("c", 1), model("d", 1)] }),
  ).toBeUndefined();
  expect(hotspotOf({ failure_count: 3, models: [model("a", 3)] })?.text).toBe(
    "All 3 failed requests asked for a.",
  );
});

test("requests are grouped under Today, Yesterday and the day's name", () => {
  const now = new Date(2026, 10, 27, 15, 0).getTime();
  const at = (d: number, h: number) => new Date(2026, 10, d, h, 5).toISOString();
  expect(dayHeading(at(27, 9), now)).toBe("Today");
  expect(dayHeading(at(26, 23), now)).toBe("Yesterday");
  expect(dayHeading(at(20, 9), now)).toMatch(/^Friday,? (20 November|November 20)$/);
  const groups = byDay(
    [
      event({ seq: 3, timestamp: at(27, 9) }),
      event({ seq: 2, timestamp: at(27, 8) }),
      event({ seq: 1, timestamp: at(26, 8) }),
    ],
    now,
  );
  expect(groups.map((g) => [g.day, g.events.length])).toEqual([
    ["Today", 2],
    ["Yesterday", 1],
  ]);
});

test("a day in the address is one that has begun, and its span starts on the hours its bar counts", () => {
  const now = new Date(2026, 11, 25, 9, 30);
  expect(dayFrom("2026-12-24", now)).toEqual(new Date(2026, 11, 24));
  expect(dayValue(new Date(2026, 0, 5))).toBe("2026-01-05");
  for (const wrong of [null, "", "2026-12-26", "2026-02-30", "2026-1-5", "yesterday", "2026-12-24-1"])
    expect(dayFrom(wrong, now)).toBeUndefined();
  const { since, until } = daySpan(new Date(2026, 11, 24));
  const hours = (Date.parse(until) - Date.parse(since)) / 3_600_000;
  expect(hours).toBe(24);
  const bucket = (start: string) => ({ start, requests: 1, failure_count: 0, total_tokens: 0 });
  const last = new Date(Date.parse(until) - 3_600_000).toISOString();
  const before = new Date(Date.parse(since) - 3_600_000).toISOString();
  const bars = localDays([before, since, last, until].map(bucket), 7, now);
  expect(bars.map((b) => b.requests).slice(-3)).toEqual([1, 2, 1]);
});
