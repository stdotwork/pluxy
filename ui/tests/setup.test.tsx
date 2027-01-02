import { afterEach, beforeEach, expect, test } from "bun:test";
import { act } from "preact/test-utils";
import type { Account, Gate, SetupImport, SetupPick } from "../kit/api";
import { FocusedContext } from "../kit/focus";
import { SetupPage } from "../kit/pages/setup";
import { onThisMachine, resumeStep, type SetupFacts, stepDone, stepsFor } from "../kit/pages/setup.helpers";
import { afterRequest, needsOwnRequest } from "../kit/pages/setupProof";
import { PrivacyContext, privacyMasks } from "../kit/privacy";
import { all, fakeHistory, fakeWindow, restoreDom } from "./fakeDom";
import {
  account,
  atStep,
  attribute,
  buttonIn,
  CLAUDE_PICK,
  CODEX_PICK,
  client,
  flush,
  foot,
  footLabels,
  goRail,
  hasButton,
  heading,
  IMPORT,
  kindIds,
  kindRow,
  linkIn,
  must,
  pick,
  press,
  primaryOf,
  rail,
  railSteps,
  screen,
  withPart,
  world,
} from "./setupWorld";

const place = { hash: "#/setup" };
const original = Object.getOwnPropertyDescriptor(globalThis, "location");
beforeEach(() => {
  place.hash = "#/setup";
  Object.defineProperty(globalThis, "location", { configurable: true, value: place });
});
afterEach(() => {
  restoreDom();
  if (original) Object.defineProperty(globalThis, "location", original);
  else Reflect.deleteProperty(globalThis, "location");
});

const HERE = "http://127.0.0.1:8317";
const THERE = "http://10.0.0.5:8317";

const WORK = account("acc_00000001", { label: "Work" });
const HOME = account("acc_00000002", { label: "Home" });
const KEY = account("acc_00000003", { label: "Paid key", kind: "api_key" });
const CONNECTED = client("claude-code", "Claude Code", { state: "configured" });
const CLAUDE_RUNS = { ...CLAUDE_PICK, installed: true };
const CPA: SetupImport = { ...IMPORT, address: "127.0.0.1:8317", running: { pid: 4242 } };

const READY = { picks: [CLAUDE_RUNS], accounts: [WORK], clients: [CONNECTED] };

const page = (options?: Parameters<typeof SetupPage>[0]["options"]) => (
  <FocusedContext.Provider value={true}>
    <SetupPage options={options} />
  </FocusedContext.Provider>
);

const mount = (init: Parameters<typeof world>[0] = {}, options?: Parameters<typeof page>[0]) => {
  const w = world(init);
  return w.mount(page(options)).then((m) => ({ w, m }));
};

const travel = async (by: number) => {
  await act(async () => fakeHistory().go(by));
  await flush();
};

const text = (root: Parameters<typeof screen>[0]) => screen(root).textContent;
const rows = (root: Parameters<typeof screen>[0], part: string) => withPart(screen(root), part);

test("the rail lists the steps that apply: the switch only when a CLIProxyAPI is found", async () => {
  const plain = await mount();
  expect(railSteps(plain.m.root)).toEqual(["accounts", "tools", "done"]);
  expect(rail(plain.m.root).map((r) => r.state)).toEqual(["now", "todo", "todo"]);
  restoreDom();
  const cpa = await mount({ imports: [CPA] });
  expect(railSteps(cpa.m.root)).toEqual(["switch", "accounts", "tools", "done"]);
});

test("the rail marks steps done and skipped, and counts the host's steps before it", async () => {
  const { m } = await mount(
    { picks: [CLAUDE_RUNS, CODEX_PICK], accounts: [WORK], skipped: ["tools"] },
    { before: ["Where it runs"] },
  );
  const items = rail(m.root);
  expect(items[0]).toMatchObject({ step: undefined, state: "done" });
  expect(items[0]?.text).toContain("Where it runs");
  expect(items.slice(1).map((r) => [r.step, r.state])).toEqual([
    ["accounts", "done"],
    ["tools", "skipped"],
    ["done", "now"],
  ]);
  expect(m.text()).toContain("Step 4 of 4");
  expect(items[2]?.text).toContain("skipped");
});

test("opening resumes at the first step neither done nor skipped", async () => {
  const cases: [string, Parameters<typeof world>[0], string][] = [
    ["nothing done", {}, "accounts"],
    ["a provider and no account", { picks: [CLAUDE_RUNS] }, "accounts"],
    ["a provider and an account", { picks: [CLAUDE_RUNS], accounts: [WORK] }, "tools"],
    [
      "everything done on a first run",
      { picks: [CLAUDE_RUNS], accounts: [WORK], clients: [CONNECTED] },
      "done",
    ],
    [
      "everything done after the first run",
      { firstRun: false, picks: [CLAUDE_RUNS], accounts: [WORK], clients: [CONNECTED] },
      "done",
    ],
    ["install skipped in an older pluxy", { skipped: ["install"] }, "accounts"],
    ["accounts skipped", { skipped: ["accounts"] }, "tools"],
    ["all skipped on a first run", { skipped: ["accounts", "tools"] }, "done"],
    ["all skipped after the first run", { firstRun: false, skipped: ["accounts", "tools"] }, "accounts"],
    [
      "tools skipped after the first run",
      { firstRun: false, picks: [CLAUDE_RUNS], accounts: [WORK], skipped: ["tools"] },
      "tools",
    ],
    ["the switch skipped", { imports: [CPA], skipped: ["switch"] }, "accounts"],
    ["the switch open", { imports: [CPA], picks: [CLAUDE_RUNS], skipped: ["accounts"] }, "switch"],
  ];
  const seen: [string, string | undefined][] = [];
  for (const [name, init] of cases) {
    const { m } = await mount(init);
    seen.push([name, atStep(m.root)]);
    restoreDom();
    Object.defineProperty(globalThis, "location", { configurable: true, value: place });
  }
  expect(seen).toEqual(cases.map(([name, , step]) => [name, step]));
});

test("Choose tools and Back move between steps and focus the heading; a rail button opens its step", async () => {
  const { m } = await mount({ picks: [CLAUDE_RUNS], accounts: [WORK], skipped: ["tools"] });
  await goRail(m.root, "accounts");
  expect(footLabels(m.root)).toEqual(["Choose tools"]);
  await press(buttonIn(foot(m.root), "Choose tools"));
  expect(atStep(m.root)).toBe("tools");
  expect(m.document.activeElement).toBe(heading(m.root));
  await press(buttonIn(foot(m.root), "Back"));
  expect(atStep(m.root)).toBe("accounts");
  expect(m.document.activeElement).toBe(heading(m.root));
  await goRail(m.root, "tools");
  expect(atStep(m.root)).toBe("tools");
  expect(m.document.activeElement).toBe(heading(m.root));
  const current = withPart(m.root, "setup-rail")[0];
  const item = must(all(must(current), "li").find((li) => attribute(li, "data-step") === "tools"));
  expect(attribute(must(all(item, "button")[0]), "aria-current")).toBe("step");
});

test("no step offers more than one way back and one way past it", async () => {
  const { m } = await mount({ imports: [CPA] });
  for (const step of railSteps(m.root)) {
    await goRail(m.root, must(step));
    const out = footLabels(m.root).filter((label) => label !== "Go to Overview");
    expect([step, out]).toEqual([
      step,
      step === "switch" ? ["Skip for now"] : step === "done" ? ["Back"] : ["Back", "Skip for now"],
    ]);
    expect(hasButton(m.root, "Finish later")).toBe(false);
  }
});

test("the browser's Back and Forward move between the steps, and a reload stays on the step", async () => {
  const init = { picks: [CLAUDE_RUNS], accounts: [WORK], skipped: ["accounts"] };
  const { m } = await mount(init);
  expect(atStep(m.root)).toBe("tools");
  await goRail(m.root, "accounts");
  await press(buttonIn(foot(m.root), "Choose tools"));
  await goRail(m.root, "tools");
  expect(fakeHistory().length).toBe(3);
  await travel(-1);
  expect(atStep(m.root)).toBe("accounts");
  expect(m.document.activeElement).toBe(heading(m.root));
  const reloaded = await world(init).mount(page());
  expect(atStep(reloaded.root)).toBe("accounts");
  await travel(1);
  expect(atStep(reloaded.root)).toBe("tools");
});

test("the first screen does not take focus from the page", async () => {
  const { m } = await mount();
  expect(m.document.activeElement).not.toBe(heading(m.root));
});

test("a pluxy on another computer says so wherever setup names the computer", async () => {
  const none = { ...READY, clients: [], skipped: ["tools"] };
  const remote = await mount({ ...none, address: THERE });
  await goRail(remote.m.root, "tools");
  expect(text(remote.m.root)).toContain("No coding tools found on the computer pluxy runs on");
  expect(text(remote.m.root)).not.toContain("this computer");
  restoreDom();
  const forced = await mount(none, { isRemote: true });
  await goRail(forced.m.root, "tools");
  expect(text(forced.m.root)).toContain("No coding tools found on the computer pluxy runs on");
  restoreDom();
  const local = await mount(none, { isRemote: false });
  await goRail(local.m.root, "tools");
  expect(text(local.m.root)).toContain("No coding tools found on this computer.");
  expect(onThisMachine(THERE)).toBe(false);
  expect(onThisMachine(HERE)).toBe(true);
});

test("with no tool found, Look again asks core to look and the host to refresh its own tools", async () => {
  let refreshed = 0;
  const { w, m } = await mount({ ...READY, clients: [] }, { onRefresh: () => refreshed++ });
  expect(atStep(m.root)).toBe("tools");
  await press(buttonIn(screen(m.root), "Look again"));
  expect(w.sent("POST", "/setup/scan")).toHaveLength(2);
  expect(refreshed).toBe(1);
});

test("while core looks for tools, Tools says so and not that there are none", async () => {
  const looking = { ...READY, unscanned: true, scanning: true, clients: [] };
  const here = await mount(looking);
  expect(atStep(here.m.root)).toBe("tools");
  expect(text(here.m.root)).toContain("Looking for coding tools on this computer…");
  expect(text(here.m.root)).not.toContain("No coding tools found");
  restoreDom();
  const there = await mount({ ...looking, address: THERE });
  expect(text(there.m.root)).toContain("Looking for coding tools on the computer pluxy runs on…");
});

const ORDER_PICKS: SetupPick[] = [
  pick("pluxy/qwen", "Qwen"),
  pick("pluxy/antigravity", "Antigravity"),
  pick("pluxy/xai", "Grok"),
  pick("pluxy/openai-compatible", "OpenAI Compatible"),
  pick("pluxy/gemini", "Gemini CLI"),
  pick("pluxy/codex", "Codex"),
  pick("pluxy/claude", "Claude"),
  pick("pluxy/kimi", "Kimi", { suggested: true, because: "Kimi is signed in on this computer" }),
  pick("pluxy/iflow", "iFlow", { installed: true }),
  pick("pluxy/vertex", "Vertex AI"),
  pick("pluxy/theme-pack", "Theme pack", { kind: "extension" }),
  pick("pluxy/claude-code", "Claude Code add-on", { kind: "client" }),
];

test("Accounts leads with Claude, Codex, Antigravity and xAI, then the other named kinds and what was found, the rest under More, and nothing that is not an account", async () => {
  const { m } = await mount({ picks: ORDER_PICKS });
  expect(kindIds(m.root)).toEqual([
    "claude",
    "codex",
    "antigravity",
    "xai",
    "gemini",
    "openai-compatible",
    "kimi",
    "iflow",
  ]);
  expect(kindRow(m.root, "codex").textContent).toContain("ChatGPT (Codex)");
  expect(kindRow(m.root, "openai-compatible").textContent).toContain("Other service");
  await press(buttonIn(screen(m.root), "More (2)"));
  expect(kindIds(m.root).slice(8)).toEqual(["qwen", "vertex"]);
  expect(text(m.root)).not.toContain("Theme pack");
});

