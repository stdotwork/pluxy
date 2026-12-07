import { afterEach, expect, setSystemTime, test } from "bun:test";
import { api } from "../../ui/kit/api";
import type { Host, Reply } from "../../ui/kit/host";
import { type Kit, KitContext } from "../../ui/kit/ui";
import type { ShareTailnet, ShareView, TailscaleActionPlan, TailscaleStatus } from "../src/host";
import { SharingPage } from "../src/sharing";
import { all, type FakeDocument, type FakeNode, restoreDom, settle } from "./fakeDom";
import { type Handlers, mount } from "./pageMount";

afterEach(() => {
  restoreDom();
  Reflect.deleteProperty(globalThis, "location");
});

const tailnet: ShareTailnet = { name: "example.com", machine: "desk", devices: 3, people: ["Alex", "Sam"] };
const url = "https://desk.example-tailnet.ts.net";

const stopped: TailscaleStatus = {
  state: "logged_out",
  message: "Tailscale is not signed in.",
  next: { kind: "action", label: "Sign in", action: "sign_in", consent: true },
  magic_dns: false,
  https: false,
  peers: [],
};

function page(remote = false) {
  const settingsAsked: string[] = [];
  const host = {
    call: async (method: string, path: string): Promise<Reply<unknown>> => {
      settingsAsked.push(`${method} ${path}`);
      return { status: 200, body: { management_allow_remote: remote } };
    },
    features: new Set(),
    signOut: () => {},
  } as unknown as Host;
  const kit = { host, api: api(host), unauthorized: () => {} } as unknown as Kit;
  return {
    settingsAsked,
    tree: (
      <KitContext.Provider value={kit}>
        <SharingPage />
      </KitContext.Provider>
    ),
  };
}

async function open(view: unknown, more: Handlers = {}, remote = false) {
  const p = page(remote);
  const m = await mount(p.tree, { share_get: view, ...more });
  return { ...m, settingsAsked: p.settingsAsked };
}

type Mounted = Awaited<ReturnType<typeof open>>;

function row(m: Mounted, name: string) {
  const found = all(m.root, "div")
    .filter((d) => m.attr(d, "data-part") === "setting-row")
    .find((d) => all(d, "span").find((s) => m.attr(s, "class") === "setting-name")?.textContent === name);
  if (!found) throw new Error(`no row ${name}`);
  return found;
}

const rowNames = (m: Mounted) =>
  all(m.root, "span")
    .filter((s) => m.attr(s, "class") === "setting-name")
    .map((s) => s.textContent);

const shareSwitch = (m: Mounted) => all(row(m, "Share on your tailnet"), "input")[0] as FakeNode;
const shareBox = (m: Mounted) => all(row(m, "Share on your tailnet"), "fieldset")[0] as FakeNode;
const why = (m: Mounted) =>
  all(row(m, "Share on your tailnet"), "span").find((s) => m.attr(s, "class") === "setting-why")?.textContent;
const note = (m: Mounted) =>
  all(row(m, "Share on your tailnet"), "span").find((s) => m.attr(s, "class") === "setting-note")
    ?.textContent;

test("the page says what sharing is, and where pluxy runs on another computer the switch is off with the reason", async () => {
  const m = await open({ state: "elsewhere", wanted: false });
  expect(m.text()).toContain("Other devices on your tailnet can use this pluxy while this app is open.");
  expect(rowNames(m)).toEqual(["Share on your tailnet"]);
  expect(shareBox(m).disabled).toBe(true);
  expect(shareSwitch(m).checked).toBe(false);
  expect(why(m)).toBe("pluxy runs on another computer. Share it from the app there.");
  expect(row(m, "Share on your tailnet").textContent).toContain("Quitting the app stops sharing.");
});

test("with no pluxy running here, the switch is off and says to start pluxy first", async () => {
  const m = await open({ state: "no_core", wanted: false });
  expect(shareBox(m).disabled).toBe(true);
  expect(why(m)).toBe("pluxy is not running on this computer. Start it in Where pluxy runs, then share it.");
});

