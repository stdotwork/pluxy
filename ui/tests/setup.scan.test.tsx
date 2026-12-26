import { afterEach, beforeEach, expect, jest, test } from "bun:test";
import { act } from "preact/test-utils";
import { SetupPage } from "../kit/pages/setup";
import { fakeWindow, restoreDom } from "./fakeDom";
import {
  account,
  atStep,
  buttonIn,
  CLAUDE_CODE,
  CLAUDE_PICK,
  flush,
  hasButton,
  screen,
  world,
} from "./setupWorld";

const LOOKING = "Looking for coding tools on this computer…";
const NO_TOOL = { clients: [], accounts: [account("acc_1")], picks: [{ ...CLAUDE_PICK, installed: true }] };

beforeEach(() => {
  Object.defineProperty(globalThis, "location", { configurable: true, value: { hash: "#/setup" } });
});
afterEach(() => {
  restoreDom();
  Reflect.deleteProperty(globalThis, "location");
  if (jest.isFakeTimers()) {
    jest.clearAllTimers();
    jest.useRealTimers();
  }
});

async function advance(ms: number) {
  for (let done = 0; done < ms; done += 100) {
    await act(async () => {
      jest.advanceTimersByTime(100);
    });
    await flush();
  }
}

const reads = (w: ReturnType<typeof world>) => w.sent("GET", "/setup").length;

test("a pluxy that never scanned is asked to scan once, as the page opens", async () => {
  const w = world({ unscanned: true });
  await w.mount(<SetupPage />);
  expect(w.sent("POST", "/setup/scan")).toHaveLength(1);
});

test("a scan that is already running as the page opens is not followed by another", async () => {
  jest.useFakeTimers();
  const w = world({ scanning: true, clients: [] });
  await w.mount(<SetupPage />);
  w.state.setup.scanning = false;
  await advance(2000);
  expect(w.sent("POST", "/setup/scan")).toHaveLength(0);
});

test("a first scan that fails says so with Look again, and stops saying it is looking", async () => {
  let fail = true;
  const w = world({
    ...NO_TOOL,
    unscanned: true,
    reply: (c) =>
      c.path === "/setup/scan" && fail
        ? { status: 500, error: { code: "internal", message: "the scan broke" } }
        : undefined,
  });
  const m = await w.mount(<SetupPage />);
  expect(w.sent("POST", "/setup/scan")).toHaveLength(1);
  expect(m.text()).not.toContain(LOOKING);
  expect(m.text()).toContain("Could not look: the scan broke.");
  expect(m.text()).not.toContain("No coding tools found");
  fail = false;
  await act(async () => {
    buttonIn(m.root, "Look again").dispatchEvent(new Event("click"));
  });
  await flush();
  expect(w.sent("POST", "/setup/scan")).toHaveLength(2);
  expect(m.text()).not.toContain("Could not look");
});

test("Tools keeps the last result and a retry when a new scan fails", async () => {
  let fail = true;
  const w = world({
    ...NO_TOOL,
    clients: [CLAUDE_CODE],
    reply: (c) =>
      c.path === "/setup/scan" && fail
        ? { status: 500, error: { code: "internal", message: "the scan broke" } }
        : undefined,
  });
  const m = await w.mount(<SetupPage />);
  expect(screen(m.root).textContent).toContain("Claude Code");
  expect(m.text()).toContain("the scan broke");
  fail = false;
  w.state.setup.found.clients = [];
  await act(async () => {
    buttonIn(m.root, "Look again").dispatchEvent(new Event("click"));
  });
  await flush();
  expect(m.text()).not.toContain("the scan broke");
  expect(m.text()).toContain("No coding tools found");
});

test("while the first scan runs Tools says it is looking, reads every second, and shows what it found", async () => {
  jest.useFakeTimers();
  const w = world({ ...NO_TOOL, unscanned: true, scanning: true });
  const m = await w.mount(<SetupPage />);
  expect(m.text()).toContain(LOOKING);
  expect(w.sent("POST", "/setup/scan")).toHaveLength(0);
  expect(reads(w)).toBe(1);
  expect(atStep(m.root)).toBe("tools");
  expect(hasButton(m.root, "Look again")).toBe(false);
  await advance(1000);
  expect(reads(w)).toBe(2);
  w.state.setup.scanning = false;
  w.state.setup.scanned_at = "2026-11-20T10:00:00Z";
  w.state.setup.found.clients = [CLAUDE_CODE];
  await advance(1000);
  expect(reads(w)).toBe(3);
  expect(m.text()).not.toContain(LOOKING);
  expect(screen(m.root).textContent).toContain("Claude Code");
  expect(atStep(m.root)).toBe("tools");
  await advance(3000);
  expect(reads(w)).toBe(3);
});

test("a hidden page does not read while the scan runs", async () => {
  jest.useFakeTimers();
  const w = world({ unscanned: true, scanning: true });
  const m = await w.mount(<SetupPage />);
  (m.document as unknown as { visibilityState: string }).visibilityState = "hidden";
  await advance(3000);
  expect(reads(w)).toBe(1);
});

test("leaving while core scans stops the re-reads", async () => {
  jest.useFakeTimers();
  const w = world({ unscanned: true, scanning: true });
  const m = await w.mount(<SetupPage />);
  await advance(1000);
  expect(reads(w)).toBe(2);
  await m.unmount();
  await advance(3000);
  expect(reads(w)).toBe(2);
});

test("the accounts are read again on focus and when the page is shown again", async () => {
  const w = world({ picks: [{ ...CLAUDE_PICK, installed: true }] });
  const m = await w.mount(<SetupPage />);
  const before = w.sent("GET", "/accounts").length;
  expect(atStep(m.root)).toBe("accounts");
  expect(screen(m.root).textContent).not.toContain("1 account");
  w.state.accounts.push(account("acc_1"));
  fakeWindow().dispatch("focus");
  await flush();
  expect(w.sent("GET", "/accounts").length).toBe(before + 1);
  expect(screen(m.root).textContent).toContain("1 account");
  m.document.dispatch("visibilitychange");
  await flush();
  expect(w.sent("GET", "/accounts").length).toBe(before + 2);
});
