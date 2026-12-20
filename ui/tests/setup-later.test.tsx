import { afterEach, expect, jest, test } from "bun:test";
import { act } from "preact/test-utils";
import type { Reply } from "../kit/host";
import { HomePage } from "../kit/pages/home";
import { SetupLaterCard } from "../kit/pages/setupLater";
import { all, restoreDom } from "./fakeDom";
import {
  account,
  attribute,
  buttonIn,
  CLAUDE_PICK,
  client,
  flush,
  hasButton,
  IMPORT,
  linkIn,
  must,
  press,
  withPart,
  world,
} from "./setupWorld";

afterEach(() => {
  restoreDom();
  if (jest.isFakeTimers()) jest.useRealTimers();
});

const HERE = "http://127.0.0.1:8317";

test("no note, or a note about another pluxy: no card, and nothing is read", async () => {
  const notes: Record<string, string>[] = [{}, { "setup-later": "http://10.0.0.5:8317" }];
  for (const prefs of notes) {
    const w = world({ firstRun: false, prefs });
    const m = await w.mount(<SetupLaterCard />);
    expect(withPart(m.root, "setup-later")).toHaveLength(0);
    expect(w.calls).toEqual([]);
    restoreDom();
  }
});

const steps = (card: Parameters<typeof all>[0]) =>
  all(card, "li").map((li) => [li.childNodes[1]?.textContent, attribute(li, "data-state")]);

test("after Finish later: the steps, which are done, how many are left, and Continue setup", async () => {
  const w = world({
    firstRun: false,
    prefs: { "setup-later": HERE },
    picks: [{ ...CLAUDE_PICK, installed: true }],
    accounts: [account("acc_00000001")],
  });
  const m = await w.mount(<SetupLaterCard />);
  const card = must(withPart(m.root, "setup-later")[0]);
  expect(card.textContent).toContain("Finish setting up pluxy");
  expect(card.textContent).toContain("1 step left.");
  expect(steps(card)).toEqual([
    ["Install", "done"],
    ["Accounts", "done"],
    ["Coding tools", "todo"],
  ]);
  expect(attribute(linkIn(card, "Continue setup"), "href")).toBe("#/setup");
});

test("with a CLIProxyAPI found the switch is the first step, and done once pluxy switched or imported", async () => {
  const pending = world({ firstRun: false, prefs: { "setup-later": HERE }, imports: [IMPORT] });
  const m = await pending.mount(<SetupLaterCard />);
  const card = must(withPart(m.root, "setup-later")[0]);
  expect(card.textContent).toContain("4 steps left.");
  expect(steps(card)).toEqual([
    ["Switch from CLIProxyAPI", "todo"],
    ["Install", "todo"],
    ["Accounts", "todo"],
    ["Coding tools", "todo"],
  ]);
  restoreDom();
  const imported = world({
    firstRun: false,
    prefs: { "setup-later": HERE },
    imports: [
      { ...IMPORT, last_import: { at: "2026-11-20T10:30:00Z", brought: 3, changed: 0, not_brought: 0 } },
    ],
  });
  const m2 = await imported.mount(<SetupLaterCard />);
  const card2 = must(withPart(m2.root, "setup-later")[0]);
  expect(card2.textContent).toContain("3 steps left.");
  expect(steps(card2)[0]).toEqual(["Switch from CLIProxyAPI", "done"]);
});

test("a tool that uses pluxy counts as done, and the card goes once every step is", async () => {
  const w = world({
    firstRun: false,
    prefs: { "setup-later": HERE },
    picks: [{ ...CLAUDE_PICK, installed: true }],
    accounts: [account("acc_00000001")],
    clients: [client("claude-code", "Claude Code", { state: "configured" })],
  });
  const m = await w.mount(<SetupLaterCard />);
  expect(withPart(m.root, "setup-later")).toHaveLength(0);
  restoreDom();
  const partial = world({
    firstRun: false,
    prefs: { "setup-later": HERE },
    picks: [{ ...CLAUDE_PICK, installed: true }],
    clients: [client("claude-code", "Claude Code", { state: "configured" })],
  });
  const m2 = await partial.mount(<SetupLaterCard />);
  expect(steps(must(withPart(m2.root, "setup-later")[0]))).toEqual([
    ["Install", "done"],
    ["Accounts", "todo"],
    ["Coding tools", "done"],
  ]);
});

test("a note written by the older setup, with its ' tested' ending, still counts as pending", async () => {
  const w = world({ firstRun: false, prefs: { "setup-later": `${HERE} tested` } });
  const m = await w.mount(<SetupLaterCard />);
  expect(must(withPart(m.root, "setup-later")[0]).textContent).toContain("3 steps left.");
});

test("Hide takes the card and the note away", async () => {
  const w = world({ firstRun: false, prefs: { "setup-later": HERE } });
  const m = await w.mount(<SetupLaterCard />);
  await press(buttonIn(m.root, "Hide"));
  expect(withPart(m.root, "setup-later")).toHaveLength(0);
  expect(w.prefs.get("setup-later")).toBeUndefined();
});