test("a core this app reaches at an address that is not loopback http says sharing needs one", async () => {
  const m = await open({ state: "unshareable", wanted: false });
  expect(shareBox(m).disabled).toBe(true);
  expect(why(m)).toBe(
    "Sharing needs this app to reach pluxy at a loopback http:// address, such as http://127.0.0.1:8317.",
  );
  expect(m.text()).not.toContain("another computer");
});

test("a wish to share stays on and can be turned off while there is no pluxy here to share", async () => {
  for (const [view, reason] of [
    [
      { state: "no_core", wanted: true },
      "pluxy is not running on this computer. Sharing starts by itself once it runs.",
    ],
    [
      { state: "elsewhere", wanted: true },
      "pluxy runs on another computer. Sharing starts by itself once this app uses pluxy on this computer again.",
    ],
    [
      { state: "unshareable", wanted: true },
      "Sharing needs this app to reach pluxy at a loopback http:// address, such as http://127.0.0.1:8317. Sharing starts by itself once that is fixed.",
    ],
  ] as const) {
    const m = await open(view, { share_set: { ...view, wanted: false } });
    expect(shareSwitch(m).checked).toBe(true);
    expect(shareBox(m).disabled).toBe(false);
    expect(note(m)).toBe(reason);
    shareSwitch(m).checked = false;
    await m.fire(shareSwitch(m), "change");
    expect(m.commands("share_set")).toEqual([{ on: false }]);
    expect(shareSwitch(m).checked).toBe(false);
    restoreDom();
  }
});

test("when Tailscale is not ready, its own message and next step show, and the switch waits for it", async () => {
  const m = await open({
    state: "tailscale",
    wanted: false,
    tailscale: {
      ...stopped,
      state: "not_running",
      message: "Tailscale is installed, but its service is not running.",
      next: { kind: "command", label: "Copy the command", command: "sudo systemctl enable --now tailscaled" },
    },
  });
  expect(row(m, "Tailscale").textContent).toContain(
    "Tailscale is installed, but its service is not running.",
  );
  expect(m.text()).toContain("sudo systemctl enable --now tailscaled");
  expect(m.attr(m.button("Copy"), "aria-label")).toBe("Copy the command");
  expect(shareBox(m).disabled).toBe(true);
  expect(shareSwitch(m).checked).toBe(false);
  expect(why(m)).toBe("Sharing needs Tailscale running on this computer.");
});

test("a remembered wish to share stays on while Tailscale is not ready, and says sharing starts by itself", async () => {
  const m = await open({
    state: "tailscale",
    wanted: true,
    tailscale: {
      ...stopped,
      state: "not_installed",
      message: "Tailscale is not installed on this computer.",
      next: { kind: "link", label: "Get Tailscale", url: "https://tailscale.com/download" },
    },
  });
  const link = all(row(m, "Tailscale"), "a")[0] as FakeNode;
  expect(link.textContent).toBe("Get Tailscale");
  expect(m.attr(link, "href")).toBe("https://tailscale.com/download");
  expect(m.attr(link, "target")).toBe("_blank");
  expect(shareSwitch(m).checked).toBe(true);
  expect(shareBox(m).disabled).toBe(false);
  expect(note(m)).toBe(
    "Sharing needs Tailscale running on this computer. Sharing starts by itself once that is fixed.",
  );
});

test("Check again reads the sharing state again", async () => {
  const m = await open({
    state: "tailscale",
    wanted: false,
    tailscale: {
      ...stopped,
      state: "starting",
      message: "Tailscale is starting.",
      next: { kind: "refresh", label: "Check again" },
    },
  });
  expect(m.commands("share_get")).toHaveLength(1);
  await m.click("Check again");
  expect(m.commands("share_get")).toHaveLength(2);
});