test("a kind found on the computer says why in its own place, and is the one that stands out", async () => {
  const { m } = await mount({
    picks: [
      pick("pluxy/gemini", "Gemini CLI", {
        suggested: true,
        because: "Gemini CLI is installed on this computer",
      }),
      CODEX_PICK,
      CLAUDE_PICK,
    ],
    address: THERE,
  });
  expect(kindIds(m.root)).toEqual(["claude", "codex", "gemini"]);
  expect(kindRow(m.root, "gemini").textContent).toContain(
    "Gemini CLI is installed on the computer pluxy runs on",
  );
  const variant = (id: string) => attribute(buttonIn(kindRow(m.root, id), "Add"), "data-variant");
  expect([variant("claude"), variant("codex"), variant("gemini")]).toEqual([
    "secondary",
    "secondary",
    "primary",
  ]);
});

test("accounts whose kind is not installed offer to turn it on, and then serve", async () => {
  let on = false;
  const { w, m } = await mount({
    picks: [CLAUDE_PICK, CODEX_PICK],
    accounts: [WORK],
    reply: (c) => {
      if (c.path === "/setup/apply") on = true;
      if (c.path !== "/status") return undefined;
      return { status: 200, body: { extensions: on ? [{ id: "pluxy/claude" }] : [] } };
    },
  });
  expect(footLabels(m.root)).toEqual(["Skip for now"]);
  await press(buttonIn(kindRow(m.root, "claude"), "Turn on"));
  expect(w.sent("POST", "/setup/apply").map((c) => c.body)).toEqual([{ picks: ["pluxy/claude"] }]);
  expect(hasButton(kindRow(m.root, "claude"), "Turn on")).toBe(false);
  expect(footLabels(m.root)).toEqual(["Choose tools"]);
});

test("picking an account installs what it needs without a question and opens its sign-in", async () => {
  const { w, m } = await mount({ picks: [CLAUDE_PICK, CODEX_PICK] });
  expect(w.sent("POST", "/setup/apply")).toHaveLength(0);
  await press(buttonIn(kindRow(m.root, "codex"), "Add"));
  expect(w.sent("POST", "/setup/apply").map((c) => c.body)).toEqual([{ picks: ["pluxy/codex"] }]);
  expect(atStep(m.root)).toBe("accounts");
  expect(attribute(kindRow(m.root, "codex"), "data-open")).toBeDefined();
  expect(withPart(kindRow(m.root, "codex"), "method")).toHaveLength(1);
  await press(buttonIn(kindRow(m.root, "codex"), "Start"));
  expect(w.changed.times).toBeGreaterThan(0);
  expect(footLabels(m.root)).toEqual(["Choose tools"]);
});

test("while an account's kind gets ready, its row says so", async () => {
  const { m } = await mount({
    picks: [CLAUDE_PICK],
    reply: (c) => (c.path === "/setup/apply" ? new Promise(() => {}) : undefined),
  });
  await press(buttonIn(kindRow(m.root, "claude"), "Add"));
  expect(kindRow(m.root, "claude").textContent).toContain("Getting Claude ready…");
  expect(hasButton(kindRow(m.root, "claude"), "Close")).toBe(true);
});

test("a kind that cannot be installed says why in its row and can be tried again", async () => {
  const { w, m } = await mount({
    picks: [CLAUDE_PICK],
    reply: (c) =>
      c.path === "/setup/apply"
        ? {
            status: 200,
            body: { results: [{ id: "pluxy/claude", status: "error", error: "no space left." }] },
          }
        : undefined,
  });
  await press(buttonIn(kindRow(m.root, "claude"), "Add"));
  expect(atStep(m.root)).toBe("accounts");
  expect(kindRow(m.root, "claude").textContent).toContain("Could not install Claude: no space left.");
  await press(buttonIn(kindRow(m.root, "claude"), "Try again"));
  expect(w.sent("POST", "/setup/apply")).toHaveLength(2);
});

test("More opens as a toggle that keeps its place, says whether it is open, and folds the rest again", async () => {
  const { m } = await mount({ picks: ORDER_PICKS });
  const more = buttonIn(screen(m.root), "More (2)");
  expect(attribute(more, "aria-expanded")).toBe("false");
  await press(more);
  const toggle = buttonIn(screen(m.root), "Fewer");
  expect(toggle).toBe(more);
  expect(attribute(toggle, "aria-expanded")).toBe("true");
  expect(kindIds(m.root)).toContain("qwen");
  await press(toggle);
  expect(kindIds(m.root)).not.toContain("qwen");
  expect(attribute(buttonIn(screen(m.root), "More (2)"), "aria-expanded")).toBe("false");
});

test("one kind of account beyond the usual ones is shown, not folded", async () => {
  const { m } = await mount({ picks: [CLAUDE_PICK, pick("pluxy/kimi", "Kimi")] });
  expect(kindIds(m.root)).toEqual(["claude", "kimi"]);
  expect(all(screen(m.root), "button").some((b) => b.textContent.startsWith("More"))).toBe(false);
});

test("Other service says what it is for, without standing out", async () => {
  const { m } = await mount({ picks: [CLAUDE_PICK, pick("pluxy/openai-compatible", "OpenAI Compatible")] });
  const other = kindRow(m.root, "openai-compatible");
  expect(other.textContent).toContain(
    "Choose this for OpenRouter, Ollama or an OpenAI-compatible service that gave you a web address.",
  );
  expect(attribute(buttonIn(other, "Add"), "data-variant")).toBe("secondary");
});

test("someone with pluxy on another computer is led to linking until there is an account", async () => {
  const none = await mount({ picks: [CLAUDE_PICK] });
  expect(attribute(linkIn(screen(none.m.root), "Use accounts from another computer"), "href")).toBe(
    "#/setup?link",
  );
  restoreDom();
  const some = await mount({ picks: [CLAUDE_RUNS], accounts: [WORK], skipped: ["accounts"] });
  await goRail(some.m.root, "accounts");
  expect(withPart(some.m.root, "setup-link")).toHaveLength(0);
});

test("setup omits the invitation when it cannot check the link or devices", async () => {
  for (const unavailable of ["/link", "/devices"]) {
    const { m } = await mount({
      picks: [CLAUDE_PICK],
      reply: ({ path }) => (path === unavailable ? { status: 404 } : undefined),
    });
    expect(withPart(m.root, "setup-link")).toHaveLength(0);
    expect(kindIds(m.root)).toEqual(["claude"]);
    restoreDom();
  }
});

test("someone back from linking is told where the link to your home stands", async () => {
  const home = { core_id: "h", name: "Desk" };
  const cases: [Record<string, unknown>, Account[], string][] = [
    [{ state: "waiting", home }, [], "Waiting for Desk to approve this computer."],
    [
      { state: "linked", home, connection: "online" },
      [],
      "This computer is linked to Desk, but has no accounts from it yet.",
    ],
    [
      { state: "linked", home, connection: "online" },
      [{ ...WORK, source: "home" }],
      "This computer uses the accounts on Desk.",
    ],
    [
      { state: "linked", home, connection: "offline" },
      [{ ...WORK, source: "home" }],
      "This computer is linked to Desk, which is not answering now.",
    ],
  ];
  for (const [link, accounts, says] of cases) {
    restoreDom();
    const { m } = await mount({
      picks: [CLAUDE_RUNS],
      accounts,
      reply: (c) => (c.path === "/link" ? { status: 200, body: link } : undefined),
    });
    await goRail(m.root, "accounts");
    const line = must(withPart(m.root, "setup-link")[0]);
    expect(line.textContent).toContain(says);
    expect(line.textContent).not.toContain("Use accounts from another computer");
    expect(attribute(linkIn(line, "Open the link"), "href")).toBe(
      accounts.length ? "#/devices" : "#/setup?link",
    );
  }
});

test("reopening Setup while waiting for approval shows the words to compare at home", async () => {
  const home = { core_id: "desk", name: "Desk", address: THERE };
  const link = { core_id: "kitchen", name: "Kitchen", state: "waiting", home, match: "blue-tall-wall" };
  const { m } = await mount({
    reply: ({ path }) => (path === "/link" ? { status: 200, body: link } : undefined),
  });
  await import("../kit/pages/groups/devices");
  await flush();
  expect(m.text()).toContain("Waiting for Desk to approve");
  expect(m.text()).toContain("blue-tall-wall");
});

test("reopening Setup without shared accounts resumes sharing and still offers local sign-in", async () => {
  const home = { core_id: "desk", name: "Desk", address: THERE };
  const link = { core_id: "kitchen", name: "Kitchen", state: "linked", home, connection: "online" };
  const { m } = await mount({
    firstRun: false,
    reply: ({ path }) => {
      if (path === "/link") return { status: 200, body: link };
      if (path === "/models") return { status: 200, body: { models: [] } };
    },
  });
  expect(text(m.root)).toContain("On Desk, open Devices and select Kitchen");
  expect(primaryOf(m.root).textContent).toBe("Check again");
  await press(buttonIn(m.root, "Add an account"));
  expect(kindIds(m.root)).toContain("claude");
  await travel(-1);
  expect(primaryOf(m.root).textContent).toBe("Check again");
});

test("a declined link explains why Setup is asking again, without repeating an old decline", async () => {
  place.hash = "#/setup?link";
  const home = { core_id: "desk", name: "Desk", address: THERE };
  const ended = { why: "declined", at: new Date().toISOString(), home };
  const local = { core_id: "kitchen", name: "Kitchen" };
  let link: object = { ...local, state: "none", ended };
  const { w, m } = await mount({
    reply: ({ path }) => (path === "/link" ? { status: 200, body: link } : undefined),
  });
  await import("../kit/pages/groups/devices");
  await flush();
  const notice = "Desk declined the link request";
  expect(m.text()).not.toContain(notice);
  link = { ...local, state: "waiting", home, match: "blue-tall-wall" };
  await w.emit("link.changed");
  expect(m.text()).toContain("Waiting for Desk to approve");
  link = { ...local, state: "none", ended: { ...ended, at: new Date().toISOString() } };
  await w.emit("link.changed");
  expect(m.text()).toContain(notice);
  expect(m.text()).toContain("Join code or address");
});

test("a new device can recheck sharing and choose tools without adding an account or sending a test", async () => {
  place.hash = "#/setup?link";
  const { w, m } = await mount({
    reply: ({ path }) => {
      if (path === "/link")
        return {
          status: 200,
          body: { state: "linked", name: "Kitchen", home: { name: "Desk" }, connection: "online" },
        };
      if (path === "/models") return { status: 200, body: { models: [{ id: "a", accounts: [WORK.id] }] } };
    },
  });
  expect(text(m.root)).toContain("On Desk, open Devices and select Kitchen");
  expect(text(m.root)).toContain("Accounts from home");
  expect(text(m.root)).toContain("Save group");
  expect(text(m.root)).toContain("Save access");
  expect(text(m.root)).not.toContain("Open Devices");
  expect(primaryOf(m.root).textContent).toBe("Check again");
  w.state.accounts = [{ ...WORK, source: "home" }];
  await press(primaryOf(m.root));
  expect(text(m.root)).toContain("Kitchen is linked to Desk");
  expect(primaryOf(m.root).textContent).toBe("Choose tools");
  await press(primaryOf(m.root));
  expect(atStep(m.root)).toBe("tools");
  await goRail(m.root, "done");
  expect(w.calls.filter((c) => c.method === "POST" && c.path !== "/setup/scan")).toEqual([]);
});

