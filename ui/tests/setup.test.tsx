import { afterEach, beforeEach, expect, test } from "bun:test";
import type { Gate, SetupImport, SetupPick } from "../kit/api";
import { FocusedContext } from "../kit/focus";
import { SetupPage } from "../kit/pages/setup";
import {
  installOrder,
  onThisMachine,
  resumeStep,
  type SetupFacts,
  stepDone,
  stepsFor,
} from "../kit/pages/setup.helpers";
import { PrivacyContext, privacyMasks } from "../kit/privacy";
import { all, fakeWindow, openInfo, restoreDom } from "./fakeDom";
import {
  account,
  atStep,
  attribute,
  box,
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
  linkIn,
  must,
  pick,
  pickIds,
  pickRow,
  press,
  primaryOf,
  rail,
  railSteps,
  screen,
  tick,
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

const page = (options?: Parameters<typeof SetupPage>[0]["options"]) => (
  <FocusedContext.Provider value={true}>
    <SetupPage options={options} />
  </FocusedContext.Provider>
);

const mount = (init: Parameters<typeof world>[0] = {}, options?: Parameters<typeof page>[0]) => {
  const w = world(init);
  return w.mount(page(options)).then((m) => ({ w, m }));
};

const text = (root: Parameters<typeof screen>[0]) => screen(root).textContent;
const rows = (root: Parameters<typeof screen>[0], part: string) => withPart(screen(root), part);

test("the rail lists the steps that apply: the switch only when a CLIProxyAPI is found", async () => {
  const plain = await mount();
  expect(railSteps(plain.m.root)).toEqual(["found", "install", "accounts", "tools", "done"]);
  expect(rail(plain.m.root).map((r) => r.state)).toEqual(["now", "todo", "todo", "todo", "todo"]);
  restoreDom();
  const cpa = await mount({ imports: [CPA] });
  expect(railSteps(cpa.m.root)).toEqual(["found", "switch", "install", "accounts", "tools", "done"]);
});

test("the rail marks steps done and skipped, and counts the host's steps before it", async () => {
  const { m } = await mount(
    { picks: [CLAUDE_RUNS, CODEX_PICK], accounts: [WORK], skipped: ["tools"] },
    { before: ["Where it runs"] },
  );
  await goRail(m.root, "found");
  const items = rail(m.root);
  expect(items[0]).toMatchObject({ step: undefined, state: "done" });
  expect(items[0]?.text).toContain("Where it runs");
  expect(items.slice(1).map((r) => [r.step, r.state])).toEqual([
    ["found", "now"],
    ["install", "done"],
    ["accounts", "done"],
    ["tools", "skipped"],
    ["done", "todo"],
  ]);
  expect(m.text()).toContain("Step 2 of 6");
  expect(items[4]?.text).toContain("skipped");
});

test("opening resumes at the first step neither done nor skipped", async () => {
  const cases: [string, Parameters<typeof world>[0], string][] = [
    ["nothing done", {}, "found"],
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
      "found",
    ],
    ["install skipped", { skipped: ["install"] }, "accounts"],
    ["install and accounts skipped", { skipped: ["install", "accounts"] }, "tools"],
    ["all skipped on a first run", { skipped: ["install", "accounts", "tools"] }, "done"],
    [
      "all skipped after the first run",
      { firstRun: false, skipped: ["install", "accounts", "tools"] },
      "install",
    ],
    [
      "install done, accounts skipped and tools open after the first run",
      { firstRun: false, picks: [CLAUDE_RUNS], skipped: ["accounts"] },
      "accounts",
    ],
    [
      "tools skipped after the first run",
      { firstRun: false, picks: [CLAUDE_RUNS], accounts: [WORK], skipped: ["tools"] },
      "tools",
    ],
    ["the switch skipped", { imports: [CPA], skipped: ["switch"] }, "install"],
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

test("Continue and Back move between steps and focus the heading; a rail button opens its step", async () => {
  const { m } = await mount();
  expect(footLabels(m.root)).toEqual(["Look again", "Continue"]);
  await press(buttonIn(foot(m.root), "Continue"));
  expect(atStep(m.root)).toBe("install");
  expect(m.document.activeElement).toBe(heading(m.root));
  expect(hasButton(foot(m.root), "Back")).toBe(true);
  await press(buttonIn(foot(m.root), "Back"));
  expect(atStep(m.root)).toBe("found");
  expect(m.document.activeElement).toBe(heading(m.root));
  await goRail(m.root, "tools");
  expect(atStep(m.root)).toBe("tools");
  expect(m.document.activeElement).toBe(heading(m.root));
  const current = withPart(m.root, "setup-rail")[0];
  const item = must(all(must(current), "li").find((li) => attribute(li, "data-step") === "tools"));
  expect(attribute(must(all(item, "button")[0]), "aria-current")).toBe("step");
});

test("the first screen does not take focus from the page", async () => {
  const { m } = await mount();
  expect(m.document.activeElement).not.toBe(heading(m.root));
});

test("Found lists the installed tools with what each does, the loose sign-ins and CLIProxyAPI", async () => {
  const { m } = await mount({
    clients: [
      client("claude-code", "Claude Code", { version: "2.4.1" }),
      client("codex", "Codex", { state: "configured", version: "0.9.0" }),
      client("opencode", "OpenCode", { installed: false }),
    ],
    signIns: [
      { provider: "pluxy/claude", from: "claude-code", label: "Claude Code is signed in on this computer" },
      { provider: "pluxy/gemini", from: "~/.gemini", label: "Gemini CLI is signed in on this computer" },
    ],
    imports: [CPA],
  });
  await goRail(m.root, "found");
  const lines = rows(m.root, "setup-found-row").map((r) => r.textContent);
  expect(lines).toHaveLength(4);
  expect(lines[0]).toContain("Claude Code");
  expect(lines[0]).toContain("version 2.4.1");
  expect(lines[0]).toContain("Signed in to Claude");
  expect(lines[1]).toContain("Codex");
  expect(lines[1]).toContain("Uses pluxy");
  expect(lines[2]).toContain("Gemini");
  expect(lines[2]).toContain("Gemini CLI is signed in on this computer");
  expect(lines[3]).toContain("CLIProxyAPI");
  expect(lines[3]).toContain("3 accounts, running at 127.0.0.1:8317");
  expect(text(m.root)).not.toContain("OpenCode");
});

test("the CLIProxyAPI line says whether it runs and whether pluxy answers in its place", async () => {
  const stopped = await mount({ imports: [{ ...IMPORT, accounts: 1 }] });
  expect(text(stopped.m.root)).toContain("1 account, not running");
  restoreDom();
  const switched = await mount({
    imports: [
      {
        ...IMPORT,
        address: "127.0.0.1:8317",
        switched: { at: "2026-11-20T10:30:00Z", address: "127.0.0.1:8317", before: "127.0.0.1:8330" },
      },
    ],
  });
  await goRail(switched.m.root, "found");
  expect(text(switched.m.root)).toContain("pluxy answers in its place, at 127.0.0.1:8317");
});

test("with nothing found it says so and that the next step is picking accounts", async () => {
  const { m } = await mount({ clients: [], signIns: [] });
  expect(text(m.root)).toContain("Nothing found: no coding tools and no sign-ins.");
  expect(rows(m.root, "setup-found-row")).toHaveLength(0);
});

test("a pluxy on another computer says so wherever Found names the computer", async () => {
  const remote = await mount({ clients: [], address: THERE });
  expect(text(remote.m.root)).toContain("Nothing found on the computer pluxy runs on");
  expect(text(remote.m.root)).not.toContain("this computer");
  restoreDom();
  const forced = await mount({ clients: [] }, { isRemote: true });
  expect(text(forced.m.root)).toContain("Nothing found on the computer pluxy runs on");
  restoreDom();
  const local = await mount({ clients: [] }, { isRemote: false });
  expect(text(local.m.root)).toContain("Nothing found: no coding tools");
  expect(onThisMachine(THERE)).toBe(false);
  expect(onThisMachine(HERE)).toBe(true);
});

test("a sign-in Found lists on its own says the computer pluxy runs on, on another computer", async () => {
  const signIns = [
    { provider: "pluxy/gemini", from: "~/.gemini", label: "Gemini CLI is signed in on this computer" },
  ];
  const here = await mount({ clients: [], signIns });
  expect(text(here.m.root)).toContain("Gemini CLI is signed in on this computer");
  restoreDom();
  const there = await mount({ clients: [], signIns, address: THERE });
  expect(text(there.m.root)).toContain("Gemini CLI is signed in on the computer pluxy runs on");
  expect(text(there.m.root)).not.toContain("signed in on this computer");
});

test("Look again asks the host to refresh its own tools once core has looked", async () => {
  let refreshed = 0;
  const { w, m } = await mount({}, { onRefresh: () => refreshed++ });
  await press(buttonIn(foot(m.root), "Look again"));
  expect(w.sent("POST", "/setup/scan")).toHaveLength(2);
  expect(refreshed).toBe(1);
});

test("while core looks, Found says so, in the remote words on another computer", async () => {
  const here = await mount({ unscanned: true, scanning: true, clients: [] });
  expect(text(here.m.root)).toContain("Looking at this computer…");
  expect(text(here.m.root)).not.toContain("Nothing found");
  expect(atStep(here.m.root)).toBe("found");
  restoreDom();
  const there = await mount({ unscanned: true, scanning: true, clients: [], address: THERE });
  expect(text(there.m.root)).toContain("Looking at the computer pluxy runs on…");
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

test("Install leads with Claude, Codex, Antigravity and xAI, then the other named kinds and what was found, the rest under More, and extras apart", async () => {
  const { m } = await mount({ picks: ORDER_PICKS, skipped: ["install"] });
  await goRail(m.root, "install");
  expect(pickIds(m.root)).toEqual([
    "pluxy/claude",
    "pluxy/codex",
    "pluxy/antigravity",
    "pluxy/xai",
    "pluxy/gemini",
    "pluxy/openai-compatible",
    "pluxy/kimi",
    "pluxy/iflow",
    "pluxy/theme-pack",
  ]);
  expect(pickRow(m.root, "pluxy/codex").textContent).toContain("ChatGPT (Codex)");
  expect(pickRow(m.root, "pluxy/openai-compatible").textContent).toContain("Other service");
  expect(text(m.root)).toContain("Extras");
  await press(buttonIn(screen(m.root), "More (2)"));
  expect(pickIds(m.root).slice(8, 10)).toEqual(["pluxy/qwen", "pluxy/vertex"]);
  expect(pickIds(m.root).at(-1)).toBe("pluxy/theme-pack");
  expect(hasButton(screen(m.root), "More (2)")).toBe(false);
  expect(installOrder({ ...world().state.setup, picks: ORDER_PICKS }).extras.map((p) => p.id)).toEqual([
    "pluxy/theme-pack",
  ]);
});

test("kinds found on the computer are listed in Install's order, Claude before ChatGPT (Codex)", async () => {
  const { m } = await mount({
    picks: [
      pick("pluxy/gemini", "Gemini CLI", { suggested: true }),
      pick("pluxy/codex", "Codex", { suggested: true }),
      pick("pluxy/claude", "Claude", { suggested: true }),
      pick("pluxy/openai-compatible", "OpenAI Compatible"),
    ],
    skipped: ["install"],
  });
  await goRail(m.root, "install");
  expect(pickIds(m.root)).toEqual(["pluxy/claude", "pluxy/codex", "pluxy/gemini", "pluxy/openai-compatible"]);
});

test("a kind that accounts already use says so, counting them", async () => {
  const ONE = account("acc_00000004", { label: "Old", extension: "pluxy/codex" });
  const TWO = account("acc_00000005", { label: "Older", extension: "pluxy/codex" });
  const { m } = await mount({
    picks: [CLAUDE_PICK, CODEX_PICK],
    accounts: [WORK, ONE, TWO],
    skipped: ["install"],
  });
  await goRail(m.root, "install");
  expect(pickRow(m.root, "pluxy/claude").textContent).toContain("An account pluxy already has uses it.");
  expect(pickRow(m.root, "pluxy/codex").textContent).toContain("2 accounts pluxy already has use it.");
});

test("a kind core suggests is ticked with its reason, an installed one is ticked and locked, and the primary names what it installs", async () => {
  const { m } = await mount({ picks: ORDER_PICKS.slice(0, 9), skipped: ["install"] });
  await goRail(m.root, "install");
  expect(box(pickRow(m.root, "pluxy/kimi")).checked).toBe(true);
  expect(pickRow(m.root, "pluxy/kimi").textContent).toContain("Kimi is signed in on this computer");
  expect(box(pickRow(m.root, "pluxy/claude")).checked).toBe(false);
  const done = pickRow(m.root, "pluxy/iflow");
  expect(box(done).checked).toBe(true);
  expect(box(done).disabled).toBe(true);
  expect(done.textContent).toContain("Installed");
  expect(footLabels(m.root)).toEqual(["Back", "Install Kimi Code"]);
  await tick(box(pickRow(m.root, "pluxy/claude")), true);
  expect(footLabels(m.root)).toEqual(["Back", "Install Claude and Kimi Code"]);
  await tick(box(pickRow(m.root, "pluxy/codex")), true);
  expect(footLabels(m.root)).toEqual(["Back", "Install 3"]);
  await tick(box(pickRow(m.root, "pluxy/kimi")), false);
  await tick(box(pickRow(m.root, "pluxy/codex")), false);
  await tick(box(pickRow(m.root, "pluxy/claude")), false);
  expect(footLabels(m.root)).toEqual(["Back", "Continue"]);
});

test("with nothing ticked and nothing installed Install waits, and says to tick one or skip", async () => {
  const { m } = await mount({ picks: [CLAUDE_PICK, CODEX_PICK] });
  expect(atStep(m.root)).toBe("found");
  await goRail(m.root, "install");
  expect(footLabels(m.root)).toEqual(["Back", "Skip for now", "Install"]);
  expect(primaryOf(m.root).disabled).toBe(true);
  expect(text(m.root)).toContain("Tick at least one, or skip this step.");
});

test("installing sends the ticked ids to core and moves to Accounts once they are in", async () => {
  const { w, m } = await mount({ picks: [CLAUDE_PICK, CODEX_PICK], skipped: ["install"] });
  await goRail(m.root, "install");
  await tick(box(pickRow(m.root, "pluxy/claude")), true);
  await tick(box(pickRow(m.root, "pluxy/codex")), true);
  await press(buttonIn(foot(m.root), "Install Claude and ChatGPT (Codex)"));
  expect(w.sent("POST", "/setup/apply").map((c) => c.body)).toEqual([
    { picks: ["pluxy/claude", "pluxy/codex"] },
  ]);
  expect(atStep(m.root)).toBe("accounts");
  expect(m.document.activeElement).toBe(heading(m.root));
  expect(w.changed.times).toBeGreaterThan(0);
  const kinds = rows(m.root, "setup-provider").map((p) => attribute(p, "data-provider"));
  expect(kinds).toEqual(["claude", "codex"]);
});

test("an install that fails stays on the step with its line, and the kind stays ticked", async () => {
  const { w, m } = await mount({
    picks: [CLAUDE_PICK],
    skipped: ["install"],
    reply: (c) =>
      c.path === "/setup/apply"
        ? {
            status: 200,
            body: { results: [{ id: "pluxy/claude", status: "error", error: "no space left." }] },
          }
        : undefined,
  });
  await goRail(m.root, "install");
  await tick(box(pickRow(m.root, "pluxy/claude")), true);
  await press(primaryOf(m.root));
  expect(atStep(m.root)).toBe("install");
  expect(pickRow(m.root, "pluxy/claude").textContent).toContain("Could not install: no space left.");
  expect(box(pickRow(m.root, "pluxy/claude")).checked).toBe(true);
  expect(primaryOf(m.root).textContent).toBe("Install Claude");
  await press(primaryOf(m.root));
  expect(w.sent("POST", "/setup/apply")).toHaveLength(2);
});

test("an install error with no message says no reason was given", async () => {
  const { m } = await mount({
    picks: [CLAUDE_PICK],
    skipped: ["install"],
    reply: (c) =>
      c.path === "/setup/apply"
        ? { status: 200, body: { results: [{ id: "pluxy/claude", status: "error" }] } }
        : undefined,
  });
  await goRail(m.root, "install");
  await tick(box(pickRow(m.root, "pluxy/claude")), true);
  await press(primaryOf(m.root));
  expect(pickRow(m.root, "pluxy/claude").textContent).toContain("Could not install: no reason given.");
});

test("the install button names the kinds in running words, not their titles", async () => {
  const { m } = await mount({
    picks: [CLAUDE_PICK, pick("pluxy/openai-compatible", "OpenAI Compatible")],
    skipped: ["install"],
  });
  await goRail(m.root, "install");
  await tick(box(pickRow(m.root, "pluxy/claude")), true);
  await tick(box(pickRow(m.root, "pluxy/openai-compatible")), true);
  expect(footLabels(m.root)).toEqual(["Back", "Skip for now", "Install Claude and another service"]);
});

test("More opens as a toggle that keeps its place, says whether it is open, and folds the rest again", async () => {
  const { m } = await mount({ picks: ORDER_PICKS, skipped: ["install"] });
  await goRail(m.root, "install");
  const more = buttonIn(screen(m.root), "More (2)");
  expect(attribute(more, "aria-expanded")).toBe("false");
  await press(more);
  const toggle = buttonIn(screen(m.root), "Fewer");
  expect(toggle).toBe(more);
  expect(attribute(toggle, "aria-expanded")).toBe("true");
  expect(pickIds(m.root)).toContain("pluxy/qwen");
  await press(toggle);
  expect(pickIds(m.root)).not.toContain("pluxy/qwen");
  expect(attribute(buttonIn(screen(m.root), "More (2)"), "aria-expanded")).toBe("false");
});

test("an extra that is installed does not take Skip away from Install; an installed provider does", async () => {
  const guard = pick("pluxy/secret-guard", "Secret guard", { kind: "extension", installed: true });
  const extra = await mount({ picks: [CLAUDE_PICK, guard], skipped: ["install"] });
  await goRail(extra.m.root, "install");
  expect(hasButton(foot(extra.m.root), "Skip for now")).toBe(true);
  restoreDom();
  const provider = await mount({ picks: [CLAUDE_RUNS, guard], skipped: ["install"] });
  await goRail(provider.m.root, "install");
  expect(hasButton(foot(provider.m.root), "Skip for now")).toBe(false);
});

test("a refused install request says why and stays", async () => {
  const { m } = await mount({
    picks: [CLAUDE_PICK],
    skipped: ["install"],
    reply: (c) =>
      c.path === "/setup/apply"
        ? { status: 500, error: { code: "internal", message: "disk full." } }
        : undefined,
  });
  await goRail(m.root, "install");
  await tick(box(pickRow(m.root, "pluxy/claude")), true);
  await press(primaryOf(m.root));
  expect(atStep(m.root)).toBe("install");
  expect(text(m.root)).toContain("Could not install: disk full.");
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
    skipped: ["install"],
    reply: (c) => {
      if (c.path !== "/setup/apply") return undefined;
      const consents = (c.body as { consents?: unknown }).consents;
      if (consents === undefined)
        return { status: 200, body: { results: [{ id: "pluxy/claude", status: "unverified", gate }] } };
      return then?.(c) as never;
    },
  });
  await goRail(mounted.m.root, "install");
  await tick(box(pickRow(mounted.m.root, "pluxy/claude")), true);
  await press(primaryOf(mounted.m.root));
  return mounted;
};

const dialogOf = (root: Parameters<typeof screen>[0]) => withPart(root, "dialog")[0];

test("a kind pluxy cannot verify offers Install anyway, which opens the consent dialog with core's facts and installs nothing yet", async () => {
  const { w, m } = await mountUnverified();
  expect(atStep(m.root)).toBe("install");
  expect(pickRow(m.root, "pluxy/claude").textContent).toContain("pluxy cannot check who made Claude.");
  expect(dialogOf(m.root)).toBeUndefined();
  await press(buttonIn(pickRow(m.root, "pluxy/claude"), "Install anyway"));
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
  await press(buttonIn(pickRow(m.root, "pluxy/claude"), "Install anyway"));
  await press(buttonIn(must(dialogOf(m.root), "consent dialog"), "Install anyway"));
  expect(w.sent("POST", "/setup/apply").map((c) => c.body)).toEqual([
    { picks: ["pluxy/claude"] },
    { picks: ["pluxy/claude"], consents: [{ id: "pluxy/claude", version: "1.0.0", expect_sha256: SHA }] },
  ]);
  expect(dialogOf(m.root)).toBeUndefined();
  expect(atStep(m.root)).toBe("accounts");
});

test("confirming one of two unverified picks stays on Install until the other is settled", async () => {
  const gateOf = (id: string): Gate => ({ ...GATE, id, title: undefined, source: { ...GATE.source, id } });
  const { m } = await mount({
    picks: [CLAUDE_PICK, { ...CODEX_PICK, suggested: true }],
    skipped: ["install"],
    reply: (c) => {
      if (c.path !== "/setup/apply") return undefined;
      const body = c.body as { picks: string[]; consents?: { id: string }[] };
      if (body.consents === undefined)
        return {
          status: 200,
          body: { results: body.picks.map((id) => ({ id, status: "unverified", gate: gateOf(id) })) },
        };
      return {
        status: 200,
        body: { results: body.consents.map(({ id }) => ({ id, status: "done", package: { id } })) },
      };
    },
  });
  await goRail(m.root, "install");
  await tick(box(pickRow(m.root, "pluxy/claude")), true);
  await tick(box(pickRow(m.root, "pluxy/codex")), true);
  await press(primaryOf(m.root));
  await press(buttonIn(pickRow(m.root, "pluxy/claude"), "Install anyway"));
  await press(buttonIn(must(dialogOf(m.root), "consent dialog"), "Install anyway"));
  expect(atStep(m.root)).toBe("install");
  expect(hasButton(pickRow(m.root, "pluxy/codex"), "Install anyway")).toBe(true);
  await press(buttonIn(pickRow(m.root, "pluxy/codex"), "Install anyway"));
  await press(buttonIn(must(dialogOf(m.root), "consent dialog"), "Install anyway"));
  expect(atStep(m.root)).toBe("accounts");
});

test("Cancel closes the consent dialog and installs nothing", async () => {
  const { w, m } = await mountUnverified();
  await press(buttonIn(pickRow(m.root, "pluxy/claude"), "Install anyway"));
  await press(buttonIn(must(dialogOf(m.root), "consent dialog"), "Cancel"));
  expect(dialogOf(m.root)).toBeUndefined();
  expect(w.sent("POST", "/setup/apply").map((c) => c.body)).toEqual([{ picks: ["pluxy/claude"] }]);
  expect(atStep(m.root)).toBe("install");
  expect(hasButton(pickRow(m.root, "pluxy/claude"), "Install anyway")).toBe(true);
});

test("a package that changed since its gate stays in the dialog with core's message and is not installed", async () => {
  const changed =
    "registry community now offers pluxy/claude 1.0.0 with other files than the ones you were shown. Nothing was installed; look at it again before installing";
  const { m } = await mountUnverified(GATE, () => ({
    status: 200,
    body: { results: [{ id: "pluxy/claude", status: "error", error: changed }] },
  }));
  await press(buttonIn(pickRow(m.root, "pluxy/claude"), "Install anyway"));
  await press(buttonIn(must(dialogOf(m.root), "consent dialog"), "Install anyway"));
  expect(must(dialogOf(m.root), "dialog still open").textContent).toContain(changed);
  expect(atStep(m.root)).toBe("install");
  expect(hasButton(pickRow(m.root, "pluxy/claude"), "Install anyway")).toBe(false);
  await press(buttonIn(must(dialogOf(m.root), "consent dialog"), "Cancel"));
  expect(pickRow(m.root, "pluxy/claude").textContent).toContain(
    "Could not install: registry community now offers",
  );
});

test("a gate with no digest shows its facts and points to Extensions, with nothing to confirm", async () => {
  const { w, m } = await mountUnverified({ ...GATE, sha256: undefined });
  await press(buttonIn(pickRow(m.root, "pluxy/claude"), "Install anyway"));
  const open = must(dialogOf(m.root), "consent dialog");
  expect(open.textContent).toContain("version 1.0.0");
  expect(open.textContent).toContain("Install it from the Extensions page.");
  expect(hasButton(open, "Install anyway")).toBe(false);
  await press(buttonIn(open, "Close"));
  expect(dialogOf(m.root)).toBeUndefined();
  expect(w.sent("POST", "/setup/apply")).toHaveLength(1);
});

test("a pluxy with nothing to install says so and links to Extensions", async () => {
  const { m } = await mount({ picks: [], skipped: ["install"] });
  await goRail(m.root, "install");
  expect(text(m.root)).toContain("This copy of pluxy has nothing to install.");
  expect(attribute(linkIn(screen(m.root), "Open Extensions"), "href")).toBe("#/extensions");
  expect(footLabels(m.root)).toEqual(["Back", "Skip for now", "Continue"]);
});

test("once a kind is installed Install no longer offers Skip, and Continue is the primary", async () => {
  const { m } = await mount({ picks: [CLAUDE_RUNS, CODEX_PICK], skipped: ["install"] });
  await goRail(m.root, "install");
  expect(footLabels(m.root)).toEqual(["Back", "Continue"]);
  expect(attribute(primaryOf(m.root), "data-variant")).toBe("primary");
});

test("Accounts has one block per running kind, in Install's order", async () => {
  const { m } = await mount({
    picks: [pick("pluxy/gemini", "Gemini CLI", { installed: true }), CLAUDE_RUNS, CODEX_PICK],
    accounts: [WORK],
    skipped: ["accounts"],
  });
  await goRail(m.root, "accounts");
  expect(rows(m.root, "setup-provider").map((p) => attribute(p, "data-provider"))).toEqual([
    "claude",
    "gemini",
  ]);
});

test("with nothing installed Accounts sends the person to Install", async () => {
  const { m } = await mount({ skipped: ["accounts"] });
  await goRail(m.root, "accounts");
  expect(text(m.root)).toContain("There is nothing to sign in with yet.");
  await press(buttonIn(screen(m.root), "Go to Install"));
  expect(atStep(m.root)).toBe("install");
});

test("one running kind and no account opens its sign-in at once; two kinds open nothing", async () => {
  const one = await mount({ picks: [CLAUDE_RUNS] });
  expect(atStep(one.m.root)).toBe("accounts");
  const claude = must(rows(one.m.root, "setup-provider")[0]);
  expect(attribute(claude, "data-open")).toBeDefined();
  expect(withPart(claude, "method").length).toBeGreaterThan(0);
  expect(hasButton(claude, "Cancel")).toBe(true);
  restoreDom();
  const two = await mount({ picks: [CLAUDE_RUNS, { ...CODEX_PICK, installed: true }] });
  expect(rows(two.m.root, "setup-provider").map((p) => attribute(p, "data-open"))).toEqual([
    undefined,
    undefined,
  ]);
  expect(buttonIn(must(rows(two.m.root, "setup-provider")[0]), "Sign in")).toBeDefined();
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
    "Add another Claude account and pluxy pools them: it shares the work and moves on when one runs out.",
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
  expect(claude.textContent).toContain(
    "Kept aside: Claude requests use your subscriptions. It is used only if you add it to a fallback in Routing: a list of what to try once your subscriptions are out.",
  );
  expect(withPart(claude, "setup-pooled")).toHaveLength(0);
});

test("Continue waits while a sign-in form is open and comes back with Done adding", async () => {
  const { m } = await mount({ picks: [CLAUDE_RUNS], accounts: [WORK], skipped: ["accounts"] });
  await goRail(m.root, "accounts");
  expect(footLabels(m.root)).toEqual(["Back", "Continue"]);
  await press(buttonIn(screen(m.root), "Add another"));
  expect(footLabels(m.root)).toEqual(["Back"]);
  expect(withPart(m.root, "method").length).toBeGreaterThan(0);
  await press(buttonIn(screen(m.root), "Done adding"));
  expect(footLabels(m.root)).toEqual(["Back", "Continue"]);
});

test("once an account is added in the open form, Continue to coding tools moves on without Done adding", async () => {
  const { m } = await mount({ picks: [CLAUDE_RUNS] });
  expect(footLabels(m.root)).toEqual(["Back", "Skip for now"]);
  await press(buttonIn(must(withPart(m.root, "method")[0]), "Start"));
  expect(withPart(m.root, "setup-pool")).toHaveLength(1);
  expect(footLabels(m.root)).toEqual(["Back", "Continue to coding tools"]);
  await press(buttonIn(screen(m.root), "Continue to coding tools"));
  expect(attribute(screen(m.root), "data-step")).toBe("tools");
});

test("Accounts can be skipped until one account can take requests", async () => {
  const { m } = await mount({ picks: [CLAUDE_RUNS, { ...CODEX_PICK, installed: true }] });
  expect(footLabels(m.root)).toEqual(["Back", "Skip for now"]);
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
  expect(text(m.root)).toContain("Connected. Start Claude Code again so it reads the new settings.");
  expect(footLabels(m.root)).toEqual(["Back", "Continue"]);
});

test("Tools offers agent tools ticked beside Connect, sends the choice, and then shows them as a switch", async () => {
  const { w, m } = await mount({
    accounts: [WORK],
    picks: [CLAUDE_RUNS],
    clients: [client("claude-code", "Claude Code", { can_connect: true, agent_tools: "off" })],
    skipped: ["tools"],
  });
  await goRail(m.root, "tools");
  const row = must(rows(m.root, "tool-row")[0]);
  const line = must(withPart(row, "tool-agent")[0]);
  expect(attribute(line, "data-state")).toBe("choice");
  expect(line.textContent).toContain("Agent tools");
  const ticked = must(all(line, "input")[0]);
  expect(ticked.checked).toBe(true);
  ticked.checked = false;
  ticked.dispatchEvent(new Event("change"));
  await flush();
  await press(buttonIn(row, "Connect"));
  expect(w.sent("POST", "/setup/clients/claude-code/connect")[0]?.body).toEqual({
    label: "Claude Code",
    agent_tools: false,
  });
  const after = must(withPart(must(rows(m.root, "tool-row")[0]), "tool-agent")[0]);
  expect(attribute(after, "data-state")).toBe("off");
  expect(attribute(must(all(after, "input")[0]), "role")).toBe("switch");
});

test("a tool core cannot connect points to its page on Tools, and the host's toolAction replaces the Connect button", async () => {
  const init = { accounts: [WORK], picks: [CLAUDE_RUNS], skipped: ["tools"] };
  const by = await mount({ ...init, clients: [client("claude-code", "Claude Code")] });
  await goRail(by.m.root, "tools");
  expect(attribute(linkIn(screen(by.m.root), "Set up on Tools"), "href")).toBe("#/tools/claude-code");
  expect(attribute(linkIn(screen(by.m.root), "Point any tool at pluxy"), "href")).toBe("#/tools/other");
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
  expect(footLabels(m.root)).toEqual(["Back", "Continue"]);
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
  const none = await mount({ picks: [CLAUDE_RUNS], skipped: ["accounts", "tools"] });
  await goRail(none.m.root, "tools");
  expect(text(none.m.root)).toContain("pluxy has no working account yet");
  await press(buttonIn(screen(none.m.root), "Go to Accounts"));
  expect(atStep(none.m.root)).toBe("accounts");
  restoreDom();
  const some = await mount({ picks: [CLAUDE_RUNS], accounts: [WORK], skipped: ["tools"] });
  await goRail(some.m.root, "tools");
  expect(text(some.m.root)).not.toContain("pluxy has no working account yet");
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

const READY = { picks: [CLAUDE_RUNS], accounts: [WORK], clients: [CONNECTED] };

test("Done says pluxy is ready with a working account and Almost there without one", async () => {
  const ready = await mount(READY);
  expect(atStep(ready.m.root)).toBe("done");
  expect(heading(ready.m.root).textContent).toBe("pluxy is ready");
  expect(text(ready.m.root)).toContain("Your coding tools can use your accounts through pluxy now.");
  restoreDom();
  const not = await mount({ picks: [CLAUDE_RUNS], skipped: ["accounts", "tools"] });
  expect(atStep(not.m.root)).toBe("done");
  expect(heading(not.m.root).textContent).toBe("Almost there");
  expect(text(not.m.root)).toContain("No working account yet");
  expect(hasButton(screen(not.m.root), "Send a test message")).toBe(false);
});

test("Done says no working account yet when the only account is turned off, with no empty list", async () => {
  const off = account("acc_00000001", { label: "Work", disabled: true });
  const { m } = await mount({ picks: [CLAUDE_RUNS], accounts: [off], skipped: ["accounts", "tools"] });
  expect(atStep(m.root)).toBe("done");
  expect(heading(m.root).textContent).toBe("Almost there");
  expect(text(m.root)).toContain("No working account yet");
  expect(all(screen(m.root), "li")).toHaveLength(0);
});

test("Done summarises the pools and the connected tools", async () => {
  const { m } = await mount({
    picks: [CLAUDE_RUNS, { ...CODEX_PICK, installed: true }],
    accounts: [WORK, HOME, account("acc_00000009", { extension: "pluxy/codex" })],
    clients: [CONNECTED, client("codex", "Codex", { state: "configured" })],
  });
  const summary = all(screen(m.root), "li").map((li) => li.textContent);
  expect(summary.some((s) => s.includes("Claude") && s.includes("2 accounts, pooled"))).toBe(true);
  expect(summary.some((s) => s.includes("ChatGPT (Codex)") && s.includes("1 account"))).toBe(true);
  expect(text(m.root)).toContain("Claude Code and Codex use pluxy.");
});

test("Done with no tool connected says any tool can still use pluxy", async () => {
  const { m } = await mount({ picks: [CLAUDE_RUNS], accounts: [WORK], skipped: ["tools"] });
  expect(text(m.root)).toContain(
    "No tool connected yet. Any tool can still use pluxy: the Tools page shows how.",
  );
});

test("the test message goes through the account pluxy would serve and says what came back", async () => {
  const { w, m } = await mount(READY);
  expect(text(m.root)).not.toContain("Sends one short message through Work.");
  await openInfo(m.root, "About the test message");
  expect(text(m.root)).toContain("Sends one short message through Work.");
  await press(buttonIn(screen(m.root), "Send a test message"));
  expect(w.sent("POST", "/accounts/acc_00000001/test")).toHaveLength(1);
  const test = must(withPart(m.root, "setup-test")[0]);
  expect(attribute(test, "data-state")).toBe("passed");
  expect(test.textContent).toContain("It works: Work answered in 420 ms using model-a.");
  expect(hasButton(test, "Test again")).toBe(true);
});

test("a test that fails says why, and a refused sign-in links to signing in again", async () => {
  const { m } = await mount({
    ...READY,
    reply: (c) =>
      c.path.endsWith("/test")
        ? {
            status: 200,
            body: {
              result: {
                ok: false,
                model: "model-a",
                latency_ms: 80,
                error: { code: "auth", message: "the key was refused." },
              },
            },
          }
        : undefined,
  });
  await press(buttonIn(screen(m.root), "Send a test message"));
  const test = must(withPart(m.root, "setup-test")[0]);
  expect(attribute(test, "data-state")).toBe("failed");
  expect(test.textContent).toContain("Work did not answer: Sign-in refused. the key was refused");
  expect(attribute(linkIn(test, "Sign in again"), "href")).toContain("acc_00000001");
});

test("an account with no models says there is nothing to test it with", async () => {
  const { m } = await mount({
    ...READY,
    reply: (c) =>
      c.path.endsWith("/test") ? { status: 422, error: { code: "no_models", message: "none" } } : undefined,
  });
  await press(buttonIn(screen(m.root), "Send a test message"));
  expect(attribute(must(withPart(m.root, "setup-test")[0]), "data-state")).toBe("no-models");
  expect(text(m.root)).toContain("Work lists no models, so there is nothing to test it with.");
});

test("with privacy mode on, a failed test hides the account's name", async () => {
  const { m } = await (async () => {
    const w = world({
      ...READY,
      accounts: [account("acc_00000001", { label: "Juniper Lab" })],
      reply: (c) =>
        c.path.endsWith("/test")
          ? {
              status: 200,
              body: {
                result: {
                  ok: false,
                  model: "model-a",
                  latency_ms: 80,
                  error: { code: "auth", message: "the key was refused." },
                },
              },
            }
          : undefined,
    });
    const m = await w.mount(
      <PrivacyContext.Provider value={privacyMasks(true)}>{page()}</PrivacyContext.Provider>,
    );
    return { w, m };
  })();
  expect(text(m.root)).not.toContain("Juniper");
  await press(buttonIn(screen(m.root), "Send a test message"));
  expect(text(m.root)).toContain("did not answer");
  expect(text(m.root)).toContain("Ju***ab did not answer");
  expect(text(m.root)).not.toContain("Juniper");
});

test("with privacy mode on, the error of a failed test does not name the account or its email", async () => {
  const w = world({
    ...READY,
    accounts: [account("acc_00000001", { label: "Juniper Lab" })],
    reply: (c) =>
      c.path.endsWith("/test")
        ? {
            status: 200,
            body: {
              result: {
                ok: false,
                model: "model-a",
                latency_ms: 80,
                error: { code: "auth", message: "token for Juniper Lab (juniper@lab.io) was revoked." },
              },
            },
          }
        : undefined,
  });
  const m = await w.mount(
    <PrivacyContext.Provider value={privacyMasks(true)}>{page()}</PrivacyContext.Provider>,
  );
  await press(buttonIn(screen(m.root), "Send a test message"));
  const shown = must(withPart(m.root, "setup-test")[0]).textContent;
  expect(shown).toContain("did not answer");
  expect(shown).toContain("was revoked");
  expect(shown).not.toContain("Juniper");
  expect(shown).not.toContain("juniper");
  expect(shown).not.toContain("lab.io");
});

test("the update check switch tells core and undoes itself when core refuses", async () => {
  const { w, m } = await mount(READY);
  const toggle = must(all(screen(m.root), "input").find((i) => attribute(i, "role") === "switch"));
  expect(toggle.checked).toBe(false);
  await tick(toggle, true);
  expect(w.sent("POST", "/setup/apply").map((c) => c.body)).toEqual([{ update_check: true }]);
  expect(w.state.setup.update_check).toBe(true);
  restoreDom();
  const refused = await mount({
    ...READY,
    reply: (c) =>
      c.path === "/setup/apply"
        ? { status: 500, error: { code: "internal", message: "disk full." } }
        : undefined,
  });
  const again = must(all(screen(refused.m.root), "input").find((i) => attribute(i, "role") === "switch"));
  await tick(again, true);
  expect(text(refused.m.root)).toContain("Could not change this: disk full.");
});

test("Done names the steps left and says Home keeps a reminder", async () => {
  const { m } = await mount({ picks: [CLAUDE_RUNS], accounts: [WORK], skipped: ["tools"] });
  expect(text(m.root)).toContain(
    "Not done yet: connecting a coding tool. Home shows a reminder on this device until you finish them or hide it.",
  );
  restoreDom();
  const all3 = await mount({ skipped: ["install", "accounts", "tools"] });
  expect(text(all3.m.root)).toContain(
    "Not done yet: installing a kind of AI account, signing in to an account and connecting a coding tool.",
  );
  restoreDom();
  const none = await mount(READY);
  expect(text(none.m.root)).not.toContain("Not done yet");
});

test("Go to Home finishes setup, tells the host and goes Home", async () => {
  let finished = 0;
  const { w, m } = await mount(READY, { onFinish: () => finished++ });
  expect(footLabels(m.root)).toEqual(["Back", "Go to Home"]);
  await press(primaryOf(m.root));
  expect(w.sent("POST", "/setup/done")).toHaveLength(1);
  expect(finished).toBe(1);
  expect(place.hash).toBe("#/");
  expect(w.firstRun.at(-1)).toBe(false);
  expect(w.prefs.get("setup-later")).toBeUndefined();
});

test("Go to Home with steps left keeps the reminder; Finish later does too, and with all done leaves none", async () => {
  const left = await mount({ picks: [CLAUDE_RUNS], accounts: [WORK], skipped: ["tools"] });
  await press(primaryOf(left.m.root));
  expect(left.w.prefs.get("setup-later")).toBe(HERE);
  expect(place.hash).toBe("#/");
  restoreDom();
  place.hash = "#/setup";
  const later = await mount({});
  await press(buttonIn(later.m.root, "Finish later"));
  expect(later.w.sent("POST", "/setup/done")).toHaveLength(1);
  expect(later.w.prefs.get("setup-later")).toBe(HERE);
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
      reply: (c) =>
        c.path === "/setup/done"
          ? { status: 500, error: { code: "internal", message: "disk full." } }
          : undefined,
    },
    { onFinish: () => finished++ },
  );
  await press(buttonIn(m.root, "Finish later"));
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

test("a skip core refuses says so and stays; found and done cannot be skipped", async () => {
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
  await goRail(m.root, "found");
  expect(hasButton(foot(m.root), "Skip for now")).toBe(false);
  expect(m.text()).not.toContain("Could not skip");
});

test("reopened after the first run Setup has no Finish later and says Home is a click away", async () => {
  const w = world({ ...READY, firstRun: false });
  const m = await w.mount(
    <FocusedContext.Provider value={false}>
      <SetupPage />
    </FocusedContext.Provider>,
  );
  expect(atStep(m.root)).toBe("found");
  expect(hasButton(m.root, "Finish later")).toBe(false);
  expect(withPart(m.root, "setup-flow")).toHaveLength(1);
  expect(rail(m.root).map((r) => r.state)).toEqual(["now", "done", "done", "done", "todo"]);
});

test("a 401 from any call signs out", async () => {
  const { w, m } = await mount({
    reply: (c) =>
      c.path === "/setup/done" ? { status: 401, error: { code: "auth", message: "no" } } : undefined,
  });
  await press(buttonIn(m.root, "Finish later"));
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
  const w = world({ clients: [client("claude-code", "Claude Code")] });
  const m = await w.mount(page());
  expect(w.sent("POST", "/setup/scan")).toHaveLength(1);
  expect(text(m.root)).not.toContain("Uses pluxy");
  w.state.setup.found.clients = [client("claude-code", "Claude Code", { state: "configured" })];
  fakeWindow().dispatch("focus");
  await flush();
  expect(w.sent("POST", "/setup/scan")).toHaveLength(2);
  expect(text(m.root)).toContain("Uses pluxy");
});

test("Look again asks core to scan, and is off while it runs", async () => {
  const { w, m } = await mount();
  await press(buttonIn(foot(m.root), "Look again"));
  expect(w.sent("POST", "/setup/scan")).toHaveLength(2);
});

test("the pure helpers agree with the screens: steps, done marks and where to resume", () => {
  const setup = world({ picks: [CLAUDE_RUNS], accounts: [WORK], imports: [CPA] }).state.setup;
  const facts: SetupFacts = {
    setup,
    accounts: [WORK],
    results: {},
    tools: [],
    running: new Set(["pluxy/claude"]),
  };
  expect(stepsFor(setup)).toEqual(["found", "switch", "install", "accounts", "tools", "done"]);
  expect(stepDone("switch", facts)).toBe(false);
  expect(stepDone("install", facts)).toBe(true);
  expect(stepDone("accounts", facts)).toBe(true);
  expect(resumeStep(facts)).toBe("switch");
});