test("without MagicDNS the row says why sharing needs it and links to the tailnet's DNS settings", async () => {
  const m = await open({
    state: "no_magic_dns",
    wanted: true,
    tailnet,
    next: { kind: "link", label: "Open DNS settings", url: "https://login.tailscale.com/admin/dns" },
  });
  expect(row(m, "Tailscale").textContent).toContain(
    "MagicDNS is off on tailnet example.com. Other devices find this pluxy by its MagicDNS name, so sharing needs it on.",
  );
  expect(m.attr(all(row(m, "Tailscale"), "a")[0] as FakeNode, "href")).toBe(
    "https://login.tailscale.com/admin/dns",
  );
  expect(shareBox(m).disabled).toBe(false);
  expect(shareSwitch(m).checked).toBe(true);
  expect(note(m)).toBe(
    "Sharing needs MagicDNS on your tailnet. Sharing starts by itself once that is fixed.",
  );
});

test("ready to share: Tailscale reads as this computer on its tailnet, the switch is off and can be turned on", async () => {
  const m = await open(
    { state: "off", tailnet, url, https: true },
    { share_set: { state: "starting", tailnet, url, https: true } },
  );
  const tailscale = row(m, "Tailscale");
  expect(tailscale.textContent).toContain("On tailnet example.com as desk");
  expect(all(tailscale, "button")).toEqual([]);
  expect(all(tailscale, "a")).toEqual([]);
  expect(all(m.root, "p").filter((p) => m.attr(p, "class") === "notice")).toEqual([]);
  expect(shareBox(m).disabled).toBe(false);
  expect(shareSwitch(m).checked).toBe(false);
  expect(row(m, "Share on your tailnet").textContent).toContain(
    `Your other devices will reach it at ${url} while this app is open.`,
  );
  expect(all(m.root, "code").filter((c) => m.attr(c, "class") === "mono share-url")).toEqual([]);
  shareSwitch(m).checked = true;
  await m.fire(shareSwitch(m), "change");
  expect(m.commands("share_set")).toEqual([{ on: true }]);
  expect(shareSwitch(m).checked).toBe(true);
  expect(row(m, "Share on your tailnet").textContent).toContain("Starting…");
  expect(
    m.attr(
      all(row(m, "Share on your tailnet"), "span").find(
        (s) => m.attr(s, "class") === "share-switch",
      ) as FakeNode,
      "aria-busy",
    ),
  ).toBe("true");
});

test("shared: the address to copy, keys, who can reach it, and that managing stays on this computer", async () => {
  const copied: string[] = [];
  Object.defineProperty(globalThis, "navigator", {
    configurable: true,
    value: { clipboard: { writeText: async (text: string) => void copied.push(text) } },
  });
  const m = await open(
    { state: "on", tailnet, url, https: true },
    { share_set: { state: "off", tailnet, url, https: true } },
  );
  expect(shareSwitch(m).checked).toBe(true);
  expect(shareBox(m).disabled).toBe(false);
  const address = all(m.root, "code").find((c) => m.attr(c, "class") === "mono share-url") as FakeNode;
  expect(address.textContent).toBe(url);
  await m.fire(
    all(m.root, "button").find((b) => m.attr(b, "aria-label") === "Copy address") as FakeNode,
    "click",
  );
  expect(copied).toEqual([url]);
  expect(m.text()).toContain("Copied");
  const keys = row(m, "Keys");
  expect(keys.textContent).toContain("Coding tools on another device use this address with a key");
  expect(m.attr(all(keys, "a")[0] as FakeNode, "href")).toBe("#/tools");
  expect(row(m, "Who can reach it").textContent).toContain(
    "3 devices of Alex and Sam on tailnet example.com can reach this address; your tailnet's access rules may narrow that. Each needs a key to use pluxy.",
  );
  expect(m.settingsAsked).toEqual(["GET /settings"]);
  expect(row(m, "Managing pluxy").textContent).toContain(
    "Other devices can use pluxy, not change it: managing pluxy stays on this computer.",
  );
  expect(all(row(m, "Managing pluxy"), "input")).toEqual([]);
  expect(all(row(m, "Managing pluxy"), "button")).toEqual([]);
  expect(m.text()).not.toContain("http://");
  shareSwitch(m).checked = false;
  await m.fire(shareSwitch(m), "change");
  expect(m.commands("share_set")).toEqual([{ on: false }]);
  expect(all(m.root, "code").filter((c) => m.attr(c, "class") === "mono share-url")).toEqual([]);
  expect(m.text()).not.toContain("Who can reach it");
});