test("a linked computer can choose tools with its own account while waiting for sharing", async () => {
  const { w, m } = await mount({
    firstRun: false,
    picks: [CLAUDE_RUNS],
    reply: ({ path }) => {
      if (path === "/link")
        return {
          status: 200,
          body: { state: "linked", name: "Kitchen", home: { name: "Desk" }, connection: "online" },
        };
      if (path === "/models") return { status: 200, body: { models: [{ id: "a", accounts: [WORK.id] }] } };
    },
  });
  expect(primaryOf(m.root).textContent).toBe("Check again");
  w.state.accounts = [WORK];
  await press(primaryOf(m.root));
  expect(text(m.root)).toContain("No accounts from home.");
  expect(text(m.root)).toContain("An account on Kitchen is ready.");
  expect(text(m.root)).toContain("Save group");
  expect(primaryOf(m.root).textContent).toBe("Choose tools");
  await press(buttonIn(foot(m.root), "Check again"));
  await press(primaryOf(m.root));
  expect(atStep(m.root)).toBe("tools");
});

test("link setup needs a ready account with a chat model and counts only shared accounts as received", async () => {
  place.hash = "#/setup?link";
  const chat = { id: "a", accounts: [WORK.id, HOME.id] };
  const shared = { ...HOME, source: "home" } satisfies Account;
  let models: object[] | undefined = [chat];
  const { w, m } = await mount({
    accounts: [WORK, shared],
    reply: ({ path }) => {
      if (path === "/link")
        return { status: 200, body: { state: "linked", name: "Kitchen", connection: "online" } };
      if (path === "/models") return models ? { status: 200, body: { models } } : { status: 503 };
    },
  });
  expect(text(m.root)).toContain("One account from home.");
  w.state.accounts = [WORK, { ...shared, disabled: true }];
  await w.emit("account.changed");
  expect(text(m.root)).toContain("No shared account is ready");
  expect(primaryOf(m.root).textContent).toBe("Choose tools");
  for (models of [
    undefined,
    [],
    [{ id: "old" }],
    [{ ...chat, chat: false }],
    [{ id: "a", accounts: [HOME.id] }],
  ]) {
    await w.emit("account.changed");
    expect(primaryOf(m.root).textContent).toBe("Check again");
    expect(text(m.root)).not.toContain("An account on Kitchen is ready.");
  }
  models = [chat];
  w.state.accounts = [{ ...WORK, quota_only: true }];
  await press(primaryOf(m.root));
  expect(primaryOf(m.root).textContent).toBe("Check again");
});

test("a failed refresh, unavailable account or offline home cannot keep the last success on screen", async () => {
  place.hash = "#/setup?link";
  const link: { connection?: string } = { connection: "online" };
  let failed = "";
  const w = world({
    accounts: [{ ...WORK, source: "home" }],
    reply: ({ path }) => {
      if (path === failed) return { status: 503 };
      if (path === "/link")
        return { status: 200, body: { state: "linked", name: "Kitchen", home: { name: "Desk" }, ...link } };
      if (path === "/models") return { status: 200, body: { models: [{ id: "a", accounts: [WORK.id] }] } };
    },
  });
  const m = await w.mount(
    <PrivacyContext.Provider value={privacyMasks(true)}>{page()}</PrivacyContext.Provider>,
  );
  expect(primaryOf(m.root).textContent).toBe("Choose tools");
  expect(text(m.root)).not.toMatch(/Kitchen|Desk|Work/);
  for (const path of ["/accounts", "/models", "/status", "/link"]) {
    failed = path;
    await w.emit(path === "/link" ? "link.changed" : "account.changed");
    expect(primaryOf(m.root).textContent).toBe("Check again");
    expect(text(m.root)).not.toContain("Save access");
    failed = "";
    await press(primaryOf(m.root));
    expect(primaryOf(m.root).textContent).toBe("Choose tools");
  }
  for (const connection of ["offline", undefined]) {
    link.connection = connection;
    await w.emit("link.changed");
    expect(primaryOf(m.root).textContent).toBe("Check again");
    expect(text(m.root)).not.toContain("Save access");
  }
  link.connection = "online";
  w.state.accounts = [{ ...WORK, source: "home", quota_only: true }];
  await press(primaryOf(m.root));
  expect(primaryOf(m.root).textContent).toBe("Check again");
  expect(text(m.root)).not.toContain("Save access");
  await press(buttonIn(m.root, "Add an account"));
  expect(kindIds(m.root)).toContain("claude");
});

test("an account that stops working while setup is open no longer counts as ready", async () => {
  const { w, m } = await mount(READY);
  await checkTools(m.root);
  expect(heading(m.root).textContent).toBe("pluxy is working");
  w.state.accounts = [{ ...WORK, state: "reauth_required" }];
  await w.emit("account.changed");
  expect(heading(m.root).textContent).toBe("Almost there");
});

test("an account that only shows its quota is not taken for one that serves", async () => {
  const { m } = await mount({ ...READY, accounts: [{ ...WORK, quota_only: true }] });
  expect(atStep(m.root)).toBe("accounts");
  expect(must(withPart(m.root, "setup-pool")[0]).textContent).toBe("WorkQuota only");
  expect(footLabels(m.root)).toEqual(["Skip for now"]);
  await goRail(m.root, "done");
  expect(heading(m.root).textContent).toBe("Almost there");
});

test("a key beside a signed-out subscription counts as working only when core sends requests to it", async () => {
  const out: Account = { ...WORK, kind: "oauth", state: "reauth_required" };
  const beside = (models: { accounts: string[] }[]) =>
    mount({
      ...READY,
      accounts: [out, KEY],
      reply: (c) => (c.path === "/models" ? { status: 200, body: { models } } : undefined),
    });
  const aside = await beside([]);
  expect(atStep(aside.m.root)).toBe("accounts");
  expect(footLabels(aside.m.root)).toEqual(["Skip for now"]);
  expect(text(aside.m.root)).toContain("Paid keyKept aside");
  await goRail(aside.m.root, "tools");
  expect(text(aside.m.root)).toContain("Tools need a working AI account to send messages.");
  await goRail(aside.m.root, "done");
  expect(heading(aside.m.root).textContent).toBe("Almost there");
  expect(text(aside.m.root)).toContain("Add an AI account, so pluxy has something to answer with.");
  restoreDom();
  const used = await beside([{ accounts: [KEY.id] }]);
  await checkTools(used.m.root);
  expect(heading(used.m.root).textContent).toBe("pluxy is working");
  await goRail(used.m.root, "accounts");
  expect(text(used.m.root)).toContain("Paid keyReady");
  expect(text(used.m.root)).not.toContain("Kept aside");
  expect(text(used.m.root)).not.toContain("Claude requests use your");
});

test("an account of an extension that setup does not offer is still shown, with a way to Extensions", async () => {
  const other = account("acc_00000009", { label: "Lent", extension: "acme/ai", source: "home" });
  const { m } = await mount({
    accounts: [other],
    reply: (c) => (c.path === "/status" ? { status: 200, body: { extensions: [] } } : undefined),
  });
  const row = must(rows(m.root, "setup-provider").find((r) => r.textContent.includes("Lent")));
  expect(row.textContent).toContain("Provider stopped");
  expect(attribute(linkIn(row, "Open Extensions"), "href")).toBe("#/extensions");
});

test("a refused install request says why and stays", async () => {
  const { m } = await mount({
    picks: [CLAUDE_PICK],
    reply: (c) =>
      c.path === "/setup/apply"
        ? { status: 500, error: { code: "internal", message: "disk full." } }
        : undefined,
  });
  await press(buttonIn(kindRow(m.root, "claude"), "Add"));
  expect(atStep(m.root)).toBe("accounts");
  expect(text(m.root)).toContain("Could not install Claude: disk full.");
});

const SHA = "ab".repeat(32);

const GATE: Gate = {
  id: "pluxy/claude",
  version: "1.0.0",
  title: "Claude",
  summary: "Talks to Claude.",
  kinds: ["provider"],
  permissions: ["network.outbound"],
  sha256: SHA,
  source: { kind: "registry", registry: "community", id: "pluxy/claude" },
  tier: "unverified",
  notice: "It runs as you.",
};

const mountUnverified = async (gate: Gate = GATE, then?: (c: { body?: unknown }) => unknown) => {
  const mounted = await mount({
    picks: [CLAUDE_PICK],
    reply: (c) => {
      if (c.path !== "/setup/apply") return undefined;
      const consents = (c.body as { consents?: unknown }).consents;
      if (consents === undefined)
        return { status: 200, body: { results: [{ id: "pluxy/claude", status: "unverified", gate }] } };
      return then?.(c) as never;
    },
  });
  await press(buttonIn(kindRow(mounted.m.root, "claude"), "Add"));
  return mounted;
};

const dialogOf = (root: Parameters<typeof screen>[0]) => withPart(root, "dialog")[0];

test("a kind pluxy cannot verify offers Install anyway, which opens the consent dialog with core's facts and installs nothing yet", async () => {
  const { w, m } = await mountUnverified();
  expect(atStep(m.root)).toBe("accounts");
  expect(kindRow(m.root, "claude").textContent).toContain("pluxy cannot check who made Claude.");
  expect(dialogOf(m.root)).toBeUndefined();
  await press(buttonIn(kindRow(m.root, "claude"), "Install anyway"));
  const shown = must(dialogOf(m.root), "consent dialog").textContent;
  expect(shown).toContain("Install Claude?");
  expect(shown).toContain("version 1.0.0");
  expect(shown).toContain("Talks to Claude.");
  expect(shown).toContain("If you go ahead, it:");
  expect(shown).toContain("by pluxy");
  expect(w.sent("POST", "/setup/apply").map((c) => c.body)).toEqual([{ picks: ["pluxy/claude"] }]);
});

test("confirming the dialog sends the consent bound to the gate's digest and version, with no allow_unverified, and goes on", async () => {
  const { w, m } = await mountUnverified();
  await press(buttonIn(kindRow(m.root, "claude"), "Install anyway"));
  await press(buttonIn(must(dialogOf(m.root), "consent dialog"), "Install anyway"));
  expect(w.sent("POST", "/setup/apply").map((c) => c.body)).toEqual([
    { picks: ["pluxy/claude"] },
    { picks: ["pluxy/claude"], consents: [{ id: "pluxy/claude", version: "1.0.0", expect_sha256: SHA }] },
  ]);
  expect(dialogOf(m.root)).toBeUndefined();
  expect(withPart(kindRow(m.root, "claude"), "method")).toHaveLength(1);
});

test("Cancel closes the consent dialog and installs nothing", async () => {
  const { w, m } = await mountUnverified();
  await press(buttonIn(kindRow(m.root, "claude"), "Install anyway"));
  await press(buttonIn(must(dialogOf(m.root), "consent dialog"), "Cancel"));
  expect(dialogOf(m.root)).toBeUndefined();
  expect(w.sent("POST", "/setup/apply").map((c) => c.body)).toEqual([{ picks: ["pluxy/claude"] }]);
  expect(hasButton(kindRow(m.root, "claude"), "Install anyway")).toBe(true);
});