async function slowPackages() {
  jest.useFakeTimers();
  const packages = Promise.withResolvers<Reply<unknown>>();
  const w = world({
    firstRun: false,
    prefs: { "setup-later": HERE },
    reply: (c) => (c.path === "/packages" ? packages.promise : undefined),
  });
  const m = await w.mount(<HomePage />);
  expect(withPart(m.root, "setup-later")).toHaveLength(0);
  await act(async () => {
    jest.advanceTimersByTime(1_000);
  });
  const card = must(withPart(m.root, "setup-later")[0], "setup reminder while packages are loading");
  expect(card.textContent).toContain("Checking setup progress…");
  expect(attribute(linkIn(card, "Continue setup"), "href")).toBe("#/setup");
  expect(steps(card)).toEqual([]);
  expect(hasButton(card, "Try again")).toBe(false);
  return { w, m, card, answer: packages.resolve };
}

test("Home offers Continue setup while packages are loading, then shows the steps", async () => {
  const { m, answer } = await slowPackages();
  answer({ status: 200, body: { packages: [] } });
  await flush();
  expect(must(withPart(m.root, "setup-later")[0]).textContent).toContain("3 steps left.");
});

test("a slow read that fails offers a retry", async () => {
  const { m, answer } = await slowPackages();
  answer({ status: 0 });
  await flush();
  const card = must(withPart(m.root, "setup-later")[0]);
  expect(card.textContent).toContain("Could not check setup progress.");
  expect(hasButton(card, "Try again")).toBe(true);
});

test("Hide during a slow read keeps the reminder dismissed when the reply arrives", async () => {
  const { w, m, card, answer } = await slowPackages();
  await press(buttonIn(card, "Hide"));
  expect(w.prefs.get("setup-later")).toBeUndefined();
  expect(withPart(m.root, "setup-later")).toHaveLength(0);
  answer({ status: 200, body: { packages: [] } });
  await flush();
  expect(withPart(m.root, "setup-later")).toHaveLength(0);
});

test("Home keeps Continue setup available when the first read fails and shows progress after retry", async () => {
  let busy = true;
  const w = world({
    firstRun: false,
    prefs: { "setup-later": HERE },
    reply: (c) =>
      busy && c.path === "/setup"
        ? { status: 503, error: { code: "unavailable", message: "core is busy" } }
        : undefined,
  });
  const m = await w.mount(<HomePage />);
  const card = must(withPart(m.root, "setup-later")[0], "setup reminder on Home");
  expect(card.textContent).toContain("Could not check setup progress.");
  expect(attribute(linkIn(card, "Continue setup"), "href")).toBe("#/setup");
  expect(steps(card)).toEqual([]);
  busy = false;
  await press(buttonIn(card, "Try again"));
  expect(must(withPart(m.root, "setup-later")[0]).textContent).toContain("3 steps left.");
});

for (const path of ["/accounts", "/status", "/packages"]) {
  test(`a failed ${path} read cannot mark setup complete before a retry`, async () => {
    let offline = true;
    const w = world({
      firstRun: false,
      prefs: { "setup-later": HERE },
      picks: [{ ...CLAUDE_PICK, installed: true }],
      accounts: [account("acc_00000001")],
      clients: [client("claude-code", "Claude Code", { state: "configured" })],
      reply: (c) => (offline && c.path === path ? { status: 0 } : undefined),
    });
    const m = await w.mount(<SetupLaterCard />);
    const card = must(withPart(m.root, "setup-later")[0], "setup reminder");
    expect(steps(card)).toEqual([]);
    offline = false;
    await press(buttonIn(card, "Try again"));
    expect(withPart(m.root, "setup-later")).toHaveLength(0);
  });
}

test("the reminder can still be hidden when a read rejects", async () => {
  const w = world({
    firstRun: false,
    prefs: { "setup-later": HERE },
    reply: (c) => (c.path === "/setup" ? Promise.reject(new Error("offline")) : undefined),
  });
  const m = await w.mount(<SetupLaterCard />);
  await press(buttonIn(m.root, "Hide"));
  expect(withPart(m.root, "setup-later")).toHaveLength(0);
  expect(w.prefs.get("setup-later")).toBeUndefined();
});

test("an expired sign-in takes priority over a failed progress read", async () => {
  const w = world({
    firstRun: false,
    prefs: { "setup-later": HERE },
    reply: (c) => (c.path === "/accounts" ? { status: 401 } : { status: 0 }),
  });
  const m = await w.mount(<SetupLaterCard />);
  expect(w.signedOut.times).toBe(1);
  expect(withPart(m.root, "setup-later")).toHaveLength(0);
});

test("a pluxy that cannot say what setup found gets no card", async () => {
  const w = world({
    firstRun: false,
    prefs: { "setup-later": HERE },
    reply: (c) =>
      c.path === "/setup" ? { status: 404, error: { code: "not_found", message: "no" } } : undefined,
  });
  const m = await w.mount(<SetupLaterCard />);
  expect(withPart(m.root, "setup-later")).toHaveLength(0);
});

test("Home shows the card after Finish later even with no accounts yet", async () => {
  const w = world({ firstRun: false, prefs: { "setup-later": HERE }, accounts: [] });
  const m = await w.mount(<HomePage />);
  const card = withPart(m.root, "setup-later")[0];
  expect(card?.textContent).toContain("Finish setting up pluxy");
  expect(card?.textContent).toContain("3 steps left.");
  expect(attribute(linkIn(card as never, "Continue setup"), "href")).toBe("#/setup");
  await press(buttonIn(card as never, "Hide"));
  expect(withPart(m.root, "setup-later")).toHaveLength(0);
});