test("with remote management on, the page says a device with the management key can manage pluxy too", async () => {
  const m = await open({ state: "on", tailnet, url, https: true }, {}, true);
  expect(row(m, "Managing pluxy").textContent).toContain(
    "Remote management is on, so a device with the management key can also manage pluxy at this address.",
  );
  expect(all(row(m, "Managing pluxy"), "input")).toEqual([]);
});

test("one device of one person reads in the singular; no other devices says so; http says why", async () => {
  const one = await open({
    state: "on",
    tailnet: { ...tailnet, devices: 1, people: ["Alex"] },
    url: "http://desk.example-tailnet.ts.net",
    https: false,
  });
  expect(row(one, "Who can reach it").textContent).toContain(
    "1 device of Alex on tailnet example.com can reach this address; your tailnet's access rules may narrow that. It needs a key to use pluxy.",
  );
  expect(one.text()).toContain(
    "The address uses http:// because your tailnet has HTTPS certificates turned off. Tailscale encrypts traffic between devices either way.",
  );
  restoreDom();
  const none = await open({
    state: "on",
    tailnet: { ...tailnet, devices: 0, people: ["Alex"] },
    url,
    https: true,
  });
  expect(row(none, "Who can reach it").textContent).toContain(
    "No other devices are on tailnet example.com yet.",
  );
});

test("trouble shows Tailscale's problem and its next step, and whether pluxy tries again by itself", async () => {
  const retrying = await open({
    state: "trouble",
    tailnet,
    url,
    https: true,
    retrying: true,
    problem: { code: "tailscale_refused", message: "Tailscale did not make the change: serve failed" },
  });
  const notice = all(retrying.root, "p").find((p) => retrying.attr(p, "class") === "notice") as FakeNode;
  const pieces = all(notice, "span").map((s) => s.textContent);
  expect(pieces).toContain("Tailscale did not make the change: serve failed");
  expect(pieces).toContain("pluxy tries again by itself.");
  expect(shareSwitch(retrying).checked).toBe(true);
  expect(shareBox(retrying).disabled).toBe(false);
  restoreDom();
  const stuck = await open({
    state: "trouble",
    tailnet,
    url,
    https: true,
    retrying: false,
    problem: {
      code: "not_operator",
      message:
        "Tailscale on this computer lets only an administrator change it. Run this command in a terminal once, then try again.",
      next: { kind: "command", label: "Copy the command", command: "sudo tailscale set --operator=$USER" },
    },
  });
  expect(stuck.text()).toContain("lets only an administrator change it");
  expect(stuck.text()).toContain("sudo tailscale set --operator=$USER");
  expect(stuck.text()).not.toContain("tries again by itself");
  expect(stuck.attr(stuck.button("Copy"), "aria-label")).toBe("Copy the command");
  await stuck.click("Try again");
  expect(stuck.commands("share_set")).toEqual([{ on: true }]);
});

test("a pluxy-share event reads the sharing state again", async () => {
  let now: ShareView = { state: "off", tailnet, url, https: true };
  const m = await open(() => now);
  expect(m.commands("share_get")).toHaveLength(1);
  now = { state: "on", tailnet, url, https: true };
  await m.emit("pluxy-share", null);
  expect(m.commands("share_get")).toHaveLength(2);
  expect(m.text()).toContain(url);
});