test("a package that changed since its gate stays in the dialog with core's message and is not installed", async () => {
  const changed =
    "registry community now offers pluxy/claude 1.0.0 with other files than the ones you were shown. Nothing was installed; look at it again before installing";
  const { m } = await mountUnverified(GATE, () => ({
    status: 200,
    body: { results: [{ id: "pluxy/claude", status: "error", error: changed }] },
  }));
  await press(buttonIn(kindRow(m.root, "claude"), "Install anyway"));
  await press(buttonIn(must(dialogOf(m.root), "consent dialog"), "Install anyway"));
  expect(must(dialogOf(m.root), "dialog still open").textContent).toContain(changed);
  await press(buttonIn(must(dialogOf(m.root), "consent dialog"), "Cancel"));
  expect(hasButton(kindRow(m.root, "claude"), "Install anyway")).toBe(false);
  expect(hasButton(kindRow(m.root, "claude"), "Try again")).toBe(true);
  expect(kindRow(m.root, "claude").textContent).toContain(
    "Could not install Claude: registry community now offers",
  );
});

test("a gate with no digest shows its facts and points to Extensions, with nothing to confirm", async () => {
  const { w, m } = await mountUnverified({ ...GATE, sha256: undefined });
  await press(buttonIn(kindRow(m.root, "claude"), "Install anyway"));
  const open = must(dialogOf(m.root), "consent dialog");
  expect(open.textContent).toContain("version 1.0.0");
  expect(open.textContent).toContain("Install it from the Extensions page.");
  expect(hasButton(open, "Install anyway")).toBe(false);
  await press(buttonIn(open, "Close"));
  expect(dialogOf(m.root)).toBeUndefined();
  expect(w.sent("POST", "/setup/apply")).toHaveLength(1);
});

test("a pluxy that offers no kind of account says so and links to Extensions", async () => {
  const { m } = await mount({ picks: [] });
  expect(text(m.root)).toContain("This copy of pluxy has no kinds of AI account to offer.");
  expect(attribute(linkIn(screen(m.root), "Open Extensions"), "href")).toBe("#/extensions");
  expect(footLabels(m.root)).toEqual(["Skip for now"]);
});

test("one running kind and no account opens its sign-in at once; two kinds open nothing", async () => {
  const one = await mount({ picks: [CLAUDE_RUNS] });
  expect(atStep(one.m.root)).toBe("accounts");
  const claude = must(rows(one.m.root, "setup-provider")[0]);
  expect(attribute(claude, "data-open")).toBeDefined();
  expect(withPart(claude, "method").length).toBeGreaterThan(0);
  expect(hasButton(claude, "Close")).toBe(true);
  restoreDom();
  const two = await mount({ picks: [CLAUDE_RUNS, { ...CODEX_PICK, installed: true }] });
  expect(rows(two.m.root, "setup-provider").map((p) => attribute(p, "data-open"))).toEqual([
    undefined,
    undefined,
  ]);
  expect(buttonIn(must(rows(two.m.root, "setup-provider")[0]), "Add")).toBeDefined();
});

test("a sign-in pluxy found for a kind with no account is named, in the remote words on another computer", async () => {
  const signIns = [
    { provider: "pluxy/claude", from: "~/.claude", label: "Claude Code is signed in on this computer" },
  ];
  const here = await mount({ picks: [CLAUDE_RUNS, { ...CODEX_PICK, installed: true }], signIns });
  const claude = must(rows(here.m.root, "setup-provider")[0]);
  expect(claude.textContent).toContain(
    "Claude Code is signed in on this computer: sign in with the same account.",
  );
  expect(must(rows(here.m.root, "setup-provider")[1]).textContent).not.toContain(
    "sign in with the same account",
  );
  restoreDom();
  const there = await mount({
    picks: [CLAUDE_RUNS, { ...CODEX_PICK, installed: true }],
    signIns,
    address: THERE,
  });
  expect(must(rows(there.m.root, "setup-provider")[0]).textContent).toContain(
    "Claude Code is signed in on the computer pluxy runs on: sign in with the same account.",
  );
});

test("one account says Add another pools them; two serving say they are pooled, with a bar segment each", async () => {
  const one = await mount({ picks: [CLAUDE_RUNS], accounts: [WORK], skipped: ["accounts"] });
  await goRail(one.m.root, "accounts");
  const claude = must(rows(one.m.root, "setup-provider")[0]);
  expect(withPart(claude, "setup-pool")).toHaveLength(1);
  expect(withPart(claude, "setup-pool")[0]?.textContent).toContain("Work");
  expect(claude.textContent).toContain("1 account");
  expect(claude.textContent).toContain(
    "If you add another Claude account, pluxy can switch to it when one reaches its limit.",
  );
  expect(withPart(claude, "setup-pooled")).toHaveLength(0);
  expect(hasButton(claude, "Add another")).toBe(true);
  restoreDom();
  const two = await mount({ picks: [CLAUDE_RUNS], accounts: [WORK, HOME], skipped: ["accounts"] });
  await goRail(two.m.root, "accounts");
  const pool = must(withPart(two.m.root, "setup-pool")[0]);
  expect(attribute(pool, "data-count")).toBe("2");
  expect(all(pool, "li").map((li) => attribute(li, "data-group"))).toEqual(["serving", "serving"]);
  const pooled = must(withPart(two.m.root, "setup-pooled")[0]);
  expect(pooled.textContent).toBe(
    "Pooled: pluxy shares Claude requests between Work and Home, and moves on when one runs out.",
  );
  expect(must(rows(two.m.root, "setup-provider")[0]).textContent).toContain("2 accounts, pooled");
});

test("an account that cannot take requests is a segment but not in the pooled line", async () => {
  const off = account("acc_00000002", { label: "Home", disabled: true });
  const { m } = await mount({ picks: [CLAUDE_RUNS], accounts: [WORK, off], skipped: ["accounts"] });
  await goRail(m.root, "accounts");
  const pool = must(withPart(m.root, "setup-pool")[0]);
  expect(all(pool, "li").map((li) => attribute(li, "data-group"))).toEqual(["serving", "off"]);
  expect(withPart(m.root, "setup-pooled")).toHaveLength(0);
});

test("a second pool of API keys is shown kept aside from the subscriptions", async () => {
  const { m } = await mount({
    picks: [CLAUDE_RUNS],
    accounts: [{ ...WORK, kind: "oauth" }, KEY],
    pools: [
      { provider: "pluxy/claude", kind: "oauth", accounts: [WORK.id] },
      { provider: "pluxy/claude", kind: "api_key", accounts: [KEY.id] },
    ],
    skipped: ["accounts"],
  });
  await goRail(m.root, "accounts");
  const claude = must(rows(m.root, "setup-provider")[0]);
  expect(withPart(claude, "setup-pool")).toHaveLength(2);
  expect(claude.textContent).toContain("API key, paid per use");
  expect(claude.textContent).toContain("1 account · 1 kept aside");
  expect(withPart(claude, "setup-pool").map((p) => all(p, "li")[0]?.textContent)).toEqual([
    "WorkReady",
    "Paid keyKept aside",
  ]);
  expect(claude.textContent).toContain(
    "Claude requests use your subscriptions. A fallback in Accounts › Order & fallbacks can use this when they run out.",
  );
  expect(withPart(claude, "setup-pooled")).toHaveLength(0);
});

test("Choose tools waits while a sign-in form is open and comes back once it is closed", async () => {
  const { m } = await mount({ picks: [CLAUDE_RUNS], accounts: [WORK], skipped: ["accounts"] });
  await goRail(m.root, "accounts");
  expect(footLabels(m.root)).toEqual(["Choose tools"]);
  await press(buttonIn(screen(m.root), "Add another"));
  expect(withPart(m.root, "setup-foot")).toHaveLength(0);
  expect(withPart(m.root, "method").length).toBeGreaterThan(0);
  await press(buttonIn(screen(m.root), "Close"));
  expect(footLabels(m.root)).toEqual(["Choose tools"]);
});

test("an added account asks nothing more: Choose tools has the focus, and Add another opens the ways again", async () => {
  const { m } = await mount({ picks: [CLAUDE_RUNS] });
  expect(footLabels(m.root)).toEqual(["Skip for now"]);
  await press(buttonIn(must(withPart(m.root, "method")[0]), "Start"));
  expect(withPart(m.root, "setup-pool")).toHaveLength(1);
  expect(footLabels(m.root)).toEqual(["Choose tools"]);
  expect(m.document.activeElement).toBe(buttonIn(foot(m.root), "Choose tools"));
  const claude = kindRow(m.root, "claude");
  expect(withPart(claude, "account-added")).toHaveLength(1);
  expect(hasButton(claude, "Save name")).toBe(false);
  expect(hasButton(claude, "Close")).toBe(false);
  await press(buttonIn(claude, "Add another"));
  expect(withPart(claude, "account-added")).toHaveLength(0);
  expect(withPart(claude, "method").length).toBeGreaterThan(0);
  expect(withPart(m.root, "setup-foot")).toHaveLength(0);
  await press(buttonIn(claude, "Close"));
  await press(buttonIn(foot(m.root), "Choose tools"));
  expect(attribute(screen(m.root), "data-step")).toBe("tools");
});

test("Accounts can be skipped until one account can take requests", async () => {
  const { m } = await mount({ picks: [CLAUDE_RUNS, { ...CODEX_PICK, installed: true }] });
  expect(footLabels(m.root)).toEqual(["Skip for now"]);
});

test("Tools lists only the installed tools and Connect asks core to connect one", async () => {
  const { w, m } = await mount({
    accounts: [WORK],
    picks: [CLAUDE_RUNS],
    clients: [
      client("claude-code", "Claude Code", { can_connect: true }),
      client("opencode", "OpenCode", { installed: false }),
    ],
    skipped: ["tools"],
  });
  await goRail(m.root, "tools");
  expect(rows(m.root, "tool-row")).toHaveLength(1);
  expect(footLabels(m.root)).toEqual(["Back", "Skip for now"]);
  const row = must(rows(m.root, "tool-row")[0]);
  expect(row.textContent).toContain("Not connected");
  expect(row.textContent).not.toContain("~/.claude/settings.json");
  expect(all(row, "a")).toHaveLength(0);
  await press(buttonIn(row, "Connect"));
  expect(w.sent("POST", "/setup/clients/claude-code/connect")).toHaveLength(1);
  expect(must(rows(m.root, "tool-row")[0]).textContent).toContain("Connected");
  expect(rows(m.root, "tool-note")).toHaveLength(0);
  expect(text(m.root)).toContain("A test message can use your account’s allowance or cost money.");
  expect(footLabels(m.root)).toEqual(["Back", "Check connection"]);
});

