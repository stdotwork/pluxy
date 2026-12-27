import { afterEach, expect, jest, test } from "bun:test";
import type { TailscaleActionPlan, TailscaleStatus } from "../src/host";
import { TailscaleSetup } from "../src/tailscaleSetup";
import { all, type FakeNode, restoreDom, settle } from "./fakeDom";
import { type Handlers, mount } from "./pageMount";

afterEach(() => {
  jest.useRealTimers();
  restoreDom();
  Reflect.deleteProperty(globalThis, "location");
});

const stopped: TailscaleStatus = {
  state: "logged_out",
  message: "Tailscale is not signed in.",
  next: { kind: "action", label: "Sign in", action: "sign_in", consent: true },
  magic_dns: false,
  https: false,
  peers: [],
};

async function open(status: unknown, more: Handlers = {}) {
  let refreshed = 0;
  const m = await mount(<TailscaleSetup refresh={() => refreshed++} />, {
    tailscale_status: status,
    ...more,
  });
  return { ...m, refreshed: () => refreshed };
}

test("with Tailscale running, the app adds nothing to Remote access", async () => {
  const m = await open({ ...stopped, state: "running", message: "Tailscale is running.", next: undefined });
  expect(m.text()).toBe("");
});

test("when Tailscale is not ready, its own message and the command to copy show", async () => {
  const m = await open({
    ...stopped,
    state: "not_running",
    message: "Tailscale is installed, but its service is not running.",
    next: { kind: "command", label: "Copy the command", command: "sudo systemctl enable --now tailscaled" },
  });
  expect(m.text()).toContain("Tailscale on this computer");
  expect(m.text()).toContain("Tailscale is installed, but its service is not running.");
  expect(m.text()).toContain("sudo systemctl enable --now tailscaled");
  expect(m.attr(m.button("Copy"), "aria-label")).toBe("Copy the command");
});

test("a Tailscale action shows what it will do and runs only after the confirm, with the preview's plan", async () => {
  const plan: TailscaleActionPlan = {
    action: "sign_in",
    plan: "plan-7",
    steps: ["Ask Tailscale for a sign-in page."],
    commands: ["tailscale up"],
    status: stopped,
  };
  const signedOut: TailscaleStatus = {
    ...stopped,
    login_url: "https://login.tailscale.com/a/abc",
    next: undefined,
  };
  jest.useFakeTimers();
  let status = stopped;
  const m = await open(() => status, { tailscale_action_preview: plan, tailscale_action_run: signedOut });
  await m.click("Sign in");
  expect(m.commands("tailscale_action_preview")).toEqual([{ action: "sign_in" }]);
  expect(m.commands("tailscale_action_run")).toEqual([]);
  expect(m.text()).toContain("Ask Tailscale for a sign-in page.");
  expect(m.text()).toContain("tailscale up");
  await m.click("Cancel");
  expect(m.text()).not.toContain("Ask Tailscale for a sign-in page.");
  await m.click("Sign in");
  expect(all(m.root, "button").filter((b) => b.textContent === "Sign in")).toHaveLength(1);
  await m.click("Sign in");
  expect(m.commands("tailscale_action_run")).toEqual([{ action: "sign_in", plan: "plan-7" }]);
  expect(m.refreshed()).toBe(1);
  const link = all(m.root, "a").find((a) => a.textContent === "Sign in") as FakeNode;
  expect(m.attr(link, "href")).toBe("https://login.tailscale.com/a/abc");
  status = { ...stopped, state: "running", message: "Tailscale is running.", next: undefined };
  jest.advanceTimersByTime(5000);
  await settle();
  expect(m.commands("tailscale_status")).toHaveLength(3);
  expect(m.text()).toBe("");
  status = stopped;
  jest.advanceTimersByTime(5000);
  await settle();
  expect(m.has("Sign in")).toBe(true);
  expect(all(m.root, "a")).toHaveLength(0);
});

test("a problem from running the action is shown with its next step", async () => {
  const m = await open(stopped, {
    tailscale_action_preview: {
      action: "sign_in",
      plan: "plan-1",
      steps: ["Sign in."],
      commands: [],
      status: stopped,
    },
    tailscale_action_run: () =>
      Promise.reject({
        code: "not_operator",
        message: "Tailscale on this computer lets only an administrator change it.",
        next: { kind: "command", label: "Copy the command", command: "sudo tailscale set --operator=$USER" },
      }),
  });
  await m.click("Sign in");
  const confirm = all(m.root, "button").filter((b) => b.textContent === "Sign in");
  await m.fire(confirm[confirm.length - 1] as FakeNode, "click");
  expect(m.text()).toContain("Tailscale on this computer lets only an administrator change it.");
  expect(m.text()).toContain("sudo tailscale set --operator=$USER");
});

test("a problem in the preview is shown and nothing runs", async () => {
  const m = await open(stopped, {
    tailscale_action_preview: {
      action: "sign_in",
      steps: [],
      commands: [],
      status: stopped,
      problem: {
        code: "no_answer",
        message: "Tailscale did not finish in time. Look at Tailscale, then try again.",
      },
    },
  });
  await m.click("Sign in");
  expect(m.text()).toContain("Tailscale did not finish in time.");
  expect(m.commands("tailscale_action_run")).toEqual([]);
});

test("opening the Tailscale app needs no confirm, and reads Tailscale and the page again after", async () => {
  const openApp: TailscaleStatus = {
    ...stopped,
    state: "not_running",
    message: "Tailscale is installed but not running. Open Tailscale to start it.",
    next: { kind: "action", label: "Open Tailscale", action: "open_tailscale", consent: false },
  };
  const m = await open(openApp, {
    tailscale_action_preview: {
      action: "open_tailscale",
      plan: "plan-2",
      steps: ["Open Tailscale."],
      commands: [],
      status: openApp,
    },
    tailscale_action_run: { ...openApp, state: "running" },
  });
  await m.click("Open Tailscale");
  expect(m.commands("tailscale_action_run")).toEqual([{ action: "open_tailscale", plan: "plan-2" }]);
  expect(m.commands("tailscale_status")).toHaveLength(2);
  expect(m.refreshed()).toBe(1);
});
