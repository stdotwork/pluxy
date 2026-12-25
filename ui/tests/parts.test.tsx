import { afterEach, beforeEach, expect, test } from "bun:test";
import type { ComponentChildren } from "preact";
import { useState } from "preact/hooks";
import { act } from "preact/test-utils";
import { renderToString } from "preact-render-to-string";
import type { Account } from "../kit/api";
import { Meter } from "../kit/base";
import { PlanPill } from "../kit/base/pill";
import type { Reply } from "../kit/host";
import { meterTone } from "../kit/meter";
import { planOf } from "../kit/pages/home.helpers";
import {
  AccountLine,
  accountStatus,
  forgetWindow,
  forgetWindows,
  type LineProps,
  type LineWindow,
  Phases,
  type RunFix,
  SettingRow,
  SettingsSearchContext,
  StatePane,
  useFix,
  useNaming,
  useSetting,
  useWindows,
  type Windows,
} from "../kit/parts";
import { providerName } from "../kit/parts/account";
import { PrivacyContext, privacyMasks } from "../kit/privacy";
import { failureWord, stateText } from "../kit/states";
import { formatTime } from "../kit/time";
import { ConfirmButton, type Kit, KitContext, type Loaded, Switch } from "../kit/ui";
import { all, type FakeNode, mountIn, restoreDom, settle } from "./fakeDom";

afterEach(restoreDom);
beforeEach(forgetWindows);

const NOW = Date.now();
const iso = (ms: number) => new Date(ms).toISOString();
const HOUR = 3_600_000;

const account = (fields: Partial<Account> = {}): Account => ({
  id: "acc_1234abcd",
  source: "login",
  state: "active",
  refreshable: true,
  extension: "pluxy/claude",
  ...fields,
});

const noop = () => undefined;
const NONE: RunFix = async () => undefined;

type LineExtra = Partial<Pick<LineProps, "plan" | "windows" | "run">> & { running?: ReadonlySet<string> };

function Line({ a, running, ...extra }: LineExtra & { a: Account }) {
  return (
    <AccountLine
      account={a}
      name={useNaming([a]).of(a)}
      status={accountStatus(a, { now: NOW, running })}
      windows={[]}
      windowsState="none"
      now={NOW}
      run={NONE}
      {...extra}
    />
  );
}

const line = (a: Account, extra: LineExtra = {}) => renderToString(<Line a={a} {...extra} />);

function buttons(html: string) {
  return [...html.matchAll(/<(a|button)\b([^>]*data-part="button"[^>]*)>(.*?)<\/\1>/g)].map((m) => ({
    label: plain(m[3] ?? ""),
    variant: /data-variant="(\w+)"/.exec(m[2] ?? "")?.[1],
    href: /href="([^"]*)"/.exec(m[2] ?? "")?.[1],
  }));
}

const hidden = (tree: ComponentChildren) =>
  renderToString(<PrivacyContext.Provider value={privacyMasks(true)}>{tree}</PrivacyContext.Provider>);