for (const outcome of ["connected", "refused", "partial"]) {
  test(`Setup waits for Connect before offering recovery controls (${outcome})`, async () => {
    const pending = Promise.withResolvers<{
      status: number;
      body?: object;
      error?: { code: string; message: string };
    }>();
    const fresh = Promise.withResolvers<{ status: number; body: object }>();
    let waiting = false;
    const claude = client("claude-code", "Claude Code", { can_connect: true });
    const codex = client("codex", "Codex", { can_connect: true });
    const { w, m } = await mount({
      ...READY,
      clients: [claude, codex],
      reply: ({ path }) => {
        if (path.endsWith("/connect")) return pending.promise;
        if (waiting && path === "/setup") return fresh.promise;
      },
    });
    await goRail(m.root, "tools");
    const row = () => must(rows(m.root, "tool-row")[0]);
    await press(buttonIn(row(), "Connect"));
    // Making the tool key changes config before the add-on writes the tool's settings.
    w.state.setup.found.clients = [{ ...claude, connected_by_pluxy: true }, codex];
    await w.emit("config.changed");
    expect(row().textContent).not.toContain("Connect again");
    expect(row().textContent).not.toContain("Disconnect");
    expect(row().textContent).toContain("Connecting");
    expect(row().textContent).not.toContain("Not connected");
    expect(buttonIn(screen(m.root), "Connect all 2").disabled).toBe(true);
    const success = outcome === "connected";
    const now = success
      ? { ...claude, state: CONNECTED.state, connected_by_pluxy: true }
      : outcome === "partial"
        ? { ...claude, connected_by_pluxy: true, settings_left: true }
        : claude;
    w.state.setup.found.clients = [now, codex];
    waiting = true;
    await act(async () =>
      pending.resolve(
        success
          ? { status: 200, body: { client: now, files: [] } }
          : { status: 422, error: { code: "refused", message: "Could not write settings." } },
      ),
    );
    await flush();
    expect(row().textContent).toContain("Connecting");
    expect(row().textContent).not.toContain("Could not write settings.");
    expect(hasButton(row(), "Connect again")).toBe(false);
    expect(hasButton(row(), "Disconnect")).toBe(false);
    await act(async () => fresh.resolve({ status: 200, body: w.state.setup }));
    await flush();
    if (success) {
      expect(row().textContent).toContain("Connected");
      expect(hasButton(row(), "Disconnect")).toBe(true);
      expect(hasButton(row(), "Connect again")).toBe(false);
    } else {
      expect(row().textContent).toContain("Could not write settings.");
      expect(hasButton(row(), outcome === "partial" ? "Connect again" : "Connect")).toBe(true);
      expect(hasButton(row(), "Remove pluxy's settings")).toBe(outcome === "partial");
    }
  });
}

test("Tools says what connecting changes and that Disconnect puts it back, only where pluxy can connect a tool", async () => {
  const says = "Disconnect restores its previous settings.";
  const init = { accounts: [WORK], picks: [CLAUDE_RUNS], skipped: ["tools"] };
  const { m } = await mount({
    ...init,
    clients: [client("claude-code", "Claude Code", { can_connect: true })],
  });
  await goRail(m.root, "tools");
  expect(text(m.root)).toContain(says);
  await press(buttonIn(must(rows(m.root, "tool-row")[0]), "Connect"));
  expect(hasButton(screen(m.root), "Disconnect")).toBe(true);
  expect(text(m.root)).toContain(says);
  for (const clients of [[], [client("claude-code", "Claude Code")], [CONNECTED]]) {
    restoreDom();
    const none = await mount({ ...init, clients });
    await goRail(none.m.root, "tools");
    expect(text(none.m.root)).not.toContain("Disconnect restores");
  }
  restoreDom();
  const host = await mount(
    { ...init, clients: [client("claude-code", "Claude Code")] },
    { toolConnectable: () => true, toolAction: (c) => <a href={`#/${c.id}`}>Connect</a> },
  );
  await goRail(host.m.root, "tools");
  expect(text(host.m.root)).toContain(says);
});

test("Tools asks about agent tools once for every tool, and sends the choice with each connection", async () => {
  const { w, m } = await mount({
    accounts: [WORK],
    picks: [CLAUDE_RUNS],
    clients: [
      client("claude-code", "Claude Code", { can_connect: true, agent_tools: "off" }),
      client("codex", "Codex", { can_connect: true, agent_tools: "off" }),
    ],
    skipped: ["tools"],
  });
  await goRail(m.root, "tools");
  expect(rows(m.root, "tool-row").map((r) => attribute(r, "data-open"))).toEqual([undefined, undefined]);
  const lines = withPart(screen(m.root), "tool-agent");
  expect(lines).toHaveLength(1);
  const ticked = must(all(must(lines[0]), "input")[0]);
  expect(ticked.checked).toBe(true);
  ticked.checked = false;
  ticked.dispatchEvent(new Event("change"));
  await flush();
  await press(buttonIn(screen(m.root), "Connect all 2"));
  for (const id of ["claude-code", "codex"])
    expect(w.sent("POST", `/setup/clients/${id}/connect`)[0]?.body).toMatchObject({ agent_tools: false });
  expect(withPart(screen(m.root), "tool-agent")).toHaveLength(0);
});

test("a tool core cannot connect points to its page on Tools, and the host's toolAction replaces the Connect button", async () => {
  const init = { accounts: [WORK], picks: [CLAUDE_RUNS], skipped: ["tools"] };
  const by = await mount({ ...init, clients: [client("claude-code", "Claude Code")] });
  await goRail(by.m.root, "tools");
  expect(attribute(linkIn(screen(by.m.root), "Set up on Tools"), "href")).toBe("#/tools/claude-code");
  expect(attribute(linkIn(screen(by.m.root), "Set up another tool by hand"), "href")).toBe("#/tools/other");
  restoreDom();
  const host = await mount(
    { ...init, clients: [client("claude-code", "Claude Code", { can_connect: true })] },
    { toolAction: (c) => <a href={`#/${c.id}`}>Open {c.name}</a> },
  );
  await goRail(host.m.root, "tools");
  expect(attribute(linkIn(screen(host.m.root), "Open Claude Code"), "href")).toBe("#/claude-code");
  expect(hasButton(screen(host.m.root), "Connect")).toBe(false);
});

test("the host's own tools are listed with the installed ones", async () => {
  const extra = client("hermes", "Hermes Agent", { state: "configured" });
  const { m } = await mount(
    { accounts: [WORK], picks: [CLAUDE_RUNS], skipped: ["tools"] },
    { extraTools: [extra] },
  );
  await goRail(m.root, "tools");
  expect(text(m.root)).toContain("Hermes Agent");
  expect(rows(m.root, "tool-row")).toHaveLength(2);
  expect(footLabels(m.root)).toEqual(["Back", "Check connection"]);
});

test("Tools shows the host's notes above and below the tools, and its links to set up tools on this computer", async () => {
  const seen: string[][] = [];
  const { m } = await mount(
    {
      accounts: [WORK],
      picks: [CLAUDE_RUNS],
      clients: [client("claude-code", "Claude Code"), client("opencode", "OpenCode", { installed: false })],
      skipped: ["tools"],
    },
    {
      notes: (clients) => {
        seen.push(clients.map((c) => c.id));
        return { above: <p>Safe mode is on</p>, below: <p>No launcher found</p> };
      },
      localPages: [
        { name: "Hermes Agent", page: "hermes" },
        { name: "Grok Build", page: "grok" },
      ],
    },
  );
  await goRail(m.root, "tools");
  expect(seen.at(-1)).toEqual(["claude-code", "opencode"]);
  expect(text(m.root)).toContain("Safe mode is on");
  expect(text(m.root)).toContain("No launcher found");
  expect(text(m.root)).toContain("Set up a tool on this computer:");
  expect(attribute(linkIn(screen(m.root), "Hermes Agent"), "href")).toBe("#/hermes");
  expect(attribute(linkIn(screen(m.root), "Grok Build"), "href")).toBe("#/grok");
  restoreDom();
  const plain = await mount({ accounts: [WORK], picks: [CLAUDE_RUNS], skipped: ["tools"] });
  await goRail(plain.m.root, "tools");
  expect(text(plain.m.root)).not.toContain("Set up a tool on this computer:");
});

test("Tools warns when no account can take requests and sends the person back to Accounts", async () => {
  const none = await mount({
    picks: [CLAUDE_RUNS],
    skipped: ["accounts", "tools"],
    clients: [
      client("claude-code", "Claude Code", { can_connect: true }),
      client("codex", "Codex", { can_connect: true }),
    ],
  });
  await goRail(none.m.root, "tools");
  expect(text(none.m.root)).toContain("Tools need a working AI account to send messages.");
  const [claude, codex] = rows(none.m.root, "tool-row");
  expect(hasButton(must(claude), "Connect")).toBe(false);
  expect(hasButton(must(codex), "Connect")).toBe(true);
  await press(buttonIn(screen(none.m.root), "Add an account"));
  expect(atStep(none.m.root)).toBe("accounts");
  restoreDom();
  const some = await mount({ picks: [CLAUDE_RUNS], accounts: [WORK], skipped: ["tools"] });
  await goRail(some.m.root, "tools");
  expect(text(some.m.root)).not.toContain("Tools need a working AI account to send messages.");
});

test("Tools with nothing installed says so, in the remote words on another computer", async () => {
  const here = await mount({ accounts: [WORK], picks: [CLAUDE_RUNS], clients: [], skipped: ["tools"] });
  await goRail(here.m.root, "tools");
  expect(text(here.m.root)).toContain("No coding tools found on this computer.");
  restoreDom();
  const there = await mount({
    accounts: [WORK],
    picks: [CLAUDE_RUNS],
    clients: [],
    skipped: ["tools"],
    address: THERE,
  });
  await goRail(there.m.root, "tools");
  expect(text(there.m.root)).toContain("No coding tools found on the computer pluxy runs on.");
});

const proofs = (root: Parameters<typeof screen>[0]) => rows(root, "setup-proof");
const states = (root: Parameters<typeof screen>[0]) => proofs(root).map((r) => attribute(r, "data-state"));
const SUBSCRIPTION = account("acc_00000001", { label: "Work", kind: "oauth" });
const KEYED = { ...CONNECTED, key_id: "key-1", model: "model-a" };

const finished = (more: object = {}) => ({
  seq: 5,
  id: "req-5",
  timestamp: "2026-11-20T10:01:00Z",
  model: "model-a",
  failed: false,
  latency_ms: 900,
  key_id: "key-1",
  account: "acc_00000001",
  provider: "pluxy/claude",
  tokens: {},
  ...more,
});

test("Tools with several to connect connects them all with one button, and says which one failed", async () => {
  const two = [
    client("claude-code", "Claude Code", { can_connect: true }),
    client("codex", "Codex", { can_connect: true }),
  ];
  const { w, m } = await mount({
    accounts: [WORK],
    picks: [CLAUDE_RUNS],
    clients: two,
    skipped: ["tools"],
    reply: (c) =>
      c.path === "/setup/clients/codex/connect"
        ? { status: 409, error: { code: "conflict", message: "its file is a link" } }
        : undefined,
  });
  await goRail(m.root, "tools");
  await press(buttonIn(screen(m.root), "Connect all 2"));
  expect(w.sent("POST", "/setup/clients/claude-code/connect")).toHaveLength(1);
  expect(w.sent("POST", "/setup/clients/codex/connect")).toHaveLength(1);
  const [claude, codex] = rows(m.root, "tool-row");
  expect(must(claude).textContent).toContain("Connected");
  expect(must(codex).textContent).toContain("Could not connect Codex. its file is a link");
  expect(must(rows(m.root, "setup-connect-all")[0]).textContent).toContain("1 connected.");
  expect(hasButton(screen(m.root), "Connect all 1")).toBe(false);
  expect(footLabels(m.root)).toEqual(["Back", "Check connection"]);
});

const checkTools = async (root: Parameters<typeof screen>[0]) => {
  await goRail(root, "tools");
  await press(buttonIn(foot(root), "Check connection"));
};

test("opening Done, travelling through history and finishing never test a tool", async () => {
  const { w, m } = await mount(READY);
  expect(atStep(m.root)).toBe("done");
  await goRail(m.root, "tools");
  await travel(-1);
  expect(atStep(m.root)).toBe("done");
  expect(text(m.root)).toContain("cost money");
  await press(buttonIn(foot(m.root), "Go to Overview"));
  expect(w.calls.filter((c) => c.path.endsWith("/test"))).toEqual([]);
});

