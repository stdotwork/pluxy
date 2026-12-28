import { afterEach, beforeEach, expect, test } from "bun:test";
import type { ImportReport, SetupImport, SwitchReport } from "../kit/api";
import { FocusedContext } from "../kit/focus";
import type { Reply } from "../kit/host";
import { SetupPage } from "../kit/pages/setup";
import { across, addressWords, localTime, needCounts, panelAt, servesPage } from "../kit/pages/setupImport";
import { PrivacyContext, privacyMasks } from "../kit/privacy";
import { all, type FakeNode, fakeWindow, restoreDom } from "./fakeDom";
import {
  attribute,
  buttonIn,
  type Call,
  flush,
  hasButton,
  IMPORT,
  must,
  press,
  SEEN_VERSION,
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

const PAGE = "http://127.0.0.1:8330";

const CPA: SetupImport = { ...IMPORT, address: "127.0.0.1:8317", running: { pid: 4242 } };
const SWITCHED: SetupImport = {
  ...IMPORT,
  address: "127.0.0.1:8317",
  switched: { at: "2026-11-20T10:30:00Z", address: "127.0.0.1:8317", before: "127.0.0.1:8330" },
};

const REPORT: ImportReport = {
  dry_run: true,
  brought: [
    { what: "auth file", name: "claude-a.json", as: "pluxy/claude account claude-a" },
    { what: "auth file", name: "claude-b.json", as: "pluxy/claude account claude-b" },
    { what: "claude-api-key[0]", as: "pluxy/claude account claude-key-1" },
    { what: "access.api-keys", as: "2 client keys" },
    { what: "routing.strategy" },
  ],
  changed: [{ what: "server.port", why: "listen cannot change while pluxy runs" }],
  not_brought: [{ what: "auth file", name: "qwen-a.json", why: "no extension takes it" }],
  needs: [{ pick: "pluxy/claude", why: "3 accounts need it" }],
};

function plan(dry: boolean): SwitchReport {
  const status = dry ? "would" : "done";
  return {
    dry_run: dry,
    done: !dry,
    address: "127.0.0.1:8317",
    import: { ...REPORT, dry_run: dry, needs: dry ? REPORT.needs : [] },
    steps: [
      { what: "install pluxy/claude", status, detail: "3 accounts need it" },
      { what: "stop CLIProxyAPI", status, detail: "cli-proxy-api (PID 4242)" },
      { what: "import", status, detail: "5 brought, 1 set differently, 1 left out" },
      {
        what: "answer on 127.0.0.1:8317",
        status,
        detail: "where CLIProxyAPI answered, so tools set up for it reach pluxy",
      },
    ],
    advice: ["pluxy stops when this computer restarts. To keep it running, run: pluxy service install"],
  };
}

function backPlan(dry: boolean, address = "127.0.0.1:8330"): SwitchReport {
  const status = dry ? "would" : "done";
  return {
    dry_run: dry,
    done: !dry,
    address,
    steps: [
      { what: `answer on ${address} again`, status, detail: "and leave 127.0.0.1:8317 to CLIProxyAPI" },
      {
        what: "turn off the accounts that share a sign-in with CLIProxyAPI",
        status,
        detail: "claude-work: so pluxy and CLIProxyAPI never renew the same sign-in",
      },
      {
        what: "hand the sign-ins back to CLIProxyAPI",
        status,
        detail: "1 of 1 auth files get the sign-in pluxy renewed since; the rest are as pluxy found them",
      },
      { what: "start CLIProxyAPI", status, detail: "/usr/bin/cli-proxy-api -config c.yaml in /home/u" },
    ],
    advice: [],
  };
}

type Answer = (call: Call, dry: boolean) => Reply<unknown> | Promise<Reply<unknown>> | undefined;

const SWITCH_PATHS = ["/setup/switch", "/setup/switch/back", "/setup/import"];

function switching(found: SetupImport, answer: Answer, more: Parameters<typeof world>[0] = {}) {
  return world({
    address: PAGE,
    ...more,
    imports: [found],
    reply: (c) => {
      if (!SWITCH_PATHS.includes(c.path)) return more.reply?.(c);
      return answer(c, (c.body as { dry_run: boolean }).dry_run);
    },
  });
}

type Root = FakeNode;

const step = (root: Root) => must(withPart(root, "setup-switch")[0]);
const state = (root: Root) => attribute(step(root), "data-state");
const foot = (root: Root) => must(withPart(step(root), "setup-foot")[0]);
const footButtons = (root: Root) => all(foot(root), "button").map((b) => b.textContent);
const steps = (root: Root) =>
  all(step(root), "li").filter((li) => attribute(li, "data-status") !== undefined);
const sentTo = (w: ReturnType<typeof world>, path: string) =>
  w.sent("POST", path).map((c) => c.body as { dry_run: boolean });
const card = (root: Root, mode: string) =>
  must(withPart(step(root), "setup-switch-card").find((c) => attribute(c, "data-mode") === mode));
const radio = (root: Root, mode: string) => must(all(card(root, mode), "input")[0]);
const checked = (root: Root) =>
  withPart(step(root), "setup-switch-card")
    .filter((c) => must(all(c, "input")[0]).checked)
    .map((c) => attribute(c, "data-mode"));

async function openSwitch(root: Root) {
  const rail = must(withPart(root, "setup-rail")[0]);
  const item = must(all(rail, "li").find((li) => attribute(li, "data-step") === "switch"));
  await press(must(all(item, "button")[0]));
}

async function mountAt(found: SetupImport, answer: Answer, more: Parameters<typeof world>[0] = {}) {
  const w = switching(found, answer, more);
  const m = await w.mount(<SetupPage />);
  await openSwitch(m.root);
  return { w, m };
}

const pickSwitch = async (m: { root: Root }) => tick(radio(m.root, "switch"), true);
const pickCopy = async (m: { root: Root }) => tick(radio(m.root, "copy"), true);

const copyReport = (dry: boolean, more: Partial<ImportReport> = {}): ImportReport => ({
  ...REPORT,
  dry_run: dry,
  ...more,
});

test("the offer explains what CLIProxyAPI is, says whether it runs, and has two cards with nothing picked", async () => {
  const { m } = await mountAt(CPA, () => undefined);
  expect(state(m.root)).toBe("offer");
  const text = step(m.root).textContent;
  expect(text).toContain("Switch from CLIProxyAPI?");
  expect(text).toContain(
    "CLIProxyAPI is another program that does the same job as pluxy. It is set up on this computer, with 3 accounts. It is running now, at 127.0.0.1:8317.",
  );
  expect(card(m.root, "switch").textContent).toContain("Switch to pluxy");
  expect(card(m.root, "switch").textContent).toContain("Usual choice");
  expect(card(m.root, "switch").textContent).toContain(
    "pluxy brings across its accounts, keys and settings, stops CLIProxyAPI and answers at 127.0.0.1:8317 instead. Tools set up for CLIProxyAPI keep working with no change. You can switch back.",
  );
  expect(card(m.root, "copy").textContent).toContain("Copy accounts, keys and settings");
  expect(card(m.root, "copy").textContent).toContain(
    "CLIProxyAPI keeps running unchanged. If both programs renew the same sign-in, one can sign the other out.",
  );
  expect(checked(m.root)).toEqual([]);
  expect(footButtons(m.root)).toEqual(["Skip for now"]);
  expect(text).not.toContain("Preview");
});

test("a stopped setup, one on every address, one an app runs and a remote core are each said plainly", async () => {
  const cases: [SetupImport, string, string, boolean?][] = [
    [
      { ...IMPORT, address: ":8317" },
      "with 3 accounts. It is not running right now.",
      "answers at port 8317 on every network address, where CLIProxyAPI did",
    ],
    [
      { ...CPA, running: { pid: 7, app: "EasyCLIProxyAPI" } },
      "EasyCLIProxyAPI is running it now, at 127.0.0.1:8317.",
      "stops CLIProxyAPI",
    ],
    [{ ...CPA, accounts: 1 }, "with 1 account. It is running now", "stops CLIProxyAPI"],
  ];
  for (const [found, lead, explain] of cases) {
    const { m } = await mountAt(found, () => undefined);
    expect(step(m.root).textContent).toContain(lead);
    expect(step(m.root).textContent).toContain(explain);
    restoreDom();
    Object.defineProperty(globalThis, "location", { configurable: true, value: place });
  }
  const w = switching(CPA, () => undefined, { address: "http://192.168.1.4:8317" });
  const m = await w.mount(<SetupPage />);
  await openSwitch(m.root);
  expect(step(m.root).textContent).toContain("It is set up on the computer pluxy runs on, with 3 accounts.");
  expect(step(m.root).textContent).not.toContain("on this computer");
});

test("picking Switch to pluxy checks at once, and the preview replaces the explanation in plain words", async () => {
  const { w, m } = await mountAt(CPA, (_, dry) => ({ status: 200, body: plan(dry) }));
  await pickSwitch(m);
  expect(w.sent("POST", "/setup/switch")[0]?.body).toEqual({
    config: "~/.cli-proxy-api/config.yaml",
    auth_dir: "~/.cli-proxy-api/auths",
    dry_run: true,
  });
  expect(state(m.root)).toBe("preview");
  expect(checked(m.root)).toEqual(["switch"]);
  const text = step(m.root).textContent;
  expect(text).not.toContain("brings across its accounts, keys and settings, stops CLIProxyAPI");
  expect(text).toContain("Nothing changes until you press “Switch now”.");
  expect(text).toContain("What happens");
  expect(steps(m.root).map((li) => li.textContent)).toEqual([
    "Add Claude2 sign-ins and 1 API key use it",
    "Stop CLIProxyAPI",
    "Bring across its accounts, keys and settings",
    "pluxy answers at 127.0.0.1:8317, where CLIProxyAPI did",
  ]);
  expect(steps(m.root).map((li) => attribute(li, "data-status"))).toEqual([
    "would",
    "would",
    "would",
    "would",
  ]);
  const across = must(withPart(step(m.root), "setup-switch-across")[0]).textContent;
  expect(across).toContain("2 Claude sign-ins");
  expect(across).toContain("1 Claude API key");
  expect(across).toContain("2 keys your tools use to connect to pluxy");
  expect(across).toContain("2 settings");
  expect(across).toContain("1 item is left out. The full list says why.");
  expect(across).not.toContain("claude-api-key[0]");
  expect(text).not.toContain("pluxy service install");
  expect(text).not.toContain("cli-proxy-api (PID");
  expect(footButtons(m.root)).toEqual(["Skip for now", "Switch now"]);
  expect(buttonIn(foot(m.root), "Switch now").disabled).toBe(false);
  expect(w.sent("POST", "/setup/import")).toHaveLength(0);
});

test("every setting sits in a closed disclosure with the rows in three lists", async () => {
  const { m } = await mountAt(CPA, (_, dry) => ({ status: 200, body: plan(dry) }));
  await pickSwitch(m);
  const every = must(withPart(step(m.root), "setup-switch-every")[0]);
  expect(all(every, "summary").map((s) => s.textContent)).toEqual(["Show every setting (7)"]);
  expect(attribute(every, "open")).toBeUndefined();
  expect(all(every, "h4").map((h) => h.textContent)).toEqual([
    "Brought across (5)",
    "Set differently in pluxy (1)",
    "Left out (1)",
  ]);
  const rows = all(every, "li").map((li) => li.textContent);
  expect(rows).toContain("Sign-in file claude-a.json→ Claude account claude-a");
  expect(rows).toContain("API key→ Claude account claude-key-1");
  expect(rows).toContain("Keys your tools use→ 2 client keys");
  expect(rows).toContain("routing.strategy");
  expect(rows).toContain("server.portlisten cannot change while pluxy runs");
  expect(rows).toContain("Sign-in file qwen-a.jsonno extension takes it");
});

test("both choices wait for the config check and preview before a new choice is offered", async () => {
  const version = Promise.withResolvers<Reply<unknown>>();
  const preview = Promise.withResolvers<Reply<unknown>>();
  const { w, m } = await mountAt(
    CPA,
    (call) => (call.path === "/setup/switch" ? preview.promise : { status: 200, body: copyReport(true) }),
    {
      reply: (call) => (call.path === "/settings" ? version.promise : undefined),
    },
  );
  const locked = () => ["switch", "copy"].map((mode) => radio(m.root, mode).disabled);
  await pickSwitch(m);
  expect(state(m.root)).toBe("asking");
  expect(w.sent("POST", "/setup/switch")).toHaveLength(0);
  expect(locked()).toEqual([true, true]);
  expect(hasButton(step(m.root), "Back")).toBe(false);
  version.resolve({ status: 200, body: {}, etag: SEEN_VERSION });
  await flush();
  expect(w.sent("POST", "/setup/switch")).toHaveLength(1);
  expect(locked()).toEqual([true, true]);
  expect(hasButton(step(m.root), "Back")).toBe(false);
  preview.resolve({ status: 200, body: plan(true) });
  await flush();
  expect(locked()).toEqual([false, false]);
  await pickCopy(m);
  expect(checked(m.root)).toEqual(["copy"]);
  expect(sentTo(w, "/setup/import").map((b) => b.dry_run)).toEqual([true]);
});

test("changing the card runs the other preview, and nothing is sent that changes anything", async () => {
  const { w, m } = await mountAt(CPA, (c, dry) =>
    c.path === "/setup/import" ? { status: 200, body: copyReport(dry) } : { status: 200, body: plan(dry) },
  );
  await pickSwitch(m);
  await pickCopy(m);
  expect(state(m.root)).toBe("preview");
  expect(attribute(step(m.root), "data-mode")).toBe("copy");
  expect(checked(m.root)).toEqual(["copy"]);
  expect(sentTo(w, "/setup/switch").map((b) => b.dry_run)).toEqual([true]);
  expect(w.sent("POST", "/setup/import")[0]?.body).toEqual({
    config: "~/.cli-proxy-api/config.yaml",
    auth_dir: "~/.cli-proxy-api/auths",
    dry_run: true,
  });
  const text = step(m.root).textContent;
  expect(text).toContain("Copy its accounts, keys and settings into pluxy");
  expect(text).toContain("CLIProxyAPI is not stopped or changed.");
  expect(text).toContain(
    "CLIProxyAPI is still running. Where it and pluxy use the same sign-in, both renew it, and one signs the other out.",
  );
  expect(footButtons(m.root)).toEqual(["Skip for now", "Copy now"]);
});

test("Switch now shows progress, disables the controls, then says what is true now with the advice that still applies", async () => {
  let release: (() => void) | undefined;
  const w = switching(CPA, async (_, dry) => {
    if (dry) return { status: 200, body: plan(true) };
    await new Promise<void>((resolve) => {
      release = resolve;
    });
    w.state.setup.found.imports = [SWITCHED];
    return { status: 200, body: plan(false) };
  });
  const m = await w.mount(<SetupPage />);
  await openSwitch(m.root);
  await pickSwitch(m);
  const loadsBefore = w.sent("GET", "/setup").length;
  const pressing = press(buttonIn(foot(m.root), "Switch now"));
  await flush();
  expect(state(m.root)).toBe("running");
  expect(step(m.root).textContent).toContain("Switching… This can take up to half a minute.");
  expect(footButtons(m.root)).toEqual(["Switch now"]);
  expect(buttonIn(foot(m.root), "Switch now").disabled).toBe(true);
  expect(radio(m.root, "copy").disabled).toBe(true);
  release?.();
  await pressing;
  await flush();
  const [preview, done] = w.sent("POST", "/setup/switch").map((c) => c.body);
  expect(done).toEqual({ ...(preview as object), dry_run: false });
  expect(state(m.root)).toBe("done");
  const text = step(m.root).textContent;
  expect(text).toContain("Switched to pluxy");
  expect(text).toContain(
    "pluxy now answers at 127.0.0.1:8317, where CLIProxyAPI did. Tools set up for CLIProxyAPI reach pluxy with no change.",
  );
  expect(text).toContain("pluxy stops when this computer restarts.");
  expect(text).toContain("What came across");
  expect(text).toContain("2 Claude sign-ins");
  expect(w.sent("POST", "/setup/apply")).toHaveLength(0);
  expect(w.sent("GET", "/setup").length).toBeGreaterThan(loadsBefore);
  expect(w.changed.times).toBe(1);
  expect(footButtons(m.root)).toEqual(["Continue"]);
  expect(hasButton(step(m.root), "Switch back")).toBe(true);
  expect(text).toContain("Switching back gives CLIProxyAPI its address and its sign-ins again.");
});

test("a failed switch names the step, says what was put back and offers Try again", async () => {
  const failed: SwitchReport = {
    ...plan(false),
    done: false,
    steps: [
      { what: "stop CLIProxyAPI", status: "done", detail: "cli-proxy-api (PID 4242)" },
      { what: "import", status: "done", detail: "5 brought, 1 set differently, 1 left out" },
      {
        what: "answer on 127.0.0.1:8317",
        status: "failed",
        detail: "taking 127.0.0.1:8317: address already in use",
      },
      { what: "start CLIProxyAPI again", status: "undone", detail: "/usr/bin/cli-proxy-api in /home/u" },
    ],
    advice: [],
  };
  const { w, m } = await mountAt(CPA, (_, dry) => ({ status: 200, body: dry ? plan(true) : failed }));
  await pickSwitch(m);
  await press(buttonIn(foot(m.root), "Switch now"));
  expect(state(m.root)).toBe("failed");
  const text = step(m.root).textContent;
  expect(text).toContain("The switch did not finish");
  expect(text).toContain("“pluxy answers at 127.0.0.1:8317, where CLIProxyAPI did” failed.");
  expect(text).toContain("taking 127.0.0.1:8317: address already in use");
  expect(text).toContain("CLIProxyAPI was started again, so tools reach it as before.");
  expect(text).toContain("The accounts and settings it brought across stay in pluxy.");
  expect(text).not.toContain("Switched to pluxy");
  expect(steps(m.root).map((li) => attribute(li, "data-status"))).toEqual([
    "done",
    "done",
    "failed",
    "undone",
  ]);
  expect(steps(m.root)[2]?.textContent).toContain("Failed");
  expect(steps(m.root)[3]?.textContent).toContain("Put back");
  expect(footButtons(m.root)).toEqual(["Cancel", "Skip for now", "Try again"]);
  await press(buttonIn(foot(m.root), "Try again"));
  expect(sentTo(w, "/setup/switch").map((b) => b.dry_run)).toEqual([true, false, true]);
  expect(state(m.root)).toBe("preview");
});

test("a failed restart after a failed switch tells the person to start CLIProxyAPI", async () => {
  const failed: SwitchReport = {
    ...plan(false),
    done: false,
    steps: [
      { what: "stop CLIProxyAPI", status: "done", detail: "cli-proxy-api (PID 4242)" },
      { what: "answer on 127.0.0.1:8317", status: "failed", detail: "pluxy does not answer" },
      { what: "start CLIProxyAPI again", status: "failed", detail: "exec: no such file." },
    ],
  };
  const { m } = await mountAt(CPA, (_, dry) => ({ status: 200, body: dry ? plan(true) : failed }));
  await pickSwitch(m);
  await press(buttonIn(foot(m.root), "Switch now"));
  expect(step(m.root).textContent).toContain(
    "pluxy could not start CLIProxyAPI again: exec: no such file. Start it yourself so tools reach it.",
  );
  expect(step(m.root).textContent).not.toContain("stay in pluxy");
});

test("only copying sends the import, installs what the copied accounts need and says what the count is", async () => {
  const w = switching(CPA, (c, dry) =>
    c.path === "/setup/import" ? { status: 200, body: copyReport(dry) } : undefined,
  );
  const m = await w.mount(<SetupPage />);
  await openSwitch(m.root);
  await pickCopy(m);
  expect(w.sent("POST", "/setup/switch")).toHaveLength(0);
  await press(buttonIn(foot(m.root), "Copy now"));
  expect(sentTo(w, "/setup/import").map((b) => b.dry_run)).toEqual([true, false]);
  expect(state(m.root)).toBe("done");
  const text = step(m.root).textContent;
  expect(text).toContain("Copied");
  expect(text).toContain("CLIProxyAPI is as it was.");
  expect(text).toContain("2 sign-ins and 1 API key use Claude.");
  expect(text).toContain("CLIProxyAPI is still running.");
  expect(w.sent("POST", "/setup/apply").map((c) => c.body)).toEqual([{ picks: ["pluxy/claude"] }]);
  expect(w.changed.times).toBe(1);
});

test("a copy whose accounts pluxy could not get ready says so and why, and the next step turns them on", async () => {
  const w = switching(
    CPA,
    (c, dry) => (c.path === "/setup/import" ? { status: 200, body: copyReport(dry) } : undefined),
    {
      reply: (c) =>
        c.path === "/setup/apply"
          ? {
              status: 200,
              body: { results: [{ id: "pluxy/claude", status: "error", error: "fetch failed" }] },
            }
          : undefined,
    },
  );
  const m = await w.mount(<SetupPage />);
  await openSwitch(m.root);
  await pickCopy(m);
  await press(buttonIn(foot(m.root), "Copy now"));
  expect(state(m.root)).toBe("done");
  expect(step(m.root).textContent).toContain(
    "pluxy could not turn on Claude, so its accounts take no requests yet. Turn it on in the next step. fetch failed",
  );
});

test("an account kind this pluxy does not offer is said, with a way to Extensions", async () => {
  const w = switching(CPA, (c, dry) =>
    c.path === "/setup/import"
      ? {
          status: 200,
          body: copyReport(dry, { needs: [{ pick: "pluxy/qwen", why: "1 account needs it" }] }),
        }
      : undefined,
  );
  const m = await w.mount(<SetupPage />);
  await openSwitch(m.root);
  await pickCopy(m);
  await press(buttonIn(foot(m.root), "Copy now"));
  const text = step(m.root).textContent;
  expect(text).toContain("This pluxy does not offer Qwen, so the accounts that need it cannot be used yet.");
  expect(w.sent("POST", "/setup/apply")).toHaveLength(0);
  expect(all(step(m.root), "a").map((a) => a.textContent)).toContain("Open Extensions");
});

test("one account of each kind is counted in the singular", () => {
  const report = copyReport(true, {
    brought: [{ what: "auth file", name: "a.json", as: "pluxy/claude account a" }],
    changed: [],
    not_brought: [],
  });
  expect(needCounts(report, { pick: "pluxy/claude", why: "1 account needs it" })).toEqual({
    signIns: 1,
    apiKeys: 0,
    total: 1,
  });
  expect(needCounts(REPORT, { pick: "pluxy/claude", why: "3 accounts need it" })).toEqual({
    signIns: 2,
    apiKeys: 1,
    total: 3,
  });
  expect(needCounts(REPORT, { pick: "pluxy/gemini", why: "2 accounts need it" })).toEqual({
    signIns: 0,
    apiKeys: 0,
    total: 2,
  });
  expect(across(REPORT)).toEqual({
    signIns: [["pluxy/claude", 2]],
    apiKeys: [["pluxy/claude", 1]],
    clientKeys: 2,
    settings: 2,
    leftOut: 1,
    total: 7,
  });
});

test("already switched says so in one line with the time in the local zone and offers Continue and Switch back", async () => {
  const { m } = await mountAt(SWITCHED, () => undefined);
  expect(state(m.root)).toBe("switched");
  const text = step(m.root).textContent;
  const when = localTime("2026-11-20T10:30:00Z");
  const parts = new Intl.DateTimeFormat(undefined, {
    year: "numeric",
    month: "short",
    day: "numeric",
    hour: "numeric",
    minute: "2-digit",
    timeZoneName: "short",
  }).formatToParts(new Date("2026-11-20T10:30:00Z"));
  expect(parts.find((p) => p.type === "timeZoneName")?.value).toBeTruthy();
  expect(text).toContain(
    `Since ${when}, pluxy answers at 127.0.0.1:8317 in CLIProxyAPI's place, so tools set up for CLIProxyAPI reach pluxy with no change.`,
  );
  expect(when).toContain(parts.find((p) => p.type === "timeZoneName")?.value ?? "?");
  expect(text).toContain("Switching back gives CLIProxyAPI its address and its sign-ins again.");
  expect(footButtons(m.root)).toEqual(["Continue"]);
  expect(hasButton(step(m.root), "Switch back")).toBe(true);
  expect(all(step(m.root), "input")).toHaveLength(0);
});

test("Switch back previews in the right direction, then says where each answers and what happened to the shared accounts", async () => {
  const w = switching(SWITCHED, (_, dry) => {
    if (!dry) w.state.setup.found.imports = [{ ...SWITCHED, switched: undefined }];
    return { status: 200, body: backPlan(dry) };
  });
  const m = await w.mount(<SetupPage />);
  await openSwitch(m.root);
  await press(buttonIn(step(m.root), "Switch back"));
  expect(sentTo(w, "/setup/switch/back")).toEqual([{ dry_run: true }]);
  expect(state(m.root)).toBe("back-preview");
  const text = step(m.root).textContent;
  expect(text).toContain("Switch back to CLIProxyAPI?");
  expect(steps(m.root).map((li) => li.textContent)).toEqual([
    "CLIProxyAPI answers at 127.0.0.1:8317 again; pluxy moves to 127.0.0.1:8330",
    "Turn off 1 account in pluxy that shares a sign-in with CLIProxyAPIThey stay in pluxy, only switched off, so the two never renew the same sign-in.",
    "Give CLIProxyAPI the newest sign-ins pluxy has renewed",
    "Start CLIProxyAPI again",
  ]);
  expect(text).not.toContain("Answer on");
  expect(text).not.toContain("leave 127.0.0.1:8317 to");
  expect(text).not.toContain("This page is open at");
  expect(footButtons(m.root)).toEqual(["Cancel", "Skip for now", "Switch back now"]);
  await press(buttonIn(foot(m.root), "Switch back now"));
  expect(sentTo(w, "/setup/switch/back")).toEqual([{ dry_run: true }, { dry_run: false }]);
  expect(state(m.root)).toBe("back-done");
  const done = step(m.root).textContent;
  expect(done).toContain("CLIProxyAPI answers at 127.0.0.1:8317 again; pluxy moves to 127.0.0.1:8330.");
  expect(done).toContain("CLIProxyAPI is running again.");
  expect(done).toContain(
    "1 account that shares a sign-in with CLIProxyAPI is now off in pluxy, so the two never renew the same sign-in. It is still in pluxy: switching to pluxy again turns it back on.",
  );
  expect(done).toContain("All other accounts, keys and settings stay in pluxy as they are.");
  expect(w.changed.times).toBe(1);
});

test("Cancel in the switch back preview returns to the switched screen", async () => {
  const { m } = await mountAt(SWITCHED, (_, dry) => ({ status: 200, body: backPlan(dry) }));
  await press(buttonIn(step(m.root), "Switch back"));
  await press(buttonIn(foot(m.root), "Cancel"));
  expect(state(m.root)).toBe("switched");
});

test("a failed switch back says which step failed and what was put back", async () => {
  const failed: SwitchReport = {
    ...backPlan(false),
    done: false,
    steps: [
      {
        what: "answer on 127.0.0.1:8330 again",
        status: "done",
        detail: "and leave 127.0.0.1:8317 to CLIProxyAPI",
      },
      { what: "hand the sign-ins back to CLIProxyAPI", status: "failed", detail: "cannot write c.json" },
      {
        what: "answer on 127.0.0.1:8317 again",
        status: "undone",
        detail: "pluxy keeps CLIProxyAPI's place; switch back again once the failed step is fixed",
      },
    ],
  };
  const { m } = await mountAt(SWITCHED, (_, dry) => ({ status: 200, body: dry ? backPlan(true) : failed }));
  await press(buttonIn(step(m.root), "Switch back"));
  await press(buttonIn(foot(m.root), "Switch back now"));
  expect(state(m.root)).toBe("back-failed");
  const text = step(m.root).textContent;
  expect(text).toContain("Switching back did not finish");
  expect(text).toContain("“Give CLIProxyAPI the newest sign-ins pluxy has renewed” failed.");
  expect(text).toContain("cannot write c.json");
  expect(steps(m.root)[2]?.textContent).toContain("pluxy answers at 127.0.0.1:8317 again");
  expect(steps(m.root)[2]?.textContent).toContain("Put back");
  expect(hasButton(foot(m.root), "Try again")).toBe(true);
});

test("a refusal shows core's own words, and Check again looks at the computer again before previewing", async () => {
  const message =
    "CLIProxyAPI runs as the system service cliproxyapi.service, which only an administrator can stop: run sudo systemctl disable --now cliproxyapi.service, then switch again";
  let fixed = false;
  const { w, m } = await mountAt(CPA, (_, dry) =>
    fixed ? { status: 200, body: plan(dry) } : { status: 409, error: { code: "conflict", message } },
  );
  await pickSwitch(m);
  expect(state(m.root)).toBe("refused");
  expect(all(step(m.root), "p").find((p) => attribute(p, "role") === "alert")?.textContent).toBe(
    `${message}. Nothing changed.`,
  );
  expect(checked(m.root)).toEqual(["switch"]);
  fixed = true;
  const scans = w.sent("POST", "/setup/scan").length;
  await press(buttonIn(foot(m.root), "Check again"));
  expect(w.sent("POST", "/setup/scan").length).toBe(scans + 1);
  expect(state(m.root)).toBe("preview");
  expect(sentTo(w, "/setup/switch").map((b) => b.dry_run)).toEqual([true, true]);
});

test("the switch is sent with the config version read before its plan, and a stale one is refused with Check again", async () => {
  const message = "the config file changed since it was read (If-Match names another version); read it again";
  const { w, m } = await mountAt(CPA, (_, dry) =>
    dry ? { status: 200, body: plan(dry) } : { status: 412, error: { code: "conflict", message } },
  );
  await pickSwitch(m);
  expect(state(m.root)).toBe("preview");
  await press(buttonIn(foot(m.root), "Switch now"));
  expect(w.sent("POST", "/setup/switch").map((c) => c.ifMatch)).toEqual([undefined, SEEN_VERSION]);
  expect(state(m.root)).toBe("refused");
  expect(step(m.root).textContent).toContain(
    `${message[0]?.toUpperCase()}${message.slice(1)}. Nothing changed.`,
  );
  expect(hasButton(foot(m.root), "Check again")).toBe(true);
});

test("a refusal to an already switched setup clears once Check again finds it switched", async () => {
  const { w, m } = await mountAt(CPA, () => {
    w.state.setup.found.imports = [SWITCHED];
    return {
      status: 409,
      error: {
        code: "conflict",
        message: "pluxy already took over the CLIProxyAPI setup c.yaml on 127.0.0.1:8317; switch back first",
      },
    };
  });
  await pickSwitch(m);
  expect(step(m.root).textContent).toContain("switch back first. Nothing changed.");
  await press(buttonIn(foot(m.root), "Check again"));
  expect(state(m.root)).toBe("switched");
});

test("an older core without the switch says so and has no retry", async () => {
  const { m } = await mountAt(CPA, () => ({
    status: 404,
    error: { code: "not_found", message: "no such call" },
  }));
  await pickSwitch(m);
  expect(step(m.root).textContent).toContain(
    "This pluxy is too old to switch from here. Only copying still works.",
  );
  expect(footButtons(m.root)).toEqual(["Cancel", "Skip for now"]);
});

test("copy refusals keep their messages, and a 400 is tried again after looking again", async () => {
  let bad = true;
  const { w, m } = await mountAt(CPA, (_c, dry) =>
    bad
      ? { status: 400, error: { code: "invalid_request", message: "there is no auth folder at /x" } }
      : { status: 200, body: copyReport(dry) },
  );
  await pickCopy(m);
  expect(step(m.root).textContent).toContain(
    "Could not read the CLIProxyAPI setup: there is no auth folder at /x. Fix the file, then try again. Nothing changed.",
  );
  bad = false;
  await press(buttonIn(foot(m.root), "Try again"));
  expect(state(m.root)).toBe("preview");
  expect(sentTo(w, "/setup/import").map((b) => b.dry_run)).toEqual([true, true]);
});

test("a copy that this pluxy cannot take gives the command to run", async () => {
  const { m } = await mountAt(CPA, () => ({ status: 404, error: { code: "not_found", message: "no" } }));
  await pickCopy(m);
  expect(step(m.root).textContent).toContain("This pluxy is too old to copy from here.");
  expect(all(step(m.root), "summary").map((s) => s.textContent)).toEqual(["More details"]);
  expect(all(step(m.root), "pre")[0]?.textContent).toBe(
    "pluxy import cpa ~/.cli-proxy-api/config.yaml --auth-dir ~/.cli-proxy-api/auths",
  );
});

test("a lost reply to Switch now says it is not known whether it ran, and Refresh shows what core has", async () => {
  const { w, m } = await mountAt(CPA, (_, dry) => {
    if (dry) return { status: 200, body: plan(true) };
    w.state.setup.found.imports = [SWITCHED];
    return { status: 0 };
  });
  await pickSwitch(m);
  await press(buttonIn(foot(m.root), "Switch now"));
  expect(state(m.root)).toBe("lost");
  expect(step(m.root).textContent).toContain(
    "pluxy did not answer, so it is not known whether the switch ran. Press Refresh to see.",
  );
  await press(buttonIn(foot(m.root), "Refresh"));
  expect(state(m.root)).toBe("switched");
});

test("a lost reply to Copy now that left no record says the copy did not run", async () => {
  const { m } = await mountAt(CPA, (_, dry) =>
    dry ? { status: 200, body: copyReport(true) } : { status: 0 },
  );
  await pickCopy(m);
  await press(buttonIn(foot(m.root), "Copy now"));
  expect(step(m.root).textContent).toContain(
    "pluxy did not answer, so it is not known whether the copy ran. Press Refresh to see.",
  );
  await press(buttonIn(foot(m.root), "Refresh"));
  expect(state(m.root)).toBe("offer");
  expect(step(m.root).textContent).toContain("The copy did not run: pluxy has no record of it.");
});

test("an open preview stays through a scan that finds nothing new, and is cleared when CLIProxyAPI stops", async () => {
  let scans = 0;
  const w = world({
    address: PAGE,
    imports: [CPA],
    reply: (c) => {
      if (c.path === "/setup/scan") {
        scans++;
        w.state.setup.scanned_at = `2026-11-20T10:0${scans}:00Z`;
        return { status: 200, body: structuredClone(w.state.setup) };
      }
      if (c.path === "/setup/switch") return { status: 200, body: plan(true) };
      return undefined;
    },
  });
  const m = await w.mount(<SetupPage />);
  await openSwitch(m.root);
  await pickSwitch(m);
  fakeWindow().dispatch("focus");
  await flush();
  expect(state(m.root)).toBe("preview");
  w.state.setup.found.imports = [{ ...CPA, running: undefined }];
  fakeWindow().dispatch("focus");
  await flush();
  expect(state(m.root)).toBe("dropped");
  expect(step(m.root).textContent).toContain(
    "Something changed on this computer, so the preview was cleared. Preview again before switching.",
  );
  expect(hasButton(foot(m.root), "Switch now")).toBe(false);
  expect(hasButton(foot(m.root), "Preview again")).toBe(true);
});

test("a copy preview is cleared when setup looks again, and Preview again asks anew", async () => {
  let scans = 0;
  const w = world({
    address: PAGE,
    imports: [CPA],
    reply: (c) => {
      if (c.path === "/setup/scan") {
        scans++;
        w.state.setup.scanned_at = `2026-11-20T10:0${scans}:00Z`;
        return { status: 200, body: structuredClone(w.state.setup) };
      }
      if (c.path === "/setup/import") return { status: 200, body: copyReport(true) };
      return undefined;
    },
  });
  const m = await w.mount(<SetupPage />);
  await openSwitch(m.root);
  await pickCopy(m);
  expect(state(m.root)).toBe("preview");
  fakeWindow().dispatch("focus");
  await flush();
  expect(state(m.root)).toBe("dropped");
  expect(step(m.root).textContent).toContain(
    "Setup looked again, so the preview was cleared. Preview again before copying.",
  );
  await press(buttonIn(foot(m.root), "Preview again"));
  expect(state(m.root)).toBe("preview");
});

test("a page open at CLIProxyAPI's address is told before and after switching back where pluxy answers, as a link", async () => {
  const lost = switching(
    SWITCHED,
    (_, dry) => (dry ? { status: 200, body: backPlan(true) } : { status: 0 }),
    { address: "http://127.0.0.1:8317" },
  );
  const m = await lost.mount(<SetupPage />);
  await openSwitch(m.root);
  await press(buttonIn(step(m.root), "Switch back"));
  expect(step(m.root).textContent).toContain(
    "This page is open at 127.0.0.1:8317. Once pluxy leaves it, open pluxy at http://127.0.0.1:8330/panel/.",
  );
  await press(buttonIn(foot(m.root), "Switch back now"));
  const l = step(m.root);
  expect(l.textContent).toContain(
    "pluxy no longer answers at this page's address: switching back gave 127.0.0.1:8317 to CLIProxyAPI. Open pluxy at http://127.0.0.1:8330/panel/.",
  );
  expect(all(l, "a").map((a) => attribute(a, "href"))).toEqual(["http://127.0.0.1:8330/panel/"]);
  expect(l.textContent).not.toContain("not known");
  restoreDom();
  Object.defineProperty(globalThis, "location", { configurable: true, value: place });

  const moved = switching(SWITCHED, (_, dry) => ({ status: 200, body: backPlan(dry, "127.0.0.1:40001") }), {
    address: "http://localhost:8317",
  });
  const n = await moved.mount(<SetupPage />);
  await openSwitch(n.root);
  await press(buttonIn(step(n.root), "Switch back"));
  await press(buttonIn(foot(n.root), "Switch back now"));
  expect(step(n.root).textContent).toContain(
    "This page was open at 127.0.0.1:8317, where pluxy no longer answers. Open pluxy at http://127.0.0.1:40001/panel/.",
  );
});

test("a 401 during a preview or a run signs out instead of showing a message", async () => {
  const { w, m } = await mountAt(CPA, (_, dry) =>
    dry ? { status: 200, body: plan(true) } : { status: 401 },
  );
  await pickSwitch(m);
  await press(buttonIn(foot(m.root), "Switch now"));
  expect(w.signedOut.times).toBe(1);
});

test("with privacy on, the names in the list of every setting are masked, and shown with it off", async () => {
  const names = ["claude-a", "claude-b", "qwen-a"];
  const every = async (privacy: boolean) => {
    const w = switching(CPA, (_, dry) => ({ status: 200, body: plan(dry) }));
    const m = await w.mount(
      <PrivacyContext.Provider value={privacyMasks(privacy)}>
        <SetupPage />
      </PrivacyContext.Provider>,
    );
    await openSwitch(m.root);
    await pickSwitch(m);
    const list = must(withPart(step(m.root), "setup-switch-every")[0]).textContent;
    restoreDom();
    Object.defineProperty(globalThis, "location", { configurable: true, value: place });
    return list;
  };
  const open = await every(false);
  expect(open).toContain("Sign-in file");
  for (const name of names) expect(open).toContain(name);
  const hidden = await every(true);
  expect(hidden).toContain("Sign-in file");
  for (const name of names) expect(hidden).not.toContain(name);
});

const railButtons = (root: Root) => all(must(withPart(root, "setup-rail")[0]), "button");

test("while pluxy is asked for the switch preview or runs the switch, the rail is off; after the reply it works", async () => {
  let release: (() => void) | undefined;
  let hold = true;
  let ran = false;
  const w = switching(CPA, async (_, dry) => {
    if (hold) {
      await new Promise<void>((resolve) => {
        release = resolve;
      });
    }
    if (!dry) {
      ran = true;
      w.state.setup.found.imports = [SWITCHED];
    }
    return { status: 200, body: plan(dry) };
  });
  const m = await w.mount(
    <FocusedContext.Provider value={true}>
      <SetupPage />
    </FocusedContext.Provider>,
  );
  await openSwitch(m.root);
  expect(railButtons(m.root).every((b) => !b.disabled)).toBe(true);
  const asking = tick(radio(m.root, "switch"), true);
  await flush();
  expect(state(m.root)).toBe("asking");
  expect(railButtons(m.root).length).toBeGreaterThan(1);
  expect(railButtons(m.root).every((b) => b.disabled)).toBe(true);
  release?.();
  await asking;
  await flush();
  expect(state(m.root)).toBe("preview");
  expect(railButtons(m.root).every((b) => !b.disabled)).toBe(true);
  const running = press(buttonIn(foot(m.root), "Switch now"));
  await flush();
  expect(state(m.root)).toBe("running");
  expect(railButtons(m.root).every((b) => b.disabled)).toBe(true);
  hold = false;
  release?.();
  await running;
  await flush();
  expect(ran).toBe(true);
  expect(state(m.root)).toBe("done");
  expect(railButtons(m.root).every((b) => !b.disabled)).toBe(true);
});

test("addresses read as people say them, and the page link follows the page's own scheme and host", () => {
  expect(addressWords(":8317")).toBe("port 8317 on every network address");
  expect(addressWords("0.0.0.0:8317")).toBe("port 8317 on every network address");
  expect(addressWords("127.0.0.1:8317")).toBe("127.0.0.1:8317");
  expect(addressWords("127.0.0.1:0")).toBe("the address it used before");
  expect(servesPage("http://localhost:8317", "127.0.0.1:8317")).toBe(true);
  expect(servesPage("http://192.168.1.4:8317", ":8317")).toBe(true);
  expect(servesPage("http://127.0.0.1:8330", "127.0.0.1:8317")).toBe(false);
  expect(servesPage("http://192.168.1.4:8317", "127.0.0.1:8317")).toBe(false);
  expect(panelAt("https://box.lan:8317", ":8330")).toBe("https://box.lan:8330/panel/");
  expect(panelAt("http://127.0.0.1:8317", "[::1]:8330")).toBe("http://[::1]:8330/panel/");
  expect(panelAt("http://127.0.0.1:8317", "127.0.0.1:0")).toBeUndefined();
});