const shown = (html: string) =>
  [plain(html), ...[...html.matchAll(/(?:title|aria-label)="([^"]*)"/g)].map((m) => m[1])].join("\n");

const attr = (html: string, name: string) => new RegExp(`${name}="([^"]*)"`).exec(html)?.[1];
const plain = (html: string) => html.replace(/<[^>]+>/g, "").replaceAll("&amp;", "&");

const later = iso(NOW + 2 * HOUR);
const CASES: {
  name: string;
  a: Account;
  running?: ReadonlySet<string>;
  group: string;
  word: string;
  fix?: { label: string; variant: string; href?: string };
}[] = [
  {
    name: "needs sign-in",
    a: account({ health: { state: "needs_login" } }),
    group: "needs",
    word: "Needs sign-in",
    fix: { label: "Sign in again", variant: "primary", href: "#/accounts/acc_1234abcd/sign-in" },
  },
  {
    name: "needs sign-in, from the settings file",
    a: account({ source: "config", health: { state: "needs_login" } }),
    group: "needs",
    word: "Key refused",
    fix: { label: "See what to do", variant: "primary", href: "#/accounts/acc_1234abcd" },
  },
  {
    name: "needs sign-in, lent by the home",
    a: account({ source: "home", health: { state: "needs_login" } }),
    group: "needs",
    word: "Needs sign-in",
    fix: { label: "See what to do", variant: "primary", href: "#/accounts/acc_1234abcd" },
  },
  {
    name: "waiting for its home",
    a: account({ source: "home", health: { state: "waiting_for_home", action: "check_home" } }),
    group: "waiting",
    word: "Waiting for home",
  },
  {
    name: "closed by provider",
    a: account({ health: { state: "banned" } }),
    group: "needs",
    word: "Closed by provider",
    fix: { label: "Turn back on", variant: "secondary" },
  },
  {
    name: "cannot be read",
    a: account({ health: { state: "broken" } }),
    group: "needs",
    word: "Cannot be read",
    fix: { label: "See what to do", variant: "primary", href: "#/accounts/acc_1234abcd" },
  },
  {
    name: "provider stopped",
    a: account(),
    running: new Set(["pluxy/codex"]),
    group: "needs",
    word: "Provider stopped",
    fix: { label: "Open Extensions", variant: "primary", href: "#/extensions" },
  },
  {
    name: "cooling down",
    a: account({ cooldowns: [{ scope: "account", kind: "rate_limit", until: later }] }),
    group: "waiting",
    word: "Cooling down",
    fix: { label: "Try again now", variant: "secondary" },
  },
  {
    name: "limit used up",
    a: account({ health: { state: "exhausted", until: later } }),
    group: "waiting",
    word: "Limit used up",
    fix: { label: "Check now", variant: "secondary" },
  },
  {
    name: "a model cooling down",
    a: account({ cooldowns: [{ scope: "model", model: "opus-5", kind: "rate_limit", until: later }] }),
    group: "serving",
    word: "Serving",
    fix: { label: "Try again now", variant: "secondary" },
  },
  { name: "serving", a: account(), group: "serving", word: "Serving" },
  {
    name: "turned off",
    a: account({ disabled: true, health: { state: "banned" } }),
    group: "off",
    word: "Turned off",
    fix: { label: "Turn on", variant: "secondary" },
  },
];

for (const c of CASES) {
  test(`an account line, ${c.name}: group ${c.group}, "${c.word}", ${c.fix ? c.fix.label : "no button"}`, () => {
    const html = line(c.a, { running: c.running });
    expect(attr(html, "data-group")).toBe(c.group);
    expect(html).toContain(`>${c.word}</span>`);
    expect(buttons(html)).toEqual(c.fix ? [{ ...c.fix, href: c.fix.href }] : []);
  });
}

test("a line's button asks the page for its fix once a press, and asks nothing first", async () => {
  const pressed: string[] = [];
  const press = async (a: Account, label: string) => {
    const m = await mountIn(
      <Line
        a={a}
        run={async (of, run) => {
          pressed.push(`${run} ${of.id}`);
          return undefined;
        }}
      />,
    );
    const b = all(m.root, "button").find((n) => n.textContent === label);
    if (!b) throw new Error(`no ${label}`);
    await act(async () => {
      b.dispatchEvent(new Event("click"));
    });
    await settle();
    expect(m.text()).not.toContain("Yes,");
    await m.unmount();
  };
  await press(
    account({ id: "cool", cooldowns: [{ scope: "account", kind: "rate_limit", until: later }] }),
    "Try again now",
  );
  await press(
    account({ id: "model", cooldowns: [{ scope: "model", model: "m", kind: "rate_limit", until: later }] }),
    "Try again now",
  );
  await press(account({ id: "closed", health: { state: "banned" } }), "Turn back on");
  await press(account({ id: "off", disabled: true }), "Turn on");
  expect(pressed).toEqual(["clearCooldown cool", "clearCooldown model", "turnOn closed", "turnOn off"]);
});

test("a fix that fails says why under its button, and can be pressed again", async () => {
  let calls = 0;
  const m = await mountIn(
    <Line
      a={account({ disabled: true })}
      run={async () => {
        calls++;
        return "could not write alice@example.com";
      }}
    />,
  );
  const b = all(m.root, "button").find((n) => n.textContent === "Turn on");
  await act(async () => {
    b?.dispatchEvent(new Event("click"));
  });
  await settle();
  expect(m.text()).toContain("could not write alice@example.com");
  await act(async () => {
    b?.dispatchEvent(new Event("click"));
  });
  await settle();
  expect(calls).toBe(2);
  await m.unmount();
});

test("an account's name is its label, else its ID, never shown twice, and masked in privacy mode", () => {
  const labelled = account({ label: "alice@example.com" });
  const open = line(labelled);
  expect(plain(open).split("alice@example.com").length - 1).toBe(1);
  expect(attr(open, "title")).toBe("alice@example.com");
  expect(plain(line(account()))).toContain("acc_1234abcd");

  const masked = hidden(<Line a={labelled} />);
  expect(masked).not.toContain("alice@example.com");
  expect(plain(masked)).toContain("al***@e***.com");
  const old = hidden(<Line a={account({ id: "claude-alice@example.com.json" })} />);
  expect(old).not.toContain("alice@example.com");
});

const windowOf = (used: number, resetsAt?: number): LineWindow => ({
  seconds: 18000,
  label: "5-hour",
  member: { id: "acc_1234abcd", name: "acc_1234abcd", usedPercent: used, resetsAt },
});

test("a line that needs the person or is turned off shows no quota, even when some was read, but keeps its plan", () => {
  const extra = { windows: [windowOf(10)], plan: { name: "Ultra", step: "200" } } as const;
  const quota = (a: Account) => line(a, { ...extra, windows: [...extra.windows] });
  for (const a of [
    account({ health: { state: "banned" } }),
    account({ health: { state: "needs_login" } }),
    account({ disabled: true }),
  ]) {
    expect(quota(a)).not.toContain('data-part="meter"');
    expect(quota(a)).toContain('data-tier="200"');
    expect(quota(a)).toContain("Ultra");
  }
  expect(quota(account())).toContain('data-part="meter"');
});

async function mountWindows(accounts: Account[], running?: ReadonlySet<string>) {
  const calls: string[] = [];
  const kit = {
    api: {
      quota: (id: string) => {
        calls.push(id);
        return Promise.resolve({
          status: 200,
          body: {
            quota: { plan: "Pro", limits: [{ id: "five", window_seconds: 18000, used_percent: 40 }] },
            fetched_at: iso(Date.now()),
          },
        });
      },
    },
    unauthorized: noop,
  } as unknown as Kit;
  let seen = new Map<string, Windows>();
  function Probe() {
    seen = useWindows(accounts, running);
    return <p>{[...seen.keys()].join(",")}</p>;
  }
  const m = await mountIn(
    <KitContext.Provider value={kit}>
      <Probe />
    </KitContext.Provider>,
  );
  return { calls, seen: () => seen, m };
}

test("a quota read still on its way when the app forgets the cache, as it does on switching cores, neither fills it nor signs out", async () => {
  const pending: ((r: Reply<unknown>) => void)[] = [];
  let signedOut = 0;
  const kit = {
    api: { quota: () => new Promise((resolve) => pending.push(resolve)) },
    unauthorized: () => {
      signedOut++;
    },
  } as unknown as Kit;
  function Probe() {
    useWindows([account({ id: "a" }), account({ id: "b" })]);
    return <p />;
  }
  const before = await mountIn(
    <KitContext.Provider value={kit}>
      <Probe />
    </KitContext.Provider>,
  );
  expect(pending).toHaveLength(2);
  await before.unmount();
  forgetWindows();
  await act(async () => {
    pending[0]?.({ status: 401, error: { code: "unauthorized", message: "invalid management key" } });
    pending[1]?.({
      status: 200,
      body: { quota: { plan: "Pro", limits: [] }, fetched_at: iso(Date.now()) },
    });
  });
  await settle();
  expect(signedOut).toBe(0);
  const after = await mountWindows([account({ id: "b" })]);
  expect(after.calls).toEqual(["b"]);
  await after.m.unmount();
});

test("a quota check still on its way when the app forgets the cache neither fills it nor signs out", async () => {
  const pending: ((r: Reply<unknown>) => void)[] = [];
  let signedOut = 0;
  const kit = {
    api: { quota: () => new Promise((resolve) => pending.push(resolve)) },
    unauthorized: () => {
      signedOut++;
    },
  } as unknown as Kit;
  let run: RunFix | undefined;
  function Probe() {
    run = useFix(() => undefined);
    return <p />;
  }
  const m = await mountIn(
    <KitContext.Provider value={kit}>
      <Probe />
    </KitContext.Provider>,
  );
  const checks = [run?.(account({ id: "a" }), "checkQuota"), run?.(account({ id: "b" }), "checkQuota")];
  forgetWindows();
  await act(async () => {
    pending[0]?.({ status: 401, error: { code: "unauthorized", message: "invalid management key" } });
    pending[1]?.({
      status: 200,
      body: { quota: { plan: "Pro", limits: [] }, fetched_at: iso(Date.now()) },
    });
    await Promise.all(checks);
  });
  expect(signedOut).toBe(0);
  await m.unmount();
  const after = await mountWindows([account({ id: "b" })]);
  expect(after.calls).toEqual(["b"]);
  await after.m.unmount();
});

test("limits are read only for accounts that serve or wait", async () => {
  const w = await mountWindows(
    [
      account({ id: "serving" }),
      account({ id: "cooling", cooldowns: [{ scope: "account", kind: "rate_limit", until: later }] }),
      account({ id: "used-up", health: { state: "exhausted" } }),
      account({ id: "signin", health: { state: "needs_login" } }),
      account({ id: "closed", health: { state: "banned" } }),
      account({ id: "broken", health: { state: "broken" } }),
      account({ id: "off", disabled: true }),
      account({ id: "stopped", extension: "pluxy/gone" }),
    ],
    new Set(["pluxy/claude"]),
  );
  expect(w.calls.sort()).toEqual(["cooling", "serving", "used-up"]);
  expect(w.seen().get("serving")?.plan).toBe("Pro");
  await w.m.unmount();
});

test("an account core says has no quota is not asked for one", async () => {
  const w = await mountWindows([
    account({ id: "key", no_quota: "this service has no balance to read" }),
    account({ id: "sub" }),
  ]);
  expect(w.calls).toEqual(["sub"]);
  expect(w.seen().get("key")).toMatchObject({ state: "none", unsupported: true });
  await w.m.unmount();
});

test("a plan pill explains itself on hover and to screen readers when it has an explanation", () => {
  expect(renderToString(<PlanPill name="Ultra" step="200" about="A big plan" />)).toBe(
    '<span class="b-pill b-plan" data-part="plan-pill" data-tier="200" title="A big plan"><span class="b-plan-name" aria-hidden="true">Ultra</span><span class="sr-only">A big plan</span></span>',
  );
  expect(renderToString(<PlanPill name="Gold" />)).toBe(
    '<span class="b-pill b-plan" data-part="plan-pill" title="Gold"><span class="b-plan-name">Gold</span></span>',
  );
});

test("an account's plan takes core's tier, and an API key without a plan is explained as one", () => {
  const read: Windows = { state: "read", limits: [], plan: "Pro", tier: "200" };
  expect(planOf(account(), read)).toEqual({
    name: "Pro",
    step: "200",
    about: "Claude Pro: a subscription of about US$200 a month",
  });
  expect(planOf(account({ kind: "api_key" }))).toEqual({
    name: "API",
    step: "api",
    about: "API: paid per use, with an API key",
  });
});

const meterOf = (used: number, resetsAt?: number) =>
  renderToString(<Meter label="5-hour" left={100 - used} resetsAt={resetsAt} now={NOW} />);

test("the shared meter says what is left, neutral from 20%, amber under 20% and red under 5%", () => {
  const seven = meterOf(93, NOW + 85 * 60_000);
  expect(seven).toContain('class="b-meter"');
  expect(seven).toContain('data-tone="warn"');
  expect(seven).toContain("width:7%");
  expect(attr(seven, "aria-label")).toBe("5-hour: 7% left");
  expect(attr(seven, "aria-valuetext")).toMatch(/^7% left, Resets in 1h 25m, /);
  expect(plain(seven)).toBe(`5-hour7% leftresets ${formatTime(NOW + 85 * 60_000, "clock")}`);
  const half = meterOf(42);
  expect(half).toContain('data-tone="ok"');
  expect(half).toContain("width:58%");
  expect(plain(half)).toBe("5-hour58% left");
  expect(meterOf(80)).toContain('data-tone="ok"');
  expect(meterOf(81)).toContain('data-tone="warn"');
  expect(meterOf(95)).toContain('data-tone="warn"');
  expect(meterOf(96)).toContain('data-tone="danger"');
  const out = meterOf(100);
  expect(out).toContain('data-tone="danger"');
  expect(attr(out, "aria-label")).toBe("5-hour: 0% left");
});

test("a theme moves where the meter changes colour with meter.mid-below and meter.low-below", () => {
  expect(meterTone(55, { mid: 50, low: 15 })).toBe("ok");
  expect(meterTone(49, { mid: 50, low: 15 })).toBe("warn");
  expect(meterTone(14, { mid: 50, low: 15 })).toBe("danger");
  expect(meterTone(19)).toBe("warn");
  expect(meterTone(20)).toBe("ok");
  expect(meterTone(4)).toBe("danger");
  const themes = {
    resolved: { tokens: { "meter.mid-below": "50", "meter.low-below": "15" } },
    subscribe: () => () => {},
  };
  const kit = { themes } as unknown as Kit;
  const themed = (used: number) =>
    renderToString(
      <KitContext.Provider value={kit}>
        <Meter left={100 - used} now={NOW} />
      </KitContext.Provider>,
    );
  expect(themed(45)).toContain('data-tone="ok"');
  expect(themed(70)).toContain('data-tone="warn"');
  expect(themed(86)).toContain('data-tone="danger"');
  expect(meterOf(70)).toContain('data-tone="ok"');
});

test("a reset that has passed shows no countdown, and the limits are asked for again once core had time to read them", async () => {
  const past = line(account(), { windows: [windowOf(50, NOW - 60_000)] });
  expect(past).toContain("5-hour");
  expect(past).not.toContain("resets ");
  expect(attr(past, "aria-valuetext")).toBe("50% left");

  const reply = (resetsAt: number) => ({
    quota: { limits: [{ id: "five", window_seconds: 18000, used_percent: 50, resets_at: resetsAt / 1000 }] },
    fetched_at: iso(Date.now() - 10 * 60_000),
  });
  const stale = await mountWindows([account({ id: "stale", quota: reply(Date.now() - 4 * 60_000) })]);
  expect(stale.calls).toEqual(["stale"]);
  await stale.m.unmount();
  forgetWindows();
  const justReset = await mountWindows([account({ id: "just", quota: reply(Date.now() - 60_000) })]);
  expect(justReset.calls).toEqual([]);
  await justReset.m.unmount();
  forgetWindows();
  const fresh = await mountWindows([account({ id: "fresh", quota: reply(Date.now() + HOUR) })]);
  expect(fresh.calls).toEqual([]);
  expect(fresh.seen().get("fresh")?.state).toBe("read");
  await fresh.m.unmount();
});

test("an account page's Refresh reads its limits from core again, though GET /accounts carries a fresh copy", async () => {
  const calls: string[] = [];
  const kit = {
    api: {
      quota: (id: string) => {
        calls.push(id);
        return Promise.resolve({
          status: 200,
          body: { quota: { limits: [{ id: "five", window_seconds: 18000, used_percent: 70 }] } },
        });
      },
    },
    unauthorized: noop,
  } as unknown as Kit;
  const a = account({
    id: "a",
    quota: {
      quota: { limits: [{ id: "five", window_seconds: 18000, used_percent: 10 }] },
      fetched_at: iso(Date.now() - 60_000),
    },
  });
  let refresh = noop;
  let seen: Windows | undefined;
  function Probe() {
    const [n, setN] = useState(0);
    refresh = () => {
      forgetWindow("a");
      setN((x) => x + 1);
    };
    seen = useWindows([a], undefined, n).get("a");
    return <p>{seen?.state}</p>;
  }
  const m = await mountIn(
    <KitContext.Provider value={kit}>
      <Probe />
    </KitContext.Provider>,
  );
  expect(calls).toEqual([]);
  expect(seen?.limits[0]?.used_percent).toBe(10);
  await act(async () => {
    refresh();
  });
  await settle();
  expect(calls).toEqual(["a"]);
  expect(seen?.limits[0]?.used_percent).toBe(70);
  await m.unmount();
});

test("failureWord names every code core sends, from a code alone and from a request", () => {
  const words: Record<string, string> = {
    not_found: "Model not served",
    quota: "Limit used up",
    rate_limit: "Rate limited",
    auth: "Sign-in refused",
    permission: "Sign-in refused",
    account_closed: "Account closed",
    upstream: "Provider error",
    unavailable: "Provider unavailable",
    provider_paused: "Provider paused",
    extension_timeout: "Timed out",
    cancelled: "Cancelled",
    invalid_request: "Request refused",
    unsupported: "Not supported",
    extension_crashed: "Provider stopped",
    extension_protocol: "Provider stopped",
    extension_unavailable: "Provider stopped",
    internal: "pluxy error",
  };
  for (const [code, word] of Object.entries(words)) {
    expect(failureWord(code)).toBe(word);
    expect(failureWord({ error_code: code, status: 500, account: "acc_1" })).toBe(word);
  }
  expect(failureWord("upstream", 529)).toBe("Overloaded");
  expect(failureWord({ error_code: "upstream", status: 529, account: "a" })).toBe("Overloaded");
  expect(failureWord("teapot", 418)).toBe("Failed 418");
  expect(failureWord(undefined, 502)).toBe("Failed 502");
  expect(failureWord(undefined)).toBe("Failed");
  expect(failureWord({ error_code: "auth", status: 401 })).toBe("Key refused");
  expect(
    failureWord({
      error_code: "auth",
      status: 401,
      tried: [{ account: "a", provider: "p", result: "auth" }],
    }),
  ).toBe("Sign-in refused");
});

test("stateText gives an account's condition words, and an extension that is off reads Turned off", () => {
  const words = [
    "active",
    "cooling",
    "exhausted",
    "needs_login",
    "banned",
    "broken",
    "no_provider",
    "disabled",
  ].map((s) => stateText(s, "account"));
  expect(words).toEqual([
    "Serving",
    "Cooling down",
    "Limit used up",
    "Needs sign-in",
    "Closed by provider",
    "Cannot be read",
    "Provider stopped",
    "Turned off",
  ]);
  expect(stateText("disabled", "extension")).toBe("Turned off");
  expect(stateText("enabled", "extension")).toBe("Turned on");
  expect(stateText("active")).toBe("Running");
});

test("ConfirmButton shows its question while it asks, and is unchanged without one", async () => {
  const before = renderToString(<ConfirmButton onConfirm={noop}>Delete</ConfirmButton>);
  expect(
    renderToString(
      <ConfirmButton onConfirm={noop} question="Delete the key?">
        Delete
      </ConfirmButton>,
    ),
  ).toBe(before);
  const ask = async (question?: string) => {
    const m = await mountIn(
      <ConfirmButton onConfirm={noop} question={question}>
        Delete
      </ConfirmButton>,
    );
    const b = all(m.root, "button")[0] as FakeNode;
    await act(async () => {
      b.dispatchEvent(new Event("click"));
    });
    await settle();
    const text = m.text();
    await m.unmount();
    return text;
  };
  expect(await ask("Delete the key Claude Code? Tools using it stop working.")).toBe(
    "Delete the key Claude Code? Tools using it stop working.Yes, deleteCancel",
  );
  expect(await ask()).toBe("Yes, deleteCancel");
});

const loaded = <T,>(state: Partial<Loaded<T>>): Loaded<T> =>
  ({ loading: false, reload: noop, ...state }) as Loaded<T>;

test("a pane never says it is empty while it loads or failed", () => {
  const pane = (load: Loaded<string[]>) =>
    plain(
      renderToString(
        <Phases
          load={load}
          loading="Loading accounts…"
          failed={{ title: "pluxy did not answer" }}
          isEmpty={(d) => d.length === 0}
          empty={<p>No accounts yet</p>}
        >
          {(d) => <p>{d.join(" and ")}</p>}
        </Phases>,
      ),
    );
  const loading = pane(loaded({ phase: "loading", loading: true }));
  expect(loading).toContain("Loading accounts…");
  expect(loading).not.toContain("No accounts yet");
  const failed = pane(loaded({ phase: "failed", error: "connection refused" }));
  expect(failed).toContain("pluxy did not answer");
  expect(failed).toContain("Try again");
  expect(failed).toContain("connection refused");
  expect(failed).not.toContain("No accounts yet");
  const stale = pane(loaded({ phase: "failed", error: "timeout", data: ["alpha", "beta"] }));
  expect(stale).toMatch(/Could not refresh\. Showing what pluxy said at .+\./);
  expect(stale).toContain("alpha and beta");
  expect(stale).not.toContain("No accounts yet");
  const failedEmpty = pane(loaded({ phase: "failed", error: "timeout", data: [] }));
  expect(failedEmpty).not.toContain("No accounts yet");
  expect(failedEmpty).toContain("pluxy did not answer");
  expect(failedEmpty).toContain("Try again");
  expect(pane(loaded({ phase: "ready", data: [] }))).toBe("No accounts yet");
  expect(pane(loaded({ phase: "ready", data: ["alpha"] }))).toBe("alpha");
});

test("a loading pane shows its placeholder only after 150 ms", async () => {
  const m = await mountIn(<StatePane kind="loading" title="Loading accounts…" />);
  const bars = () =>
    all(m.root, "span").filter((n) =>
      n.attributes.some((a) => a.name === "class" && a.value === "b-skeleton-row"),
    ).length;
  expect(m.text()).toBe("Loading accounts…");
  expect(bars()).toBe(0);
  await Bun.sleep(100);
  await settle();
  expect(bars()).toBe(0);
  await Bun.sleep(100);
  await settle();
  expect(bars()).toBe(3);
  await m.unmount();
});

test("a failed pane holds core's error, masked, under Details", () => {
  const html = renderToString(
    <PrivacyContext.Provider value={privacyMasks(true)}>
      <StatePane kind="failed" title="Could not read the accounts" details="bob@example.com refused" />
    </PrivacyContext.Provider>,
  );
  expect(html).toContain("<summary>Details</summary>");
  expect(html).not.toContain("bob@example.com");
});

test("a pane button can wait: disabled, with its label saying what it waits for", async () => {
  const m = await mountIn(
    <StatePane
      kind="empty"
      title="No pluxy is installed"
      primary={{ label: "Answer the confirmation window…", onClick: noop, disabled: true }}
      secondary={{ label: "Change where pluxy runs", href: "#/settings/connection" }}
    />,
  );
  const wait = all(m.root, "button")[0] as FakeNode;
  expect(wait.textContent).toBe("Answer the confirmation window…");
  expect(wait.disabled).toBe(true);
  const link = all(m.root, "a")[0] as FakeNode;
  expect(link.attributes.find((a) => a.name === "href")?.value).toBe("#/settings/connection");
  await m.unmount();
});

test("a setting that saves on change says Saving…, then goes back with a notice when the save fails", async () => {
  let answer: (r: Reply<unknown>) => void = noop;
  function Probe() {
    const s = useSetting(false, () => new Promise<Reply<unknown>>((resolve) => (answer = resolve)));
    return (
      <SettingRow
        name="Log every request"
        description="Keeps each request's log."
        saving={s.saving}
        error={s.error}
      >
        <Switch label="Log every request" checked={s.value} onChange={s.set} />
      </SettingRow>
    );
  }
  const m = await mountIn(<Probe />);
  const input = all(m.root, "input")[0] as FakeNode;
  expect(m.text()).not.toContain("Saving…");
  input.checked = true;
  await act(async () => {
    input.dispatchEvent(new Event("change"));
  });
  await settle();
  expect(m.text()).toContain("Saving…");
  expect(input.checked).toBe(true);
  await act(async () => {
    answer({ status: 500, error: { code: "internal", message: "the disk is full" } });
  });
  await settle();
  expect(m.text()).not.toContain("Saving…");
  expect(m.text()).toContain("the disk is full");
  expect(input.checked).toBe(false);
  await m.unmount();
});

test("a setting that was saved says Saved, and the next change takes it away until that one is saved too", async () => {
  let answer: (r: Reply<unknown>) => void = noop;
  function Probe() {
    const s = useSetting(false, () => new Promise<Reply<unknown>>((resolve) => (answer = resolve)));
    return (
      <SettingRow name="Log every request" saving={s.saving} saved={s.saved} error={s.error}>
        <Switch label="Log every request" checked={s.value} onChange={s.set} />
      </SettingRow>
    );
  }
  const m = await mountIn(<Probe />);
  const input = all(m.root, "input")[0] as FakeNode;
  const toggle = async (on: boolean) => {
    input.checked = on;
    await act(async () => {
      input.dispatchEvent(new Event("change"));
    });
    await settle();
  };
  const reply = async (r: Reply<unknown>) => {
    await act(async () => {
      answer(r);
    });
    await settle();
  };
  expect(m.text()).not.toContain("Saved");
  await toggle(true);
  expect(m.text()).toContain("Saving…");
  expect(m.text()).not.toContain("Saved");
  await reply({ status: 200, body: {} });
  expect(m.text()).toContain("Saved");
  expect(m.text()).not.toContain("Saving…");
  await toggle(false);
  expect(m.text()).not.toContain("Saved");
  await reply({ status: 200, body: {} });
  expect(m.text()).toContain("Saved");
  await toggle(true);
  await reply({ status: 500, error: { code: "internal", message: "the disk is full" } });
  expect(m.text()).not.toContain("Saved");
  expect(m.text()).toContain("the disk is full");
  await m.unmount();
});

test("a 401 reply or empty error string never says Saved, and 401 asks to sign in", async () => {
  let answer: (r: Reply<unknown> | string | undefined) => void = noop;
  let unauthorizedCalls = 0;
  const kit = { unauthorized: () => unauthorizedCalls++ } as unknown as Kit;
  function Probe() {
    const s = useSetting(
      false,
      () => new Promise<Reply<unknown> | string | undefined>((resolve) => (answer = resolve)),
    );
    return (
      <SettingRow name="Log every request" saving={s.saving} saved={s.saved} error={s.error}>
        <Switch label="Log every request" checked={s.value} onChange={s.set} />
      </SettingRow>
    );
  }
  const m = await mountIn(
    <KitContext.Provider value={kit}>
      <Probe />
    </KitContext.Provider>,
  );
  const input = all(m.root, "input")[0] as FakeNode;
  const toggle = async (on: boolean) => {
    input.checked = on;
    await act(async () => {
      input.dispatchEvent(new Event("change"));
    });
    await settle();
  };
  const reply = async (r: Reply<unknown> | string | undefined) => {
    await act(async () => {
      answer(r);
    });
    await settle();
  };

  await toggle(true);
  await reply({ status: 401, error: { code: "unauthorized", message: "session expired" } });
  expect(unauthorizedCalls).toBe(1);
  expect(m.text()).not.toContain("Saved");
  expect(m.text()).not.toContain("Saving…");
  expect(m.text()).not.toContain("session expired");
  expect(input.checked).toBe(false);

  await toggle(true);
  await reply("");
  expect(m.text()).not.toContain("Saved");
  expect(input.checked).toBe(false);

  await toggle(true);
  await reply(undefined);
  expect(m.text()).toContain("Saved");
  expect(input.checked).toBe(true);
  await m.unmount();
});

test("a Settings page's search keeps the rows that hold every word, in the name, sentence, note or key", async () => {
  const rows = () => (
    <>
      <SettingRow
        name="Log every request"
        description="Keeps each request's log."
        configKey="logs.request_log"
      >
        <input />
      </SettingRow>
      <SettingRow name="Outbound proxy" description="Send requests through this proxy.">
        <input />
      </SettingRow>
      <SettingRow name="Address" note="Takes effect the next time pluxy starts.">
        <input />
      </SettingRow>
    </>
  );
  const names = (query: string) =>
    plain(
      renderToString(<SettingsSearchContext.Provider value={query}>{rows()}</SettingsSearchContext.Provider>),
    );
  expect(names("")).toContain("Log every request");
  expect(names("")).toContain("Outbound proxy");
  expect(names("PROXY through")).toContain("Outbound proxy");
  expect(names("PROXY through")).not.toContain("Log every request");
  expect(names("proxy log")).not.toContain("Outbound proxy");
  expect(names("proxy log")).not.toContain("Log every request");
  expect(names("request_log")).toContain("Log every request");
  expect(names("request_log")).not.toContain("Address");
  expect(names("starts")).toContain("Address");
  expect(names("starts")).not.toContain("Outbound proxy");
});

test("a setting that worked keeps its value; a disabled one says why", async () => {
  function Probe() {
    const s = useSetting("a", () => ({ status: 200, body: {} }) as Reply<unknown>);
    return (
      <SettingRow name="Mode" saving={s.saving} error={s.error}>
        <button type="button" onClick={() => s.set("b")}>
          {s.value}
        </button>
      </SettingRow>
    );
  }
  const m = await mountIn(<Probe />);
  const b = all(m.root, "button")[0] as FakeNode;
  await act(async () => {
    b.dispatchEvent(new Event("click"));
  });
  await settle();
  expect(b.textContent).toBe("b");
  expect(all(m.root, "p")).toHaveLength(0);
  await m.unmount();
  const off = renderToString(
    <SettingRow name="Port" configKey="port" disabled="pluxy runs as a service, so its port is set there.">
      <input />
    </SettingRow>,
  );
  expect(off).toContain("<fieldset disabled");
  expect(plain(off)).toContain("pluxy runs as a service, so its port is set there.");
});

test("SettingRow hides a switch label only when the switch is the row's sole control", async () => {
  const css = await Bun.file(new URL("../kit/parts/parts.css", import.meta.url)).text();
  expect(css).not.toMatch(/\.setting-control\s+\.switch\b/);
  expect(css).toMatch(/\.setting-control\s+fieldset\s*>\s*\.switch\s+\.label\b/);
});

test("in privacy mode an unlabelled account's ID is masked wherever the row shows it", () => {
  const a = account({
    id: "work-laptop",
    cooldowns: [{ scope: "account", kind: "rate_limit", until: later }],
  });
  const html = hidden(<Line a={a} windows={[windowOf(10)]} />);
  expect(shown(html)).not.toContain("work-laptop");
  expect(plain(html)).toContain("wo***op");
  expect(html).toContain('aria-label="Try again now: wo***op"');
});

function Named(props: { accounts?: Account[]; id: string }) {
  return <p>{useNaming(props.accounts).byId(props.id)}</p>;
}

test("in privacy mode an account a list does not hold is named by its ID, masked", () => {
  const listed = [account({ id: "acc_1", label: "alice@example.com" })];
  expect(plain(hidden(<Named accounts={listed} id="work-laptop" />))).toBe("wo***op");
  expect(plain(hidden(<Named id="work-laptop" />))).toBe("wo***op");
  expect(plain(hidden(<Named accounts={listed} id="acc_1" />))).toBe("al***@e***.com");
});

test("in privacy mode a fix that fails names the account masked", async () => {
  const m = await mountIn(
    <PrivacyContext.Provider value={privacyMasks(true)}>
      <Line
        a={account({ label: "Work laptop", disabled: true })}
        run={async () => "could not turn on Work laptop"}
      />
    </PrivacyContext.Provider>,
  );
  const b = all(m.root, "button").find((n) => n.textContent === "Turn on");
  await act(async () => {
    b?.dispatchEvent(new Event("click"));
  });
  await settle();
  expect(m.text()).toContain("could not turn on Wo***op");
  expect(m.text()).not.toContain("Work laptop");
  await m.unmount();
});

test("in privacy mode a setting's disabled reason is masked", () => {
  const html = hidden(
    <SettingRow name="Port" disabled="Set by the service file of bob@example.com.">
      <input />
    </SettingRow>,
  );
  expect(shown(html)).not.toContain("bob@example.com");
  expect(plain(html)).toContain("Set by the service file of b***@e***.com.");
});

test("a setting changed again while it saves sends the newer value only after the first save ends", async () => {
  const sent: boolean[] = [];
  const answers: ((r: Reply<unknown>) => void)[] = [];
  let set: (v: boolean) => Promise<void> = async () => {};
  function Probe() {
    const s = useSetting(false, (v) => {
      sent.push(v);
      return new Promise<Reply<unknown>>((resolve) => answers.push(resolve));
    });
    set = s.set;
    return (
      <SettingRow name="Mode" saving={s.saving} error={s.error}>
        <span>{String(s.value)}</span>
      </SettingRow>
    );
  }
  const m = await mountIn(<Probe />);
  await act(async () => {
    void set(true);
  });
  await act(async () => {
    void set(false);
  });
  await act(async () => {
    void set(true);
  });
  await settle();
  expect(sent).toEqual([true]);
  expect(m.text()).toContain("Saving…");
  await act(async () => answers[0]?.({ status: 200, body: {} }));
  await settle();
  expect(sent).toEqual([true, true]);
  expect(m.text()).toContain("Saving…");
  await act(async () => answers[1]?.({ status: 200, body: {} }));
  await settle();
  expect(sent).toEqual([true, true]);
  expect(m.text()).not.toContain("Saving…");
  expect(m.text()).toContain("true");
  await m.unmount();
});

test("ConfirmButton's answers are described by its question, and focus comes back after a confirm", async () => {
  let confirmed = 0;
  const m = await mountIn(
    <ConfirmButton onConfirm={() => confirmed++} question="Delete the key Claude Code?">
      Delete
    </ConfirmButton>,
  );
  const press = async (label: string) => {
    const b = all(m.root, "button").find((n) => n.textContent === label);
    if (!b) throw new Error(`no ${label}`);
    await act(async () => {
      b.dispatchEvent(new Event("click"));
    });
    await settle();
  };
  await press("Delete");
  const question = all(m.root, "span").find((n) => n.textContent === "Delete the key Claude Code?");
  const id = question?.attributes.find((a) => a.name === "id")?.value;
  expect(id).toBeTruthy();
  for (const answer of ["Yes, delete", "Cancel"]) {
    const b = all(m.root, "button").find((n) => n.textContent === answer);
    expect(b?.attributes.find((a) => a.name === "aria-describedby")?.value).toBe(id);
  }
  expect(m.document.activeElement.textContent).toBe("Cancel");
  await press("Yes, delete");
  expect(confirmed).toBe(1);
  expect(m.document.activeElement.textContent).toBe("Delete");
  expect(m.document.activeElement.localName).toBe("button");
  await m.unmount();
});

test("a failed limits read is read again when the page refreshes, and not before", async () => {
  const calls: string[] = [];
  let fail = true;
  const kit = {
    api: {
      quota: (id: string) => {
        calls.push(id);
        return Promise.resolve(
          fail
            ? { status: 500, error: { code: "internal", message: "no answer" } }
            : {
                status: 200,
                body: {
                  quota: { limits: [{ id: "five", window_seconds: 18000, used_percent: 40 }] },
                  fetched_at: iso(Date.now()),
                },
              },
        );
      },
    },
    unauthorized: noop,
  } as unknown as Kit;
  const accounts = [account({ id: "one" })];
  let refresh: () => void = noop;
  let seen = new Map<string, Windows>();
  function Probe() {
    const [n, setN] = useState(0);
    refresh = () => setN((x) => x + 1);
    seen = useWindows(accounts, undefined, n);
    return <p>{n}</p>;
  }
  const m = await mountIn(
    <KitContext.Provider value={kit}>
      <Probe />
    </KitContext.Provider>,
  );
  expect(calls).toEqual(["one"]);
  expect(seen.get("one")?.state).toBe("failed");
  fail = false;
  await act(async () => refresh());
  await settle();
  expect(calls).toEqual(["one", "one"]);
  expect(seen.get("one")?.state).toBe("read");
  await act(async () => refresh());
  await settle();
  expect(calls).toEqual(["one", "one"]);
  await m.unmount();
});

test("a quota-only account is named after its own service", () => {
  expect(providerName("pluxy/ollama-quota")).toBe("Ollama Cloud");
  expect(providerName("pluxy/zai-quota")).toBe("Z.ai");
});