test("Check connection sends one request as each connected tool and says who answered", async () => {
  const { w, m } = await mount({
    ...READY,
    clients: [CONNECTED, client("codex", "Codex", { state: "configured" })],
  });
  expect(w.calls.filter((c) => c.path.endsWith("/test"))).toEqual([]);
  await goRail(m.root, "tools");
  expect(text(m.root)).toContain("one test per connected tool");
  await press(buttonIn(foot(m.root), "Check connection"));
  expect(atStep(m.root)).toBe("done");
  expect(w.sent("POST", "/setup/clients/claude-code/test")).toHaveLength(1);
  expect(w.sent("POST", "/setup/clients/codex/test")).toHaveLength(1);
  expect(heading(m.root).textContent).toBe("pluxy is working");
  expect(states(m.root)).toEqual(["passed", "passed"]);
  expect(must(proofs(m.root)[0]).textContent).toContain("pluxy tested the settings for Claude Code.");
  expect(must(proofs(m.root)[0]).textContent).toContain("Work answered in 420 ms, using model-a.");
  expect(attribute(linkIn(must(proofs(m.root)[0]), "See the request"), "href")).toContain("req-test");
  await goRail(m.root, "tools");
  await goRail(m.root, "done");
  expect(w.sent("POST", "/setup/clients/claude-code/test")).toHaveLength(1);
});

test("Check connection checks again after a pass or failure, with the new request link", async () => {
  let attempt = 0;
  const { w, m } = await mount({
    ...READY,
    reply: (c) => {
      if (!c.path.endsWith("/test")) return;
      attempt++;
      if (attempt === 2)
        return { status: 422, error: { code: "unserved", message: "No account serves model-a" } };
      return {
        status: 200,
        body: { result: { ok: true, model: "model-a", latency_ms: 5, request_id: `check-${attempt}` } },
      };
    },
  });
  await checkTools(m.root);
  const trace = () => attribute(linkIn(must(proofs(m.root)[0]), "See the request"), "href");
  expect(trace()).toContain("check-1");
  await press(buttonIn(foot(m.root), "Back"));
  await press(buttonIn(foot(m.root), "Check connection"));
  expect(states(m.root)).toEqual(["failed"]);
  expect(text(m.root)).toContain("No account serves model-a");
  expect(text(m.root)).not.toContain("See the request");
  await checkTools(m.root);
  expect(states(m.root)).toEqual(["passed"]);
  expect(trace()).toContain("check-3");
  expect(w.sent("POST", "/setup/clients/claude-code/test")).toHaveLength(3);
});

test("a tool can be checked again on its own without charging for the others", async () => {
  const { w, m } = await mount({
    ...READY,
    clients: [CONNECTED, client("codex", "Codex", { state: "configured" })],
  });
  await checkTools(m.root);
  expect(text(m.root)).toContain("cost money");
  await press(buttonIn(must(proofs(m.root)[1]), "Check again"));
  expect(w.sent("POST", "/setup/clients/claude-code/test")).toHaveLength(1);
  expect(w.sent("POST", "/setup/clients/codex/test")).toHaveLength(2);
  expect(states(m.root)).toEqual(["passed", "passed"]);
});

test("other models on the same key neither fail a waiting tool nor clear a failure", async () => {
  const { w, m } = await mount({ ...READY, clients: [KEYED] });
  expect(text(m.root)).toContain("Open Claude Code and send it a message using model-a.");
  await w.emit("request.finished", finished({ failed: true, model: "other" }));
  expect(states(m.root)).toEqual(["waiting"]);
  await w.emit("request.finished", finished({ id: "check", failed: true, status: 404 }));
  expect(states(m.root)).toEqual(["failed"]);
  await w.emit("request.finished", finished({ id: "other-pass", model: "other" }));
  expect(states(m.root)).toEqual(["failed"]);
  await w.emit("request.finished", finished({ id: "right-model" }));
  expect(states(m.root)).toEqual(["passed"]);
  expect(attribute(linkIn(must(proofs(m.root)[0]), "See the request"), "href")).toContain("right-model");
});

test("a failed request on the configured model replaces a previous success only for that tool", async () => {
  const { w, m } = await mount({
    ...READY,
    clients: [KEYED, client("codex", "Codex", { state: "configured", key_id: "key-2" })],
  });
  await checkTools(m.root);
  await w.emit("request.finished", finished({ failed: true, model: "other" }));
  expect(states(m.root)).toEqual(["passed", "passed"]);
  await w.emit("request.finished", finished({ id: "next", failed: true, status: 404, error: "No model" }));
  expect(states(m.root)).toEqual(["failed", "passed"]);
  expect(must(proofs(m.root)[0]).textContent).toContain("No model");
  await press(buttonIn(must(proofs(m.root)[0]), "Try again"));
  expect(states(m.root)).toEqual(["passed", "passed"]);
  expect(w.sent("POST", "/setup/clients/claude-code/test")).toHaveLength(2);
  expect(w.sent("POST", "/setup/clients/codex/test")).toHaveLength(1);
});

const OTHER = client("codex", "Codex", { state: "configured", key_id: "key-2", model: "model-b" });

for (const changed of [
  { ...OTHER, key_id: "key-3" },
  { ...OTHER, model: "model-c" },
]) {
  test(`a queued tool checked with different saved settings (${changed.key_id}/${changed.model}) triggers a rescan without claiming success`, async () => {
    const pending = Promise.withResolvers<{ status: number; body: object }>();
    const rescanned = Promise.withResolvers<{ status: number; body: object }>();
    let changedOnDisk = false;
    const { w, m } = await mount({
      ...READY,
      clients: [KEYED, OTHER],
      reply: (c) => {
        if (c.path === "/setup/clients/claude-code/test") return pending.promise;
        if (changedOnDisk && c.path === "/setup/scan") return rescanned.promise;
      },
    });
    await checkTools(m.root);
    expect(states(m.root)).toEqual(["sending", "waiting"]);
    const scans = w.sent("POST", "/setup/scan").length;
    changedOnDisk = true;
    w.state.setup.found.clients = [KEYED, changed];
    await act(async () =>
      pending.resolve({
        status: 200,
        body: {
          result: {
            ok: true,
            tool: "claude-code",
            api: "messages",
            status: 200,
            key_id: "key-1",
            model: "model-a",
            served_model: "alias-target",
            latency_ms: 50,
            request_id: "alias-request",
          },
        },
      }),
    );
    await flush();
    expect(states(m.root)).toEqual(["passed", "waiting"]);
    expect(must(proofs(m.root)[0]).textContent).toContain("using alias-target");
    expect(must(proofs(m.root)[1]).textContent).not.toContain("See the request");
    expect(w.sent("POST", "/setup/scan")).toHaveLength(scans + 1);
    await act(async () => rescanned.resolve({ status: 200, body: w.state.setup }));
    await flush();
    expect(states(m.root)).toEqual(["passed", "waiting"]);
    expect(must(proofs(m.root)[1]).textContent).toContain(`using ${changed.model}`);
    expect(w.sent("POST", "/setup/clients/codex/test").map((c) => c.body)).toEqual([undefined]);
  });
}

test("returning to a pending check from Tools resumes the remaining tests once", async () => {
  const pending = Promise.withResolvers<{ status: number; body: object }>();
  const { w, m } = await mount({
    ...READY,
    clients: [KEYED, OTHER],
    reply: (c) => (c.path === "/setup/clients/claude-code/test" ? pending.promise : undefined),
  });
  await checkTools(m.root);
  await press(buttonIn(foot(m.root), "Back"));
  await press(buttonIn(foot(m.root), "Check connection"));
  expect(states(m.root)).toEqual(["sending", "waiting"]);
  await act(async () =>
    pending.resolve({ status: 200, body: { result: { ok: true, model: "model-a", latency_ms: 50 } } }),
  );
  await flush();
  expect(w.sent("POST", "/setup/clients/claude-code/test")).toHaveLength(1);
  expect(w.sent("POST", "/setup/clients/codex/test")).toHaveLength(1);
  expect(states(m.root)).toEqual(["passed", "passed"]);
});

test("returning through the rail does not continue a check or claim a missing result", async () => {
  const pending = Promise.withResolvers<{ status: number; body: object }>();
  const { w, m } = await mount({
    ...READY,
    clients: [KEYED, OTHER],
    reply: (c) => (c.path === "/setup/clients/claude-code/test" ? pending.promise : undefined),
  });
  await checkTools(m.root);
  await press(buttonIn(foot(m.root), "Back"));
  await goRail(m.root, "done");
  await act(async () =>
    pending.resolve({ status: 200, body: { result: { ok: true, model: "model-a", latency_ms: 50 } } }),
  );
  await flush();
  expect(w.sent("POST", "/setup/clients/codex/test")).toHaveLength(0);
  expect(states(m.root)).toEqual(["passed", "waiting"]);
  expect(heading(m.root).textContent).toBe("Try it now or finish setup");
});

test("a tool found by both core and desktop uses the core settings and sends one test per check", async () => {
  const hermes = client("hermes", "Hermes Agent", { state: "configured" });
  const { w, m } = await mount(
    { ...READY, clients: [{ ...hermes, key_id: "key-1", model: "model-a" }] },
    { extraTools: [hermes] },
  );
  await w.emit("request.finished", finished());
  expect(states(m.root)).toEqual(["passed"]);
  await checkTools(m.root);
  expect(w.sent("POST", "/setup/clients/hermes/test")).toHaveLength(1);
  await checkTools(m.root);
  expect(w.sent("POST", "/setup/clients/hermes/test")).toHaveLength(2);
});

test("an incoming message must identify one tool by key and starting model", async () => {
  const shared = { ...OTHER, key_id: KEYED.key_id };
  const { w, m } = await mount({ ...READY, clients: [KEYED, shared] });
  await w.emit("request.finished", finished({ model: "model-b" }));
  expect(states(m.root)).toEqual(["waiting", "passed"]);
  await w.emit("request.finished", finished({ id: "other", model: "model-a", failed: true }));
  expect(states(m.root)).toEqual(["failed", "passed"]);
});

test("resuming skips a completed tool and ignores a replacement found while away", async () => {
  const pending = Promise.withResolvers<{ status: number; body: object }>();
  const { w, m } = await mount({
    ...READY,
    clients: [KEYED, OTHER, client("hermes", "Hermes", { state: "configured" })],
    reply: (c) => (c.path === "/setup/clients/codex/test" ? pending.promise : undefined),
  });
  await checkTools(m.root);
  expect(states(m.root)).toEqual(["passed", "sending", "waiting"]);
  await press(buttonIn(foot(m.root), "Back"));
  w.state.setup.found.clients = [KEYED, OTHER, client("gemini", "Gemini", { state: "configured" })];
  fakeWindow().dispatch("focus");
  await flush();
  await press(buttonIn(foot(m.root), "Check connection"));
  await act(async () =>
    pending.resolve({ status: 200, body: { result: { ok: true, model: "model-b", latency_ms: 50 } } }),
  );
  await flush();
  expect(states(m.root)).toEqual(["passed", "passed", "waiting"]);
  expect(w.calls.filter((c) => c.path.endsWith("/test")).map((c) => c.path)).toEqual([
    "/setup/clients/claude-code/test",
    "/setup/clients/codex/test",
  ]);
});

test("when the same key and model identify two tools, a message proves neither", async () => {
  const shared = { ...OTHER, key_id: KEYED.key_id, model: KEYED.model };
  const { w, m } = await mount({ ...READY, clients: [KEYED, shared] });
  await w.emit("request.finished", finished());
  expect(states(m.root)).toEqual(["waiting", "waiting"]);
});