test("while the page is shown it reads the state again by itself, so Tailscale starting elsewhere shows", async () => {
  let now: ShareView = {
    state: "tailscale",
    wanted: false,
    tailscale: { ...stopped, state: "not_running", message: "Tailscale is not running.", next: undefined },
  };
  const m = await open(() => now);
  expect(m.commands("share_get")).toHaveLength(1);
  now = { state: "off", tailnet, url, https: true };
  const doc = globalThis.document as unknown as FakeDocument;
  setSystemTime(new Date(Date.now() + 6000));
  try {
    doc.dispatch("visibilitychange");
    await settle();
  } finally {
    setSystemTime();
  }
  expect(m.commands("share_get")).toHaveLength(2);
  expect(row(m, "Tailscale").textContent).toContain("On tailnet example.com as desk");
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
  const m = await open(
    { state: "tailscale", wanted: true, tailscale: stopped },
    { tailscale_action_preview: plan, tailscale_action_run: signedOut },
  );
  await m.click("Sign in");
  expect(m.commands("tailscale_action_preview")).toEqual([{ action: "sign_in" }]);
  expect(m.commands("tailscale_action_run")).toEqual([]);
  expect(m.text()).toContain("Ask Tailscale for a sign-in page.");
  expect(m.text()).toContain("tailscale up");
  await m.click("Cancel");
  expect(m.text()).not.toContain("Ask Tailscale for a sign-in page.");
  expect(m.commands("tailscale_action_run")).toEqual([]);
  await m.click("Sign in");
  expect(all(m.root, "button").filter((b) => b.textContent === "Sign in")).toHaveLength(1);
  await m.click("Sign in");
  expect(m.commands("tailscale_action_run")).toEqual([{ action: "sign_in", plan: "plan-7" }]);
  const link = all(row(m, "Tailscale"), "a")[0] as FakeNode;
  expect(link.textContent).toBe("Sign in");
  expect(m.attr(link, "href")).toBe("https://login.tailscale.com/a/abc");
});

test("a problem from running the action is shown with its next step", async () => {
  const m = await open(
    { state: "tailscale", wanted: false, tailscale: stopped },
    {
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
          next: {
            kind: "command",
            label: "Copy the command",
            command: "sudo tailscale set --operator=$USER",
          },
        }),
    },
  );
  await m.click("Sign in");
  const confirm = all(m.root, "button").filter((b) => b.textContent === "Sign in");
  await m.fire(confirm[confirm.length - 1] as FakeNode, "click");
  expect(m.text()).toContain("Tailscale on this computer lets only an administrator change it.");
  expect(m.text()).toContain("sudo tailscale set --operator=$USER");
});

test("a problem in the preview is shown and nothing runs", async () => {
  const m = await open(
    { state: "tailscale", wanted: false, tailscale: stopped },
    {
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
    },
  );
  await m.click("Sign in");
  expect(m.text()).toContain("Tailscale did not finish in time.");
  expect(m.commands("tailscale_action_run")).toEqual([]);
});

test("opening the Tailscale app needs no confirm: it runs right after the preview", async () => {
  const open_app = {
    ...stopped,
    state: "not_running" as const,
    message: "Tailscale is installed but not running. Open Tailscale to start it.",
    next: {
      kind: "action" as const,
      label: "Open Tailscale",
      action: "open_tailscale" as const,
      consent: false,
    },
  };
  const m = await open(
    { state: "tailscale", wanted: false, tailscale: open_app },
    {
      tailscale_action_preview: {
        action: "open_tailscale",
        plan: "plan-2",
        steps: ["Open Tailscale."],
        commands: [],
        status: open_app,
      },
      tailscale_action_run: { ...open_app, state: "running" },
    },
  );
  await m.click("Open Tailscale");
  expect(m.commands("tailscale_action_run")).toEqual([{ action: "open_tailscale", plan: "plan-2" }]);
  expect(m.commands("share_get")).toHaveLength(2);
});

test("a sharing state that cannot be read says so, with a way to try again", async () => {
  let fail = true;
  const m = await open(() => (fail ? Promise.reject("no answer") : { state: "no_core", wanted: false }));
  expect(m.text()).toContain("The app could not read whether pluxy is shared. no answer");
  fail = false;
  await m.click("Try again");
  expect(rowNames(m)).toEqual(["Share on your tailnet"]);
});