for (const replacement of [
  { ...KEYED, key_id: "key-2" },
  { ...KEYED, model: "model-b" },
]) {
  test(`a rescan discards the proof and request link after changing to ${replacement.key_id}/${replacement.model}`, async () => {
    const { w, m } = await mount({ ...READY, clients: [KEYED] });
    await checkTools(m.root);
    expect(states(m.root)).toEqual(["passed"]);
    expect(text(m.root)).toContain("See the request");
    w.state.setup.found.clients = [replacement];
    fakeWindow().dispatch("focus");
    await flush();
    expect(states(m.root)).toEqual(["waiting"]);
    expect(text(m.root)).not.toContain("See the request");
    expect(heading(m.root).textContent).toBe("Try it now or finish setup");
    expect(w.sent("POST", "/setup/clients/claude-code/test")).toHaveLength(1);
    await w.emit(
      "request.finished",
      finished({ id: "new-request", key_id: replacement.key_id, model: replacement.model }),
    );
    expect(attribute(linkIn(must(proofs(m.root)[0]), "See the request"), "href")).toContain("new-request");
  });
}

test("a rescan does not give a pending test's answer to a replacement configuration", async () => {
  const first = Promise.withResolvers<{ status: number; body: object }>();
  const { w, m } = await mount({
    ...READY,
    clients: [KEYED],
    reply: (c) => (c.path.endsWith("/test") ? first.promise : undefined),
  });
  await checkTools(m.root);
  expect(states(m.root)).toEqual(["sending"]);
  w.state.setup.found.clients = [{ ...KEYED, model: "model-b" }];
  fakeWindow().dispatch("focus");
  await flush();
  await act(async () =>
    first.resolve({
      status: 200,
      body: { result: { ok: true, model: "model-a", latency_ms: 5, request_id: "old" } },
    }),
  );
  await flush();
  expect(states(m.root)).toEqual(["waiting"]);
  expect(text(m.root)).not.toContain("See the request");
  expect(text(m.root)).toContain("using model-b");
});

test("an old response cannot replace a newer check after a tool is reconnected", async () => {
  const first = Promise.withResolvers<{ status: number; body: object }>();
  let attempts = 0;
  const { w, m } = await mount({
    ...READY,
    reply: (c) =>
      c.path === "/setup/clients/claude-code/test" && ++attempts === 1 ? first.promise : undefined,
  });
  await checkTools(m.root);
  const scan = async (tool: typeof CONNECTED) => {
    w.state.setup.found.clients = [tool];
    fakeWindow().dispatch("focus");
    await flush();
    await checkTools(m.root);
  };
  await scan(client("codex", "Codex", { state: "configured" }));
  await scan(KEYED);
  expect(attempts).toBe(2);
  expect(states(m.root)).toEqual(["passed"]);
  await act(async () =>
    first.resolve({ status: 200, body: { result: { ok: false, error: "old failure" } } }),
  );
  await flush();
  expect(states(m.root)).toEqual(["passed"]);
});

test("a rescan keeps the unchanged queued tool and skips new and reconfigured tools", async () => {
  const first = Promise.withResolvers<{ status: number; body: object }>();
  const third = client("hermes", "Hermes", { state: "configured", model: "model-a" });
  const { w, m } = await mount({
    ...READY,
    clients: [KEYED, OTHER, third],
    reply: (c) => (c.path === "/setup/clients/claude-code/test" ? first.promise : undefined),
  });
  await checkTools(m.root);
  w.state.setup.found.clients = [
    KEYED,
    OTHER,
    { ...third, model: "model-b" },
    client("gemini", "Gemini", { state: "configured" }),
  ];
  fakeWindow().dispatch("focus");
  await flush();
  expect(states(m.root)).toEqual(["sending", "waiting", "waiting", "waiting"]);
  await act(async () =>
    first.resolve({ status: 200, body: { result: { ok: true, model: "model-a", latency_ms: 5 } } }),
  );
  await flush();
  expect(w.calls.filter((c) => c.path.endsWith("/test")).map((c) => c.path)).toEqual([
    "/setup/clients/claude-code/test",
    "/setup/clients/codex/test",
  ]);
  expect(states(m.root)).toEqual(["passed", "passed", "waiting", "waiting"]);
});

test("a rescan during a check never tests disconnected or newly found tools", async () => {
  const first = Promise.withResolvers<{ status: number; body: object }>();
  const { w, m } = await mount({
    ...READY,
    clients: [CONNECTED, client("codex", "Codex", { state: "configured" })],
    reply: (c) => (c.path === "/setup/clients/claude-code/test" ? first.promise : undefined),
  });
  await checkTools(m.root);
  expect(w.sent("POST", "/setup/clients/claude-code/test")).toHaveLength(1);
  expect(w.sent("POST", "/setup/clients/codex/test")).toHaveLength(0);
  w.state.setup.found.clients = [CONNECTED, client("gemini", "Gemini", { state: "configured" })];
  fakeWindow().dispatch("focus");
  await flush();
  expect(text(m.root)).toContain("Gemini");
  await act(async () =>
    first.resolve({ status: 200, body: { result: { ok: true, model: "model-a", latency_ms: 5 } } }),
  );
  await flush();
  expect(w.calls.filter((c) => c.path.endsWith("/test")).map((c) => c.path)).toEqual([
    "/setup/clients/claude-code/test",
  ]);
  expect(states(m.root)).toEqual(["passed", "waiting"]);
});

test("Done says it is checking until the answer is there", async () => {
  let answer: (r: { status: number; body: object }) => void = () => {};
  const { m } = await mount({
    ...READY,
    reply: (c) =>
      c.path.endsWith("/test")
        ? new Promise((resolve) => {
            answer = resolve;
          })
        : undefined,
  });
  await checkTools(m.root);
  expect(heading(m.root).textContent).toBe("Checking that it works…");
  expect(states(m.root)).toEqual(["sending"]);
  await act(async () =>
    answer({ status: 200, body: { result: { ok: true, model: "model-a", latency_ms: 5 } } }),
  );
  await flush();
  expect(heading(m.root).textContent).toBe("pluxy is working");
});

test("a tool that gets no answer says why and what to do, and Try again asks once more", async () => {
  let ok = false;
  const { w, m } = await mount({
    ...READY,
    reply: (c) =>
      c.path.endsWith("/test") && !ok
        ? {
            status: 200,
            body: {
              result: { ok: false, model: "model-a", status: 429, latency_ms: 5, error: "limit reached." },
            },
          }
        : undefined,
  });
  await checkTools(m.root);
  expect(heading(m.root).textContent).toBe("Almost there");
  const line = must(proofs(m.root)[0]);
  expect(line.textContent).toContain("No answer for Claude Code. limit reached.");
  expect(line.textContent).toContain("Every account that serves model-a is busy or out of quota right now.");
  expect(attribute(linkIn(line, "Open Claude Code"), "href")).toBe("#/tools/claude-code");
  ok = true;
  await press(buttonIn(line, "Try again"));
  expect(w.sent("POST", "/setup/clients/claude-code/test")).toHaveLength(2);
  expect(heading(m.root).textContent).toBe("pluxy is working");
});

test("a Claude subscription gets no message on its own: the tool's own first request is the proof", async () => {
  const { w, m } = await mount({ ...READY, accounts: [SUBSCRIPTION], clients: [KEYED] });
  await checkTools(m.root);
  expect(w.sent("POST", "/setup/clients/claude-code/test")).toHaveLength(0);
  expect(heading(m.root).textContent).toBe("Try it now or finish setup");
  expect(states(m.root)).toEqual(["waiting"]);
  expect(text(m.root)).toContain("Open Claude Code and send it a message");
  await w.emit("request.finished", finished({ key_id: "key-other" }));
  expect(states(m.root)).toEqual(["waiting"]);
  await w.emit("request.finished", finished());
  expect(states(m.root)).toEqual(["passed"]);
  expect(text(m.root)).toContain(
    "Claude Code sent its first message. Work answered in 900 ms, using model-a.",
  );
  expect(heading(m.root).textContent).toBe("pluxy is working");
});

test("which tools wait for their own request follows the accounts that serve their model", () => {
  const key = { ...KEY };
  const models = (accounts: string[]) => [
    { id: "model-a", upstream: "model-a", extension: "pluxy/claude", accounts },
  ];
  expect(needsOwnRequest({ model: "model-a" }, [SUBSCRIPTION, key], models([SUBSCRIPTION.id]))).toBe(true);
  expect(needsOwnRequest({ model: "model-a" }, [SUBSCRIPTION, key], models([key.id]))).toBe(false);
  expect(needsOwnRequest({}, [SUBSCRIPTION, key], models([key.id]))).toBe(true);
  expect(needsOwnRequest({ model: "model-a" }, [key], undefined)).toBe(false);
});

test("a pending check ignores requests, and without a configured model a failure preserves an earlier success", () => {
  const e = finished() as never;
  const failed = finished({ failed: true, error: "limit reached" }) as never;
  expect(afterRequest({ phase: "sending" }, e)).toEqual({ phase: "sending" });
  const passed = { phase: "passed", ms: 5, request: "req-1" } as const;
  expect(afterRequest(passed, failed)).toBe(passed);
  expect(afterRequest(passed, e)).toMatchObject({ phase: "passed", own: true, ms: 900 });
  expect(afterRequest({ phase: "waiting" }, failed)).toMatchObject({
    phase: "failed",
    message: "limit reached",
  });
});

test("Done without a working account says so and leads to adding one", async () => {
  const off = account("acc_00000001", { label: "Work", disabled: true });
  for (const accounts of [[], [off]]) {
    restoreDom();
    const { w, m } = await mount({ picks: [CLAUDE_RUNS], accounts, skipped: ["accounts", "tools"] });
    expect(atStep(m.root)).toBe("done");
    expect(heading(m.root).textContent).toBe("Almost there");
    expect(proofs(m.root)).toHaveLength(0);
    expect(w.calls.some((c) => c.path.endsWith("/test"))).toBe(false);
    await press(buttonIn(must(withPart(m.root, "setup-map")[0]), "Add an account"));
    expect(atStep(m.root)).toBe("accounts");
  }
});

test("Done with no tool connected waits for an explicit test and leads to connecting one", async () => {
  const { w, m } = await mount({ picks: [CLAUDE_RUNS], accounts: [WORK] });
  await press(buttonIn(foot(m.root), "Skip for now"));
  expect(w.sent("POST", "/accounts/acc_00000001/test")).toHaveLength(0);
  expect(text(m.root)).toContain("cost money");
  await press(buttonIn(screen(m.root), "Send a test for me"));
  expect(w.sent("POST", "/accounts/acc_00000001/test")).toHaveLength(1);
  expect(heading(m.root).textContent).toBe("pluxy is ready");
  expect(text(m.root)).toContain("Work answered in 420 ms, using model-a.");
  await press(buttonIn(must(withPart(m.root, "setup-map")[0]), "Connect a tool"));
  expect(atStep(m.root)).toBe("tools");
});

test("Done does not attribute the previous account’s answer to its replacement", async () => {
  const { w, m } = await mount({ picks: [CLAUDE_RUNS], accounts: [WORK], skipped: ["tools"] });
  await press(buttonIn(screen(m.root), "Send a test for me"));
  expect(text(m.root)).toContain("Work answered");
  await goRail(m.root, "accounts");
  w.state.accounts = [HOME];
  await w.emit("account.changed");
  await goRail(m.root, "done");
  expect(w.sent("POST", "/accounts/acc_00000002/test")).toHaveLength(0);
  await press(buttonIn(screen(m.root), "Send a test for me"));
  expect(text(m.root)).toContain("Home answered");
  await goRail(m.root, "accounts");
  await goRail(m.root, "done");
  expect(w.sent("POST", "/accounts/acc_00000002/test")).toHaveLength(1);
});

const accountTest = (result: object, status = 200) => ({
  picks: [CLAUDE_RUNS],
  accounts: [account("acc_00000001", { label: "Juniper Lab" })],
  skipped: ["tools"],
  reply: (c: { path: string }) => (c.path.endsWith("/test") ? ({ status, ...result } as never) : undefined),
});
const REFUSED = (message: string) => ({
  body: { result: { ok: false, model: "model-a", latency_ms: 80, error: { code: "auth", message } } },
});

test("an interrupted account or tool check points to pluxy and can be retried", async () => {
  for (const clients of [[], [CONNECTED]]) {
    let offline = true;
    const { m } = await mount({
      ...READY,
      clients,
      skipped: ["tools"],
      reply: (c) => (offline && c.path.endsWith("/test") ? { status: 0 } : undefined),
    });
    await press(buttonIn(screen(m.root), "Send a test for me"));
    expect(text(m.root)).toContain("Check that pluxy is running");
    offline = false;
    await press(buttonIn(screen(m.root), "Try again"));
    expect(states(m.root)).toEqual(["passed"]);
    restoreDom();
  }
});

test("an account whose sign-in is refused says why and links to signing in again", async () => {
  const { m } = await mount(accountTest(REFUSED("the key was refused.")));
  await press(buttonIn(screen(m.root), "Send a test for me"));
  const line = must(proofs(m.root)[0]);
  expect(attribute(line, "data-state")).toBe("failed");
  expect(line.textContent).toContain("Juniper Lab did not answer: Sign-in refused. the key was refused");
  expect(attribute(linkIn(line, "Sign in again"), "href")).toContain("acc_00000001");
});

test("an account with no models says there is nothing to test it with", async () => {
  const { m } = await mount(accountTest({ error: { code: "no_models", message: "none" } }, 422));
  await press(buttonIn(screen(m.root), "Send a test for me"));
  expect(states(m.root)).toEqual(["failed"]);
  expect(text(m.root)).toContain("Juniper Lab lists no models, so there is nothing to test it with.");
  expect(attribute(linkIn(screen(m.root), "Open account"), "href")).toContain("acc_00000001");
});

test("with privacy mode on, a failed test names neither the account nor its email", async () => {
  const w = world(accountTest(REFUSED("token for Juniper Lab (juniper@lab.io) was revoked.")));
  const m = await w.mount(
    <PrivacyContext.Provider value={privacyMasks(true)}>{page()}</PrivacyContext.Provider>,
  );
  await press(buttonIn(screen(m.root), "Send a test for me"));
  const shown = must(proofs(m.root)[0]).textContent;
  expect(shown).toContain("Ju***ab did not answer");
  expect(shown).toContain("was revoked");
  for (const name of ["Juniper", "juniper", "lab.io"]) expect(text(m.root)).not.toContain(name);
});

test("the host can put its own keep-running setting where the command would be", async () => {
  const { m } = await mount(READY, { keepRunning: () => <p>Keep it running</p> });
  expect(text(m.root)).toContain("Keep it running");
  expect(rows(m.root, "setup-start")).toHaveLength(0);
});

test("Done offers to start pluxy with the computer while it is off, and says nothing otherwise", async () => {
  const done = async (status: object) => {
    restoreDom();
    const { m } = await mount({
      ...READY,
      reply: (c) =>
        c.path === "/status"
          ? { status: 200, body: { extensions: [{ id: "pluxy/claude" }], ...status } }
          : undefined,
    });
    expect(atStep(m.root)).toBe("done");
    return text(m.root);
  };
  const row = "Start with the computer";
  expect(await done({ starts_with_computer: false, can_start_with_computer: true })).toContain(row);
  const command = "pluxy stop && pluxy service install";
  expect(await done({ starts_with_computer: false, service_command: command })).toContain(command);
  for (const status of [{}, { starts_with_computer: true, can_start_with_computer: true }]) {
    expect(await done(status)).not.toContain(row);
  }
});

for (const applied of [true, false]) {
  test(`Done checks a lost startup reply when the change ${applied ? "took effect" : "failed"}`, async () => {
    let enabled = false;
    const { w, m } = await mount({
      ...READY,
      reply: ({ path }) => {
        if (path === "/status")
          return {
            status: 200,
            body: {
              extensions: [{ id: "pluxy/claude" }],
              starts_with_computer: enabled,
              can_start_with_computer: true,
            },
          };
        if (path === "/start-with-computer") {
          enabled = applied;
          return { status: 0, error: { code: "io", message: "Lost reply" } };
        }
      },
    });
    const box = must(all(must(rows(m.root, "setup-start")[0]), "input")[0]);
    const reads = w.sent("GET", "/status").length;
    await act(async () => {
      box.checked = true;
      box.dispatchEvent(new Event("change"));
    });
    await flush();
    expect(w.sent("PUT", "/start-with-computer")).toHaveLength(1);
    expect(w.sent("GET", "/status")).toHaveLength(reads + 1);
    expect(box.checked).toBe(applied);
    expect(box.disabled).toBe(false);
    expect(text(m.root).includes("cannot reach pluxy")).toBe(!applied);
  });
}

test("Done says Overview reminds the person while steps are left", async () => {
  const { m } = await mount({ picks: [CLAUDE_RUNS], accounts: [WORK], skipped: ["tools"] });
  expect(text(m.root)).toContain("Overview reminds you of what is left.");
  restoreDom();
  const none = await mount(READY);
  expect(text(none.m.root)).not.toContain("Overview reminds you");
});

test("Go to Overview finishes setup, tells the host and goes Home", async () => {
  let finished = 0;
  const { w, m } = await mount(READY, { onFinish: () => finished++ });
  expect(footLabels(m.root)).toEqual(["Back", "Go to Overview"]);
  await press(primaryOf(m.root));
  expect(w.sent("POST", "/setup/done")).toHaveLength(1);
  expect(finished).toBe(1);
  expect(place.hash).toBe("#/");
  expect(w.firstRun.at(-1)).toBe(false);
  expect(w.prefs.get("setup-later")).toBeUndefined();
});

test("Go to Overview with steps left keeps the reminder, and with all done leaves none", async () => {
  const left = await mount({ picks: [CLAUDE_RUNS], accounts: [WORK], skipped: ["tools"] });
  await press(primaryOf(left.m.root));
  expect(left.w.sent("POST", "/setup/done")).toHaveLength(1);
  expect(left.w.prefs.get("setup-later")).toBe(HERE);
  expect(place.hash).toBe("#/");
  restoreDom();
  place.hash = "#/setup";
  const complete = await mount({ ...READY, prefs: { "setup-later": HERE } });
  await press(primaryOf(complete.m.root));
  expect(complete.w.prefs.get("setup-later")).toBeUndefined();
});

test("a finish that fails stays, with why", async () => {
  let finished = 0;
  const { w, m } = await mount(
    {
      ...READY,
      reply: (c) =>
        c.path === "/setup/done"
          ? { status: 500, error: { code: "internal", message: "disk full." } }
          : undefined,
    },
    { onFinish: () => finished++ },
  );
  await press(primaryOf(m.root));
  expect(m.text()).toContain("Could not finish setup: disk full.");
  expect(finished).toBe(0);
  expect(place.hash).toBe("#/setup");
  expect(w.firstRun).toEqual([true]);
  expect(w.prefs.get("setup-later")).toBeUndefined();
});

test("Skip for now tells core which step, then moves on", async () => {
  const { w, m } = await mount({ picks: [CLAUDE_RUNS] });
  expect(atStep(m.root)).toBe("accounts");
  await press(buttonIn(foot(m.root), "Skip for now"));
  expect(w.sent("POST", "/setup/skip").map((c) => c.body)).toEqual([{ step: "accounts" }]);
  expect(atStep(m.root)).toBe("tools");
  expect(m.document.activeElement).toBe(heading(m.root));
  expect(rail(m.root).find((r) => r.step === "accounts")?.state).toBe("skipped");
  await press(buttonIn(foot(m.root), "Skip for now"));
  expect(w.sent("POST", "/setup/skip").map((c) => c.body)).toEqual([{ step: "accounts" }, { step: "tools" }]);
  expect(atStep(m.root)).toBe("done");
});

test("a skip core refuses says so and stays; done cannot be skipped", async () => {
  const { m } = await mount({
    picks: [CLAUDE_RUNS],
    reply: (c) =>
      c.path === "/setup/skip"
        ? { status: 500, error: { code: "internal", message: "disk full." } }
        : undefined,
  });
  await press(buttonIn(foot(m.root), "Skip for now"));
  expect(atStep(m.root)).toBe("accounts");
  expect(m.text()).toContain("Could not skip this step: disk full.");
  await goRail(m.root, "done");
  expect(hasButton(foot(m.root), "Skip for now")).toBe(false);
  expect(m.text()).not.toContain("Could not skip");
});

test("reopened once all is done, Setup says pluxy is ready and Home is a click away", async () => {
  const w = world({ ...READY, firstRun: false });
  const m = await w.mount(
    <FocusedContext.Provider value={false}>
      <SetupPage />
    </FocusedContext.Provider>,
  );
  expect(atStep(m.root)).toBe("done");
  expect(footLabels(m.root)).toEqual(["Back", "Go to Overview"]);
  expect(withPart(m.root, "setup-flow")).toHaveLength(1);
  expect(rail(m.root).map((r) => r.state)).toEqual(["done", "done", "now"]);
  expect(w.calls.filter((c) => c.path.endsWith("/test"))).toEqual([]);
});

test("a 401 from any call signs out", async () => {
  const { w, m } = await mount({
    ...READY,
    reply: (c) =>
      c.path === "/setup/done" ? { status: 401, error: { code: "auth", message: "no" } } : undefined,
  });
  await press(primaryOf(m.root));
  expect(w.signedOut.times).toBe(1);
});

test("loading and failed panes", async () => {
  const never = await world({
    reply: (c) => (c.path === "/setup" ? new Promise(() => {}) : undefined),
  }).mount(page());
  expect(never.text()).toContain("Checking what pluxy already has…");
  expect(withPart(never.root, "setup-step")).toHaveLength(0);
  restoreDom();
  Object.defineProperty(globalThis, "location", { configurable: true, value: place });
  const w = world({
    reply: (c) =>
      c.path === "/setup" ? { status: 500, error: { code: "internal", message: "boom" } } : undefined,
  });
  const m = await w.mount(page());
  expect(m.text()).toContain("Could not read setup.");
  await press(buttonIn(m.root, "Try again"));
  expect(w.sent("GET", "/setup").length).toBeGreaterThan(1);
});

test("opening the page asks core to look at the tools again, and coming back to the page reads them again", async () => {
  const w = world({ ...READY, clients: [client("claude-code", "Claude Code")] });
  const m = await w.mount(page());
  expect(w.sent("POST", "/setup/scan")).toHaveLength(1);
  expect(footLabels(m.root)).toEqual(["Back", "Skip for now"]);
  w.state.setup.found.clients = [CONNECTED];
  fakeWindow().dispatch("focus");
  await flush();
  expect(w.sent("POST", "/setup/scan")).toHaveLength(2);
  expect(footLabels(m.root)).toEqual(["Back", "Check connection"]);
});

test("the pure helpers agree with the screens: steps, done marks and where to resume", () => {
  const setup = world({ picks: [CLAUDE_RUNS], accounts: [WORK], imports: [CPA] }).state.setup;
  const facts: SetupFacts = {
    setup,
    accounts: [WORK],
    tools: [],
    running: new Set(["pluxy/claude"]),
  };
  expect(stepsFor(setup)).toEqual(["switch", "accounts", "tools", "done"]);
  expect(stepDone("switch", facts)).toBe(false);
  expect(stepDone("accounts", facts)).toBe(true);
  expect(resumeStep(facts)).toBe("switch");
});
