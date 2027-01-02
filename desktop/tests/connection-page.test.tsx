import { afterEach, expect, test } from "bun:test";
import type { ComponentChildren } from "preact";
import { useState } from "preact/hooks";
import { act } from "preact/test-utils";
import { PrivacyContext, privacyMasks } from "../../ui/kit/privacy";
import type { ThemeState } from "../../ui/kit/theme/state";
import { ConnectionPage } from "../src/connection";
import { addressKind, displayAddress, fullAddress, paneOf } from "../src/connectionCopy";
import { FirstLaunch, NotRunning, NotRunningPane } from "../src/firstLaunch";
import type {
  Background,
  Connection,
  KeyEntryResult,
  StartupView,
  Versions,
  WindowPreferences,
} from "../src/host";
import {
  CoreStartRows,
  createKeepRunningStore,
  createStartupStore,
  KeepRunningStoreContext,
  StartupStoreContext,
} from "../src/startup";
import { AppRows } from "../src/window";
import { all, FakeNode, openInfo, restoreDom, settle } from "./fakeDom";
import { type Handlers, mount as mountPage, never } from "./pageMount";

afterEach(() => {
  restoreDom();
  Reflect.deleteProperty(globalThis, "location");
});

async function mount(tree: ComponentChildren, handlers: Handlers = {}) {
  const page = await mountPage(tree, handlers, "connection");
  return {
    ...page,
    submit: () => page.fire(all(page.root, "form")[0] as FakeNode, "submit"),
  };
}

const view = (over: Partial<Connection> = {}): Connection => ({
  signed_in: false,
  remembered: false,
  ...over,
});
const noop = () => {};

const choices = (m: Awaited<ReturnType<typeof mount>>) =>
  all(m.root, "button").filter((b) => m.attr(b, "data-part") === "first-choice");

const HERE = "Set up pluxy on this computer";
const HAVE = "I already use pluxy";
const THERE = "Connect by address";

async function openThere(m: Awaited<ReturnType<typeof mount>>) {
  await m.click(HAVE);
  await m.click(THERE);
}

async function openDevice(m: Awaited<ReturnType<typeof mount>>) {
  await m.click(HAVE);
  await m.click("Use accounts from another computer");
}

test("the first launch screen says what pluxy is and offers two ways on, the recommended one first, with no fields", async () => {
  const m = await mount(<FirstLaunch connection={view()} onChange={noop} />);
  expect(choices(m).map((b) => b.textContent)).toEqual([
    `${HERE}RecommendedNext, add an AI account and connect your coding tools.`,
    `${HAVE}Connect to pluxy on this computer or another one.`,
  ]);
  expect(m.labels()).toEqual(choices(m).map((b) => b.textContent));
  expect(choices(m).map((b) => m.attr(b, "aria-expanded"))).toEqual([undefined, "false"]);
  expect(all(m.root, "input")).toEqual([]);
  expect(all(m.root, "form")).toEqual([]);
  for (const tag of ["select", "textarea", "details", "summary", "a"])
    expect(all(m.root, tag).length).toBe(0);
  expect(m.text()).toContain("pluxy keeps your AI subscriptions and API keys in one place.");
  expect(all(m.root, "li").map((li) => li.textContent)).toEqual([
    "Where it runs",
    "Accounts",
    "Tools",
    "Done",
  ]);
  expect(m.text()).not.toContain("The app could not read its saved settings");
  expect(m.commands("connection_set")).toEqual([]);
});

test("a damaged settings file shows as one quiet line above the buttons", async () => {
  const m = await mount(
    <FirstLaunch connection={view({ error: "expected value at line 1" })} onChange={noop} />,
  );
  expect(m.text()).toContain("The app could not read its saved settings, so it is starting fresh.");
  expect(m.text()).not.toContain("expected value at line 1");
  expect(choices(m)).toHaveLength(2);
});

test("On this computer acts at once with only the mode, shows the starting card until pluxy answers, and hands over the reply", async () => {
  let answer: (v: Connection) => void = noop;
  const reply = running;
  const changed: Connection[] = [];
  const m = await mount(<FirstLaunch connection={view()} onChange={(c) => changed.push(c)} />, {
    ...settings({ core_versions: versions({ bundled: { version: "0.1.0" }, selected: "0.1.0" }) }),
    connection_set: () => new Promise<Connection>((resolve) => (answer = resolve)),
  });
  await m.click(HERE);
  expect(m.commands("connection_set")).toEqual([{ change: { mode: "managed" } }]);
  expect(m.text()).toContain("Setting up pluxy on this computer…");
  expect(m.labels()).toEqual([]);
  expect(choices(m)).toEqual([]);
  expect(changed).toEqual([]);
  await act(async () => answer(reply));
  await settle();
  expect(changed).toEqual([reply]);
  await m.show(page(need(changed[0], "no reply")));
  expect(m.text()).toContain("Came with the app");
  expect(m.text()).toContain("Running on this computer");
  expect(m.labels()).toContain("Restart pluxy");
  expect(m.labels()).not.toContain("Connect");
  expect(m.commands("key_entry")).toEqual([]);
});

test("As a device of my home starts pluxy here like On this computer, then opens the link form instead of setup", async () => {
  let answer: (v: Connection) => void = noop;
  const reply = view({ mode: "managed", target: "http://127.0.0.1:41000", signed_in: true });
  const changed: { c: Connection; hash: string }[] = [];
  const m = await mount(
    <FirstLaunch connection={view()} onChange={(c) => changed.push({ c, hash: location.hash })} />,
    { connection_set: () => new Promise<Connection>((resolve) => (answer = resolve)) },
  );
  await openDevice(m);
  expect(m.commands("connection_set")).toEqual([{ change: { mode: "managed" } }]);
  expect(m.text()).toContain("Setting up pluxy on this computer…");
  expect(location.hash).toBe("");
  await act(async () => answer(reply));
  await settle();
  expect(changed).toEqual([{ c: reply, hash: "#/devices?link" }]);
});

test("a refused start as a device leaves the address alone and says why", async () => {
  const m = await mount(<FirstLaunch connection={view()} onChange={noop} />, {
    connection_set: () => Promise.reject("the app is quitting"),
  });
  await openDevice(m);
  expect(m.text()).toContain("The app is quitting.");
  expect(location.hash).toBe("");
  expect(choices(m)).toHaveLength(4);
});

test("a start the native side refuses goes back to the buttons with the reason in plain words", async () => {
  const m = await mount(<FirstLaunch connection={view()} onChange={noop} />, {
    connection_set: () => Promise.reject("the app is quitting"),
  });
  await m.click(HERE);
  expect(m.text()).toContain("The app is quitting.");
  expect(choices(m)).toHaveLength(2);
  expect(m.text()).toContain("Welcome to pluxy");
});

test("On this computer starts again after a refusal, and clears the reason while it starts", async () => {
  let refuse = true;
  const m = await mount(<FirstLaunch connection={view()} onChange={noop} />, {
    connection_set: () => (refuse ? Promise.reject("the app is quitting") : never()),
  });
  await m.click(HERE);
  expect(m.text()).toContain("The app is quitting.");
  refuse = false;
  await m.click(HERE);
  expect(m.commands("connection_set")).toHaveLength(2);
  expect(m.text()).not.toContain("The app is quitting.");
  expect(m.text()).toContain("Setting up pluxy on this computer…");
});

test("the address form shows its own message inside it, apart from a refused start's", async () => {
  const m = await mount(<FirstLaunch connection={view()} onChange={noop} />, {
    connection_set: () => Promise.reject("the app is quitting"),
    key_entry: (): KeyEntryResult => ({ status: "wrong_key", connection: view() }),
  });
  await m.click(HERE);
  expect(m.text()).toContain("The app is quitting.");
  await openThere(m);
  await m.input("Address", "https://pluxy.example");
  await m.submit();
  const form = all(m.root, "form")[0] as FakeNode;
  expect(form.textContent).toContain("That pluxy refused the key. Check it and try again.");
  expect(form.textContent).not.toContain("The app is quitting.");
});

test("the address decides the mode the native side holds it to, and anything it would refuse is refused first", () => {
  const kind = (text: string, file?: string) => {
    const k = addressKind(text, file);
    return [k.ok, k.mode];
  };
  expect(kind("http://127.0.0.1:8317")).toEqual([true, "local"]);
  expect(kind("http://localhost:8317")).toEqual([true, "local"]);
  expect(kind("http://127.1.2.3:9")).toEqual([true, "local"]);
  expect(kind("http://[::1]:8317")).toEqual([true, "local"]);
  expect(kind("https://127.0.0.1:8317")).toEqual([true, "local"]);
  expect(kind("https://127.0.0.1:8317", "/etc/ca.pem")).toEqual([true, "remote"]);
  expect(kind("https://pluxy.example")).toEqual([true, "remote"]);
  expect(kind("https://pluxy.example", "/etc/ca.pem")).toEqual([true, "remote"]);
  for (const elsewhere of [
    "http://pluxy.example",
    "http://10.0.0.5:8317",
    "http://100.101.102.103:8317",
    "http://[fd7a:115c:a1e0::1]:8317",
    "http://home-server.tail1234.ts.net:8317",
    "http://.ts.net:8317",
  ]) {
    expect(kind(elsewhere)).toEqual([true, "remote"]);
    expect(addressKind(elsewhere).hint).toBe(
      "On another computer, over plain http. Unless Tailscale carries it, the key window warns that others on the network could read what is sent, and asks whether you trust this network.",
    );
  }
  expect(kind("http://localhost.:8317")).toEqual([true, "local"]);
  expect(kind("http://LOCALHOST..:8317")).toEqual([true, "remote"]);
  expect(kind("ftp://pluxy.example")).toEqual([false, undefined]);
  expect(kind("pluxy.example")).toEqual([true, "remote"]);
  expect(kind("not an address")).toEqual([false, undefined]);
  expect(kind("")).toEqual([false, undefined]);
});

test("an address typed without http:// gets the one pluxy most likely answers at, and the form says which", () => {
  for (const [typed, full] of [
    ["my-server", "http://my-server:7589"],
    ["my-server:8317", "http://my-server:8317"],
    ["my-server:80", "http://my-server:80"],
    ["pluxy.example:80", "http://pluxy.example:80"],
    ["[::1]:80", "http://[::1]:80"],
    ["pluxy.example:80/", "http://pluxy.example:80/"],
    ["https://pluxy.example:80", "https://pluxy.example:80"],
    ["192.168.1.20", "http://192.168.1.20:7589"],
    ["localhost", "http://localhost:7589"],
    ["home-server.tail1234.ts.net", "http://home-server.tail1234.ts.net:7589"],
    ["pluxy.example", "https://pluxy.example"],
    ["https://pluxy.example", "https://pluxy.example"],
    ["http://my-server", "http://my-server"],
  ] as const)
    expect(fullAddress(typed)).toBe(full);
  expect(addressKind("my-server").hint).toStartWith("Connects to http://my-server:7589.");
  expect(addressKind("pluxy.example").hint).toBe("Connects to https://pluxy.example.");
  expect(addressKind("https://pluxy.example").hint).toBeUndefined();
});

async function connectStep(handlers: Handlers = {}) {
  const changed: Connection[] = [];
  const m = await mount(<FirstLaunch connection={view()} onChange={(c) => changed.push(c)} />, handlers);
  await openThere(m);
  return { m, changed };
}

test("Connect by address opens a separate step and Back preserves the address", async () => {
  const { m } = await connectStep();
  expect(choices(m)).toHaveLength(0);
  expect(m.labels()).toContain("Back");
  expect(m.commands("connection_set")).toEqual([]);
  const address = () => all(m.root, "input")[0] as FakeNode;
  const hints = () => all(m.root, "small").filter((s) => m.attr(s, "class") === "hint");
  expect(m.attr(address(), "placeholder")).toBe("my-server");
  expect(hints()).toEqual([]);
  expect((m.button("Connect") as FakeNode).disabled).toBe(true);
  await m.input("Address", "my server");
  expect(hints().map((h) => h.textContent)).toEqual([
    "Type the computer's name or number, such as my-server or 192.168.1.20.",
  ]);
  expect((m.button("Connect") as FakeNode).disabled).toBe(true);
  await m.input("Address", "http://127.0.0.1:8317");
  expect(hints()).toEqual([]);
  expect(m.text()).toContain("The app signs you in automatically if it finds the settings on this computer.");
  expect(m.text()).not.toContain("Next, a window asks for its management key.");
  expect((m.button("Connect") as FakeNode).disabled).toBe(false);
  expect(m.text()).not.toContain("It uses a certificate I made myself");
  await m.input("Address", "https://pluxy.example");
  expect(hints()).toEqual([]);
  expect(m.text()).toContain("It uses a certificate I made myself");
  expect(m.text()).toContain("Next, a window asks for its management key.");
  await m.input("Address", "http://pluxy.example");
  expect(m.text()).toContain("On another computer, over plain http.");
  expect((m.button("Connect") as FakeNode).disabled).toBe(false);
  await m.click("Back");
  expect(choices(m).map((b) => m.attr(b, "aria-expanded"))).toEqual([
    undefined,
    "true",
    undefined,
    undefined,
  ]);
  expect(all(m.root, "input")).toEqual([]);
  expect(m.text()).not.toContain("Next, a window asks for its management key.");
  expect(m.labels()).not.toContain("Connect");
  await m.click(THERE);
  expect(address().value).toBe("http://pluxy.example");
  expect(m.commands("connection_set")).toEqual([]);
});

test("an address the native side would refuse is refused before any call is made", async () => {
  const { m } = await connectStep({ key_entry: never });
  await m.input("Address", "ftp://pluxy.example");
  await m.submit();
  await m.input("Address", "not an address");
  await m.submit();
  expect(m.commands("key_entry")).toEqual([]);
});

test("Connect sends only the mode, the address and the certificate file; no key is ever typed here", async () => {
  const { m } = await connectStep({
    key_entry: (): KeyEntryResult => ({ status: "cancelled", connection: view() }),
  });
  await m.input("Address", " https://pluxy.example ");
  await m.input("Certificate authority file", "/etc/pluxy/ca.pem");
  await m.submit();
  expect(m.commands("key_entry")).toEqual([
    { change: { mode: "remote", url: "https://pluxy.example", ca_file: "/etc/pluxy/ca.pem" } },
  ]);
  expect(all(m.root, "input").some((i) => m.attr(i, "type") === "password")).toBe(false);
  expect(all(m.root, "input").map((i) => m.attr(i, "type"))).toEqual(["text", "text"]);
  await m.input("Address", "http://127.0.0.1:8317");
  await m.submit();
  expect(m.commands("key_entry")[1]).toEqual({
    change: { mode: "local", url: "http://127.0.0.1:8317", ca_file: undefined },
  });
  await m.input("Address", "my-server:80");
  expect(m.text()).toContain("Connects to http://my-server:80.");
  await m.submit();
  expect(m.commands("key_entry")[2]).toEqual({
    change: { mode: "remote", url: "http://my-server:80", ca_file: undefined },
  });
});

test("a refused key or an unreachable address says why above the buttons and keeps what was typed", async () => {
  let result: KeyEntryResult = { status: "wrong_key", connection: view() };
  const { m, changed } = await connectStep({ key_entry: () => result });
  await m.input("Address", "https://pluxy.example");
  await m.input("Certificate authority file", "/etc/pluxy/ca.pem");
  await m.submit();
  expect(m.text()).toContain("That pluxy refused the key. Check it and try again.");
  result = { status: "error", connection: view({ error: "The connection to pluxy timed out." }) };
  await m.submit();
  expect(m.text()).toContain("It did not answer in time.");
  expect(m.text()).not.toContain("That pluxy refused the key");
  await m.input("Address", "localhost");
  expect(m.text()).not.toContain("It did not answer in time.");
  await m.input("Address", "https://pluxy.example");
  result = {
    status: "error",
    connection: view({
      error: "certificate authority /etc/pluxy/ca.pem: No such file or directory (os error 2)",
    }),
  };
  await m.submit();
  expect(m.text()).toContain("The certificate authority file /etc/pluxy/ca.pem could not be read.");
  result = { status: "cancelled", connection: view() };
  await m.submit();
  expect(m.text()).not.toContain("could not be read");
  expect(
    all(m.root, "input")
      .filter((i) => m.attr(i, "type") === "text")
      .map((i) => i.value),
  ).toEqual(["https://pluxy.example", "/etc/pluxy/ca.pem"]);
  expect(changed).toEqual([]);
});

test("an accepted key hands the new connection over; while the key window is open the button says so", async () => {
  let answer: (r: KeyEntryResult) => void = noop;
  const { m, changed } = await connectStep({
    key_entry: () => new Promise<KeyEntryResult>((resolve) => (answer = resolve)),
  });
  await m.input("Address", "https://pluxy.example");
  await m.submit();
  expect(m.labels()).toContain("Connecting…");
  expect((m.button("Connecting…") as FakeNode).disabled).toBe(true);
  const connection = view({ mode: "remote", target: "https://pluxy.example", signed_in: true });
  await act(async () => answer({ status: "signed_in", connection }));
  await settle();
  expect(changed).toEqual([connection]);
});

test("plain http to another computer goes to the key window with no trust from the page, so none carries over to another address", async () => {
  const { m } = await connectStep({
    key_entry: (): KeyEntryResult => ({ status: "cancelled", connection: view() }),
  });
  const box = () => all(m.root, "input").some((i) => m.attr(i, "type") === "checkbox");
  await m.input("Address", "http://10.0.0.2:37575");
  expect(m.text()).toContain("On another computer, over plain http.");
  expect(m.text()).not.toContain("encrypts");
  expect(box()).toBe(false);
  expect((m.button("Connect") as FakeNode).disabled).toBe(false);
  await m.submit();
  await m.input("Address", "http://192.168.1.20:8317");
  expect(box()).toBe(false);
  await m.submit();
  await m.input("Address", "http://100.101.102.103:8317");
  expect(m.text()).not.toContain("encrypts");
  await m.submit();
  expect(m.commands("key_entry")).toEqual([
    { change: { mode: "remote", url: "http://10.0.0.2:37575" } },
    { change: { mode: "remote", url: "http://192.168.1.20:8317" } },
    { change: { mode: "remote", url: "http://100.101.102.103:8317" } },
  ]);
});

test("the certificate box asks for the certificate authority's file, says which file that is, and Choose fills it in", async () => {
  Object.defineProperty(globalThis, "navigator", {
    configurable: true,
    value: { userAgent: "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/605.1.15 (KHTML, like Gecko)" },
  });
  try {
    let chosen: string | null = "/home/me/pluxy/ca.pem";
    const { m } = await connectStep({ certificate_choose: () => chosen });
    await m.input("Address", "https://10.0.0.2:37575");
    expect(m.text()).toContain("Certificate authority file");
    await openInfo(m.root, "Certificate authority file");
    expect(m.text()).toContain(
      "The file of the certificate authority that signed its certificate, often ca.pem, or rootCA.pem if mkcert made it. Not the certificate pluxy itself uses.",
    );
    await m.click("Choose…");
    expect(m.commands("certificate_choose")).toEqual([{}]);
    const typed = () =>
      all(m.root, "input")
        .filter((i) => m.attr(i, "type") === "text")
        .map((i) => i.value);
    expect(typed()).toEqual(["https://10.0.0.2:37575", "/home/me/pluxy/ca.pem"]);
    chosen = null;
    await m.click("Choose…");
    expect(typed()[1]).toBe("/home/me/pluxy/ca.pem");
  } finally {
    Reflect.deleteProperty(globalThis, "navigator");
  }
  const { m } = await connectStep();
  await m.input("Address", "https://10.0.0.2:37575");
  expect(m.labels()).not.toContain("Choose…");
});

test("a certificate that does not check out says to give the authority's file, and what to do when it signed itself", async () => {
  const tls = "TLS verification or handshake failed; check the certificate authority";
  const { m } = await connectStep({
    key_entry: (): KeyEntryResult => ({ status: "error", connection: view({ error: tls }) }),
  });
  await m.input("Address", "https://10.0.0.2:37575");
  await m.submit();
  expect(m.text()).toContain(
    'Its certificate could not be checked. If you made it yourself, open "It uses a certificate I made myself" and give the file of the certificate authority that signed it.',
  );
  await m.input("Certificate authority file", "/srv/pluxy/tls/leaf.pem");
  await m.submit();
  expect(m.text()).toContain(
    "Its certificate could not be checked with that file. Give the file of the certificate authority that signed it, not the certificate pluxy itself uses.",
  );
  expect(m.text()).toContain("use its Tailscale address, or its http:// address on a network you trust.");
  expect(m.text()).not.toContain("give the app its certificate file");
});

test("the form says the key is shown once in the first start's terminal, and the command that makes a new one", async () => {
  const { m } = await connectStep();
  expect(m.text()).toContain("Next, a window asks for its management key.");
  await openInfo(m.root, "Where to find the key");
  expect(m.text()).toContain(
    "pluxy shows it once, in the terminal where it first starts. If you no longer have it, run pluxy key rotate-management --show-key on the computer pluxy runs on: it makes a new one and shows it once.",
  );
  expect(m.text()).not.toContain("config.json");
});

test("once connected, the form says Connected and asks for nothing until another address is typed", async () => {
  const connected = view({
    mode: "remote",
    url: "http://10.0.0.2:37575",
    target: "http://10.0.0.2:37575",
    signed_in: true,
    link: "plain",
  });
  const m = await mount(page(connected), settings({ key_entry: never }));
  expect(m.text()).toContain("Connected to 10.0.0.2:37575");
  expect(m.text()).toContain("Over plain http, on a network you said you trust.");
  expect(m.labels()).toContain("Connected");
  expect((m.button("Connected") as FakeNode).disabled).toBe(true);
  expect(m.labels()).not.toContain("Connect");
  expect(m.text()).not.toContain("Next, a window asks for its management key.");
  await m.submit();
  expect(m.commands("key_entry")).toEqual([]);
  await m.input("Address", "https://pluxy.example");
  expect(m.labels()).toContain("Connect");
  expect((m.button("Connect") as FakeNode).disabled).toBe(false);
  expect(m.text()).toContain("Next, a window asks for its management key.");
  const out = await mount(page({ ...connected, signed_in: false }), settings({ key_entry: never }));
  expect(out.labels()).toContain("Connect");
  const at = (link: Connection["link"]) =>
    mount(
      page(
        view({
          mode: "remote",
          url: "http://100.101.102.103:8317",
          target: "http://100.101.102.103:8317",
          signed_in: true,
          link,
        }),
      ),
      settings(),
    );
  expect((await at("tailscale")).text()).toContain("Only over Tailscale, which encrypts the connection.");
  const off = await at("tailscale_off");
  expect(off.text()).toContain("Only over Tailscale: nothing is sent unless Tailscale is on and reaches it.");
  expect(off.text()).not.toContain("Tailscale, which encrypts");
  const plain = await at("plain");
  expect(plain.text()).toContain("Over plain http, on a network you said you trust.");
  expect(plain.text()).not.toContain("Tailscale, which encrypts");
});

const MISSING = "No core is installed yet: install one from the core source, or adopt a core program.";
const managed = (core: NonNullable<Connection["core"]>, over: Partial<Connection> = {}) =>
  view({ mode: "managed", core, ...over });

interface Case {
  name: string;
  connection: Connection;
  heading: string;
  buttons: string[];
  says?: string[];
  details?: string;
  not?: string[];
}

const cases: Case[] = [
  {
    name: "stopped from the tray",
    connection: managed({ state: "stopped", version: "0.1.0", stop_reason: "stopped_by_user" }),
    heading: "pluxy is stopped",
    buttons: ["Start pluxy", "Change where pluxy runs"],
    says: ["On this computer, version 0.1.0.", "It was stopped from the tray."],
  },
  {
    name: "set not to start with the app",
    connection: managed({ state: "stopped", version: "0.1.0", stop_reason: "not_started" }),
    heading: "pluxy is stopped",
    buttons: ["Start pluxy", "Change where pluxy runs"],
    says: ["The app is set not to start it when it opens."],
    not: ["stopped from the tray"],
  },
  {
    name: "stopped with no reason known",
    connection: managed({ state: "stopped" }),
    heading: "pluxy is stopped",
    buttons: ["Start pluxy", "Change where pluxy runs"],
    not: ["stopped from the tray", "set not to start", "version"],
  },
  {
    name: "stopped with an error",
    connection: managed({ state: "stopped", version: "0.1.0", detail: "exited with status 1: port in use" }),
    heading: "pluxy stopped with an error",
    buttons: ["Start pluxy", "Change where pluxy runs"],
    details: "exited with status 1: port in use",
  },
  {
    name: "restarting after an error",
    connection: managed({ state: "recovering", version: "0.1.0", detail: "exited with status 2" }),
    heading: "pluxy stopped with an error. The app is starting it again.",
    buttons: ["Start now", "Change where pluxy runs"],
    details: "exited with status 2",
  },
  {
    name: "stopped restarting",
    connection: managed({ state: "paused", version: "0.1.0", detail: "exited with status 2" }),
    heading: "pluxy kept stopping, so the app stopped restarting it",
    buttons: ["Start pluxy", "Change where pluxy runs"],
    details: "exited with status 2",
  },
  {
    name: "not installed, with a program to adopt",
    connection: managed({ state: "missing", adopt: "/opt/pluxy/pluxy", detail: MISSING }),
    heading: "No pluxy is installed",
    buttons: ["Use this program", "Change where pluxy runs"],
    says: ["There is a pluxy program at /opt/pluxy/pluxy. The app can copy it in and run it."],
    not: ["No core is installed yet"],
  },
  {
    name: "not installed, nothing to adopt",
    connection: managed({ state: "missing", detail: MISSING }),
    heading: "The app has no pluxy program to start",
    buttons: ["Connect to a pluxy that is already running"],
    says: ["install pluxy separately", "pluxy serve"],
    not: ["No core is installed yet", "Details"],
  },
  {
    name: "not installed, with a release list",
    connection: managed({ state: "missing", detail: MISSING }, { core_source: "/srv/releases.json" }),
    heading: "No pluxy is installed",
    buttons: ["Connect to a pluxy that is already running"],
    says: ["This copy of the app has no pluxy to start."],
    not: ["No core is installed yet", "Details"],
  },
  {
    name: "not installed, for another reason",
    connection: managed({ state: "missing", detail: "the core program is damaged" }),
    heading: "No pluxy is installed",
    buttons: ["Connect to a pluxy that is already running"],
    details: "the core program is damaged",
  },
  {
    name: "remote, not signed in",
    connection: view({ mode: "remote", url: "https://pluxy.example", target: "https://pluxy.example" }),
    heading: "Not signed in to pluxy at pluxy.example",
    buttons: ["Enter management key", "Change where pluxy runs"],
    says: ["https://pluxy.example", "The app needs its management key."],
  },
  {
    name: "another pluxy at the address",
    connection: view({
      mode: "remote",
      url: "https://pluxy.example",
      target: "https://pluxy.example",
      signed_in: true,
      other_core: true,
    }),
    heading: "A different pluxy answers at pluxy.example",
    buttons: ["Enter management key", "Try again"],
    says: ["https://pluxy.example", "the app did not send it your management key"],
  },
  {
    name: "another pluxy at your home's address",
    connection: view({
      mode: "remote",
      url: "http://100.64.0.2:7589",
      target: "http://100.64.0.2:7589",
      signed_in: true,
      other_core: true,
      home: "server",
    }),
    heading: "A different pluxy answers at 100.64.0.2:7589",
    buttons: ["Show this computer", "Try again"],
    says: ["Check your home's address"],
  },
  {
    name: "this computer, not signed in",
    connection: view({ mode: "local", url: "http://127.0.0.1:8317", target: "http://127.0.0.1:8317" }),
    heading: "Not signed in to pluxy on this computer",
    buttons: ["Enter management key", "Change where pluxy runs"],
  },
  {
    name: "its key was refused",
    connection: view({
      mode: "remote",
      url: "https://pluxy.example",
      target: "https://pluxy.example",
      error: "This management key was not accepted.",
    }),
    heading: "Not signed in to pluxy at pluxy.example",
    buttons: ["Enter management key", "Change where pluxy runs"],
    says: ["That pluxy refused the key. Check it and try again."],
    not: ["This management key was not accepted."],
  },
  {
    name: "remote, not answering",
    connection: view({
      mode: "remote",
      url: "https://pluxy.example",
      target: "https://pluxy.example",
      error: "The connection to pluxy timed out.",
    }),
    heading: "pluxy at pluxy.example is not answering",
    buttons: ["Try again", "Change where pluxy runs"],
    says: ["https://pluxy.example", "It did not answer in time."],
    not: ["The connection to pluxy timed out."],
  },
  {
    name: "this computer, not answering",
    connection: view({
      mode: "local",
      url: "http://127.0.0.1:8317",
      target: "http://127.0.0.1:8317",
      error: "Could not reach pluxy, or could not read its reply.",
    }),
    heading: "pluxy on this computer is not answering",
    buttons: ["Try again", "Change where pluxy runs"],
    says: ["Check that pluxy is running"],
  },
  {
    name: "cannot connect",
    connection: view({
      mode: "remote",
      url: "https://pluxy.example",
      error: "The host name could not be resolved.",
    }),
    heading: "Cannot connect to pluxy at pluxy.example",
    buttons: ["Change where pluxy runs"],
    says: ["https://pluxy.example", "Its name could not be found."],
  },
  {
    name: "cannot connect, on this computer, with a text the app does not know",
    connection: view({ mode: "local", url: "http://127.0.0.1:8317", error: "something new went wrong" }),
    heading: "Cannot connect to pluxy on this computer",
    buttons: ["Change where pluxy runs"],
    details: "something new went wrong",
  },
];

for (const c of cases) {
  test(`not running, ${c.name}: its heading, its one main button, and never the developer text`, async () => {
    const m = await mount(<NotRunningPane connection={c.connection} onChange={noop} />);
    const heading = all(m.root, "h2")[0]?.textContent;
    expect(heading).toBe(c.heading);
    expect(m.labels().filter((l) => l !== "Details")).toEqual(c.buttons);
    expect(m.attr(m.button(c.buttons[0] as string), "data-variant")).toBe("primary");
    if (c.buttons[1]) expect(m.attr(m.button(c.buttons[1]), "data-variant")).toBe("secondary");
    for (const line of c.says ?? []) expect(m.text()).toContain(line);
    const details = all(m.root, "pre")[0]?.textContent;
    expect(details).toBe(c.details);
    expect(m.text()).not.toContain("No core is installed yet");
    expect(m.text()).not.toMatch(/\bcore\b/i.test(c.details ?? "") ? /^$/ : /\bcore\b/i);
    for (const word of c.not ?? []) expect(m.text()).not.toContain(word);
    expect(paneOf(c.connection)?.heading).toBe(c.heading);
  });
}

test("while the app waits for this computer's keyring, the pane says so and offers no key entry", async () => {
  const waiting = view({
    mode: "remote",
    url: "https://pluxy.example",
    remembered: true,
    keyring_pending: true,
  });
  const m = await mount(<NotRunningPane connection={waiting} onChange={noop} />);
  expect(all(m.root, "h2")[0]?.textContent).toBe("Waiting for this computer's keyring…");
  expect(m.labels()).toEqual([]);
  expect(m.text()).toContain(
    "The app keeps management keys there. If the keyring asks you to unlock it, answer it: the app goes on by itself.",
  );
  expect(m.text()).not.toContain("Not signed in");
  const running = view({
    mode: "managed",
    target: "http://127.0.0.1:1",
    signed_in: true,
    keyring_pending: true,
  });
  expect(paneOf(running)?.heading).toBe("Waiting for this computer's keyring…");
});

test("a pane has nothing to say for a connection that works, or one that is not chosen yet", () => {
  expect(paneOf(view())).toBeUndefined();
  expect(paneOf(view({ mode: "remote", target: "https://pluxy.example", signed_in: true }))).toBeUndefined();
  expect(
    paneOf(
      managed({ state: "running", version: "0.1.0" }, { target: "http://127.0.0.1:1", signed_in: true }),
    ),
  ).toBeUndefined();
});

test("the pane's buttons send what they say, show their failure in the pane and wait while they work", async () => {
  let answer: (c: Connection) => void = noop;
  const changed: Connection[] = [];
  const stopped = managed({ state: "stopped", version: "0.1.0" });
  const m = await mount(<NotRunningPane connection={stopped} onChange={(c) => changed.push(c)} />, {
    core_start: () => new Promise<Connection>((resolve) => (answer = resolve)),
  });
  await m.click("Start pluxy");
  expect(m.commands("core_start")).toEqual([{}]);
  expect(m.labels()).toContain("Starting…");
  expect((m.button("Starting…") as FakeNode).disabled).toBe(true);
  const failed = managed(
    { state: "stopped", version: "0.1.0", detail: "exited with status 1" },
    { error: "exited with status 1" },
  );
  await act(async () => answer(failed));
  await settle();
  expect(changed).toEqual([failed]);
  expect(m.labels()).toContain("Start pluxy");
  expect(m.text()).toContain("exited with status 1");
});

test("Try again checks the saved address and can sign in from the local config", async () => {
  const url = "http://127.0.0.1:8317";
  const offline = view({ mode: "local", url, target: url, error: "The connection to pluxy failed (I/O)." });
  const online = view({ mode: "local", url, target: url, signed_in: true, local_key: true });
  const changed: Connection[] = [];
  let result: KeyEntryResult = { status: "error", connection: offline };
  const m = await mount(<NotRunningPane connection={offline} onChange={(c) => changed.push(c)} />, {
    key_entry: (): KeyEntryResult => result,
  });
  expect(m.text()).not.toContain("management key");
  await m.click("Try again");
  expect(m.text()).toContain("pluxy still isn’t answering.");
  expect(changed).toEqual([]);
  result = { status: "signed_in", connection: online };
  await m.click("Try again");
  expect(m.commands("key_entry")).toEqual([{ change: null }, { change: null }]);
  expect(changed).toEqual([online]);
});

test("retry switches between a stopped server and a refused key on both connection screens", async () => {
  const url = "http://127.0.0.1:8317";
  const saved = view({ mode: "local", url, target: url });
  const offline = { ...saved, error: "The connection to pluxy failed (I/O)." };
  const refused = { ...saved, error: "This management key was not accepted." };
  for (const Screen of [NotRunningPane, ConnectionPage]) {
    function SavedConnection() {
      const [connection, change] = useState(saved);
      return <Screen connection={connection} onChange={change} />;
    }
    let result: KeyEntryResult = { status: "error", connection: offline };
    const m = await mount(<SavedConnection />, settings({ key_entry: () => result }));
    await m.click("Enter management key");
    expect(m.text()).toContain("pluxy on this computer is not answering");
    expect(m.labels()).not.toContain("Enter management key");
    result = { status: "wrong_key", connection: refused };
    await m.click("Try again");
    expect(m.text()).not.toContain("not answering");
    expect(m.text()).toContain("That pluxy refused the key.");
    expect(m.labels()).toContain("Enter management key");
    restoreDom();
  }
});

test("Enter management key opens the native key window and sends no change; a refused key says so in the pane", async () => {
  const signedOut = view({ mode: "remote", url: "https://pluxy.example", target: "https://pluxy.example" });
  const m = await mount(<NotRunningPane connection={signedOut} onChange={noop} />, {
    key_entry: (): KeyEntryResult => ({ status: "wrong_key", connection: signedOut }),
  });
  await m.click("Enter management key");
  expect(m.commands("key_entry")).toEqual([{ change: null }]);
  expect(m.text()).toContain("That pluxy refused the key. Check it and try again.");
});

test("the start screen and Where pluxy runs name the program the app can use", async () => {
  const adopt = "/opt/My {tools}/pluxy";
  const missing = managed({ state: "missing", adopt, detail: MISSING, background: false });
  for (const Screen of [NotRunningPane, ConnectionPage]) {
    const m = await mount(<Screen connection={missing} onChange={noop} />, settings());
    expect(m.text()).toContain(`There is a pluxy program at ${adopt}. The app can copy it in and run it.`);
    expect(m.text()).not.toContain("{path}");
    restoreDom();
  }
});

test("Use this program asks the native side, then waits for its confirmation window to end", async () => {
  const missing = managed({ state: "missing", adopt: "/opt/pluxy/pluxy", detail: MISSING });
  const m = await mount(<NotRunningPane connection={missing} onChange={noop} />, { core_adopt: null });
  await m.click("Use this program");
  expect(m.commands("core_adopt")).toEqual([{}]);
  expect(m.labels()).toContain("Answer the confirmation window…");
  expect((m.button("Answer the confirmation window…") as FakeNode).disabled).toBe(true);
});

test("Change where pluxy runs is a link to Where pluxy runs", async () => {
  const m = await mount(<NotRunningPane connection={managed({ state: "stopped" })} onChange={noop} />);
  const link = all(m.root, "a").find((a) => a.textContent === "Change where pluxy runs");
  expect(link && m.attr(link, "href")).toBe("#/settings/connection");
});

function notRunning(c: Connection, onChange: (c: Connection) => void = noop) {
  const themes = {
    resolved: { layout: { nav: "sidebar", tabs: "top" } },
    connect: () => () => {},
    subscribe: () => () => {},
    refresh: async () => {},
  } as unknown as ThemeState;

  return (
    <StartupStoreContext.Provider value={createStartupStore()}>
      <NotRunning
        connection={c}
        onChange={onChange}
        themes={themes}
        brand="pluxy"
        device={<p>Add-ons body</p>}
      />
    </StartupStoreContext.Provider>
  );
}

test("a clean desktop without a bundled program explains how to install pluxy and connects to a running copy", async () => {
  const missing = managed({ state: "missing", detail: MISSING, background: false });
  const url = "http://127.0.0.1:7589";
  const local = view({ mode: "local", url, target: url, signed_in: true });
  const changed: Connection[] = [];
  const onChange = (c: Connection) => changed.push(c);
  const m = await mount(
    <FirstLaunch connection={view()} onChange={onChange} />,
    settings({
      connection_set: missing,
      core_versions: versions({ installed: [] }),
      key_entry: { status: "signed_in", connection: local } satisfies KeyEntryResult,
    }),
  );
  const choice = m.button(HERE).textContent;
  await m.click(HERE);
  expect(m.commands("connection_set")).toEqual([{ change: { mode: "managed" } }]);
  expect(changed).toEqual([missing]);
  const screen = notRunning(need(changed[0], "no reply"), onChange);
  await m.show(screen);
  expect(m.text()).toContain("install pluxy separately");
  expect(m.text()).toContain("docs/user/install.md");
  expect(m.text()).toContain("pluxy serve");
  expect(m.text()).toContain("address and management key");
  expect(choice).not.toContain("Nothing to type");
  const link = m.button("Connect to a pluxy that is already running");
  location.hash = need(m.attr(link, "href"), "no connection link");
  expect(location.hash).toBe("#/settings/connection");
  await m.show(null);
  await m.show(screen);
  expect(m.labels()).toContain("Connect");
  expect(m.text()).not.toContain("This app runs pluxy");
  expect(m.text()).not.toContain("Switching stops");
  expect(m.commands("core_install")).toEqual([]);
  expect(m.commands("core_adopt")).toEqual([]);
  expect(m.commands("key_entry")).toEqual([]);
  await m.input("Address", url);
  await m.submit();
  expect(m.commands("key_entry")).toEqual([{ change: { mode: "local", url, ca_file: undefined } }]);
  expect(changed).toEqual([missing, local]);
});

test("the no-connection screen shows Where pluxy runs at #/settings/connection, and not at the old #/connection", async () => {
  const m = await mount(null, settings());
  const screen = notRunning(managed({ state: "stopped" }));
  const headings = async (hash: string) => {
    await m.show(null);
    (globalThis as { location: { hash: string } }).location.hash = hash;
    await m.show(screen);
    return all(m.root, "h1").map((h) => h.textContent);
  };
  for (const hash of ["", "#/connection", "#/settings"])
    expect(await headings(hash)).not.toContain("Where pluxy runs");
  expect(await headings("#/settings/connection")).toContain("Where pluxy runs");
});

test("in safe mode the pane links to Add-ons; otherwise it does not offer them", async () => {
  const stopped = managed({ state: "stopped" });
  const safe = await mount(<NotRunningPane connection={stopped} onChange={noop} safeMode />);
  expect(safe.text()).toContain("Safe mode is on: add-ons are paused.");
  const link = all(safe.root, "a").find((a) => a.textContent === "Open Add-ons");
  expect(link && safe.attr(link, "href")).toBe("#/device");
  const plain = await mount(<NotRunningPane connection={stopped} onChange={noop} />);
  expect(plain.text()).not.toContain("Add-ons");
});

const startup = (over: Partial<StartupView> = {}): StartupView => ({
  autostart_enabled: false,
  silent_start_enabled: false,
  start_core_on_launch: true,
  registration_owned: false,
  registration_conflict: false,
  sign_in: true,
  ...over,
});
const windowPrefs = (over: Partial<WindowPreferences> = {}): WindowPreferences => ({
  close_behavior: "minimize-to-tray",
  tray: true,
  ask_without_tray: true,
  ...over,
});
const versions = (over: Partial<Versions> = {}): Versions => ({
  available: [],
  installed: [{ id: "0.1.0", kind: "bundled", version: "0.1.0" }],
  ...over,
});
const running = managed(
  { state: "running", version: "0.1.0", pid: 4242 },
  { target: "http://127.0.0.1:41000", signed_in: true },
);
const remote = view({
  mode: "remote",
  url: "https://pluxy.example",
  target: "https://pluxy.example",
  signed_in: true,
  remembered: true,
});
const page = (c: Connection) => <ConnectionPage connection={c} onChange={noop} />;
const appRows = (c: Connection) => <AppRows connection={c} />;
const settings = (over: Handlers = {}): Handlers => ({
  startup_get: startup(),
  background_get: { state: "off" } satisfies Background,
  window_get: windowPrefs(),
  core_versions: versions(),
  ...over,
});

const row = (m: Awaited<ReturnType<typeof mount>>, name: string) =>
  need(
    rows(m).find((r) => r.name === name),
    `no row ${name}`,
  );

function whereRadios(m: Awaited<ReturnType<typeof mount>>) {
  return all(m.root, "label")
    .filter((l) => m.attr(l, "class") === "where-choice-head")
    .map((l) => all(l, "input")[0] as FakeNode);
}

const need = <T,>(value: T | undefined | null, what: string): T => {
  if (value === undefined || value === null) throw new Error(what);
  return value;
};

function rows(m: Awaited<ReturnType<typeof mount>>) {
  return all(m.root, "div")
    .filter((d) => m.attr(d, "data-part") === "setting-row")
    .map((d) => ({
      name: all(d, "span").find((s) => m.attr(s, "class") === "setting-name")?.textContent as string,
      node: d,
    }));
}

test("Where pluxy runs for the app's own pluxy: its state, who runs it, one action, and the settings that apply", async () => {
  const m = await mount(page(running), settings());
  expect(m.text()).toContain("Running on this computer");
  expect(m.text()).toContain("http://127.0.0.1:41000");
  expect(m.text()).toContain("0.1.0");
  expect(m.text()).toContain("This app runs pluxy and stops it when you quit the app.");
  expect(m.text()).toContain("Starting pluxy");
  expect(m.labels()).toContain("Restart pluxy");
  expect(rows(m).map((r) => r.name)).toEqual([
    "Start pluxy with the app",
    "Keep pluxy running when the app is closed",
  ]);
  for (const word of ["Core", "Silent launch", "Launch at startup", "Minimize to tray", "Exit app"])
    expect(m.text()).not.toContain(word);
  await m.click("Restart pluxy");
  expect(m.commands("core_restart")).toEqual([{}]);
});

test("Open in browser shows only for the app's own running pluxy, asks the native side, and shows its failure", async () => {
  const holdsLocalKey = { ...running, local_key: true };
  const m = await mount(page(holdsLocalKey), settings({ panel_open: null }));
  await m.click("Open in browser");
  expect(m.commands("panel_open")).toEqual([{}]);
  const failing = await mount(
    page(holdsLocalKey),
    settings({ panel_open: () => Promise.reject("pluxy answered 503") }),
  );
  await failing.click("Open in browser");
  expect(failing.text()).toContain("pluxy answered 503");
  for (const c of [
    running,
    { ...remote, local_key: true },
    view({
      mode: "local",
      url: "http://127.0.0.1:8317",
      target: "http://127.0.0.1:8317",
      signed_in: true,
      local_key: true,
    }),
    managed(
      { state: "stopped", version: "0.1.0" },
      { target: "http://127.0.0.1:41000", signed_in: true, local_key: true },
    ),
    { ...holdsLocalKey, signed_in: false },
  ]) {
    const other = await mount(page(c), settings());
    expect(other.labels()).not.toContain("Open in browser");
  }
});

test("for a pluxy the app only connects to, Starting pluxy is not drawn, and its action is Sign out", async () => {
  const m = await mount(page(remote), settings());
  expect(rows(m).map((r) => r.name)).toEqual([]);
  expect(m.text()).not.toContain("Starting pluxy");
  expect(m.text()).toContain("Connected to pluxy.example");
  expect(m.text()).toContain("Over https.");
  expect(m.labels()).not.toContain("Restart pluxy");
  const local = await mount(
    page(
      view({ mode: "local", url: "http://127.0.0.1:8317", target: "http://127.0.0.1:8317", signed_in: true }),
    ),
    settings(),
  );
  expect(local.text()).toContain("Connected to pluxy on this computer");
  expect(local.text()).toContain("It runs on its own; the app only connects to it.");
  expect(local.text()).not.toContain("Starting pluxy");
  const generalRemote = await mount(appRows(remote), settings());
  expect(rows(generalRemote).map((r) => r.name)).toEqual([
    "Open at sign-in",
    "Start in the tray",
    "When you close the window",
  ]);
  expect(generalRemote.text()).toContain(
    "pluxy keeps running either way; this only decides whether the app stays in the tray.",
  );
});

test("while the app shows its home, Where pluxy runs describes your home and offers no change of where pluxy runs", async () => {
  const home = view({
    mode: "remote",
    url: "http://100.101.102.103:7589",
    target: "http://100.101.102.103:7589",
    signed_in: true,
    remembered: true,
    home: "server",
  });
  const m = await mount(page(home), settings());
  expect(m.text()).toContain("Connected to 100.101.102.103:7589");
  expect(m.labels()).toContain("Enter it again");
  expect(whereRadios(m)).toEqual([]);
  expect(all(m.root, "form")).toEqual([]);
  expect(m.text()).not.toContain("Connect to a pluxy that is already running");
});

test("a failed action's message sits beside it and the page keeps its fields", async () => {
  const stopped = managed({ state: "stopped", version: "0.1.0" });
  const m = await mount(
    page(stopped),
    settings({ core_start: () => Promise.reject("could not start: no space left") }),
  );
  await m.click("Start pluxy");
  expect(m.text()).toContain("could not start: no space left");
  expect(m.labels()).toContain("Start pluxy");
});

test("Where: choosing this computer explains what changes for the app and for tools connected directly", async () => {
  const m = await mount(page(remote), settings({ connection_set: () => remote }));
  const titles = all(m.root, "label")
    .filter((l) => m.attr(l, "class") === "where-choice-head")
    .map((l) => all(l, "b")[0]?.textContent);
  expect(titles).toEqual(["On this computer", "Connect to a pluxy that is already running"]);
  expect(all(m.root, "form").map((f) => m.attr(f, "aria-label"))).toEqual([
    "Connect to a pluxy that is already running",
  ]);
  expect(m.labels()).not.toContain("Switch to this computer");
  expect(m.labels()).toContain("Connected");
  expect(all(m.root, "input").map((i) => i.value)).toContain("https://pluxy.example");
  const radios = whereRadios(m);
  expect(radios.length).toBe(2);
  need(radios[0], "no radio").checked = true;
  await m.fire(radios[0] as FakeNode, "change");
  expect(m.text()).toContain("The app will manage its own pluxy on this computer.");
  expect(m.text()).toContain("Tools connected directly to pluxy.example will keep using that address.");
  expect(m.labels()).toContain("Switch to this computer");
  expect(m.labels()).not.toContain("Connected");
  await m.click("Switch to this computer");
  expect(m.commands("connection_set")).toEqual([{ change: { mode: "managed" } }]);
});

test("switching from a separate local pluxy identifies the address tools keep using", async () => {
  const address = "http://127.0.0.1:45851";
  const m = await mount(page({ ...remote, mode: "local", target: address, url: address }), settings());
  const here = need(whereRadios(m)[0], "no radio");
  here.checked = true;
  await m.fire(here, "change");
  expect(m.text()).toContain("Tools connected directly to 127.0.0.1:45851 will keep using that address.");
});

test("Hide names masks the connected host and the switch message but keeps the port", async () => {
  const address = "http://studio.test:33791";
  const m = await mount(
    <PrivacyContext.Provider value={privacyMasks(true)}>
      {page({ ...remote, target: address, url: address, link: "plain" })}
    </PrivacyContext.Provider>,
    settings(),
  );
  expect(all(m.root, "input").map((i) => i.value)).toContain(address);
  const here = need(whereRadios(m)[0], "no radio");
  here.checked = true;
  await m.fire(here, "change");
  expect(m.text()).not.toContain("studio.test");
  expect(m.text()).toContain("Tools connected directly to st***st:33791");
  expect(m.attr(m.button("Copy"), "aria-label")).toBe("Copy http://st***st:33791");
});

test("switching away from the app's own pluxy says it stops, and the form there is the first launch form", async () => {
  const m = await mount(page(running), settings());
  const radios = whereRadios(m);
  need(radios[1], "no radio").checked = true;
  await m.fire(radios[1] as FakeNode, "change");
  expect(m.text()).toContain("Switching stops the pluxy this app runs.");
  expect(m.labels()).toContain("Connect");
  expect(m.text()).toContain("Next, a window asks for its management key.");
});

test("Where pluxy runs keeps showing the native side's own message when signed in with an error", async () => {
  const m = await mount(page({ ...running, error: "the key could not be kept on this device" }), settings());
  expect(m.text()).toContain("the key could not be kept on this device");
});

test("a different pluxy at the current address needs a key before the form says Connected", async () => {
  const m = await mount(page({ ...remote, other_core: true }), settings());
  expect(m.text()).toContain("A different pluxy answers at pluxy.example");
  expect(m.labels()).toContain("Enter management key");
  expect(m.labels()).toContain("Current address");
  expect(m.labels()).not.toContain("Connected");
  await m.show(page(remote));
  expect(m.labels()).toContain("Connected");
});

test("a saved Tailscale connection reports when Tailscale cannot reach it", async () => {
  const m = await mount(page({ ...remote, link: "tailscale_off" }), settings());
  expect(m.text()).toContain("Tailscale unavailable");
  expect(m.text()).not.toContain("Connected to pluxy.example");
  expect(m.text()).toContain("nothing is sent unless Tailscale is on and reaches it");
  expect(m.labels()).toContain("Current address");
  expect(m.labels()).not.toContain("Connected");
});

test("each row is disabled until the native side has answered, and none shows a value nobody read", async () => {
  const m = await mount(
    <>
      {appRows(running)}
      {page(running)}
    </>,
    {
      startup_get: never,
      background_get: never,
      window_get: never,
      core_versions: versions(),
    },
  );
  const shown = rows(m);
  expect(shown.map((r) => r.name)).toEqual([
    "Open at sign-in",
    "Start in the tray",
    "When you close the window",
    "Start pluxy with the app",
    "Keep pluxy running when the app is closed",
  ]);
  for (const r of shown) {
    expect(all(r.node, "input")).toEqual([]);
    expect(r.node.textContent).toContain("Reading…");
  }
});

test("a setting that cannot be read says so on its row, with a way to try again", async () => {
  const m = await mount(page(running), settings({ startup_get: () => Promise.reject("no such file") }));
  expect(m.text()).toContain("The app could not read this setting. no such file");
  expect(m.labels()).toContain("Try again");
});

test("Start in the tray is off until Open at sign-in is on, and the row says why", async () => {
  const m = await mount(appRows(running), settings());
  const tray = row(m, "Start in the tray");
  expect(tray.node.textContent).toContain("Turn on Open at sign-in first.");
  expect(tray.node.textContent).toContain("At sign-in, starts in the tray instead of opening this window.");
  expect(all(tray.node, "fieldset").some((f) => f.disabled)).toBe(true);
  const on = await mount(appRows(running), settings({ startup_get: startup({ autostart_enabled: true }) }));
  const enabled = row(on, "Start in the tray");
  expect(enabled.node.textContent).not.toContain("Turn on Open at sign-in first.");
  expect(all(enabled.node, "fieldset").some((f) => f.disabled)).toBe(false);
});

test("with no tray, Start in the tray and the close choice say why they are off", async () => {
  const m = await mount(
    appRows(running),
    settings({ startup_get: startup({ autostart_enabled: true }), window_get: windowPrefs({ tray: false }) }),
  );
  const tray = row(m, "Start in the tray");
  expect(tray.node.textContent).toContain("This desktop has no tray.");
  const close = row(m, "When you close the window");
  expect(close.node.textContent).toContain(
    "This desktop has no tray, so closing the window quits the app. It asks first, because that stops pluxy.",
  );
  expect(all(close.node, "fieldset").some((f) => f.disabled)).toBe(true);
  const other = await mount(appRows(remote), settings({ window_get: windowPrefs({ tray: false }) }));
  const closeOther = row(other, "When you close the window");
  expect(closeOther.node.textContent).toContain(
    "This desktop has no tray, so closing the window quits the app.",
  );
  expect(closeOther.node.textContent).not.toContain("It asks first");
});

test("a setting saves when it is changed, with no Save button, and turning Open at sign-in off turns the tray choice off", async () => {
  let saved = startup({ autostart_enabled: true, silent_start_enabled: true });
  const m = await mount(
    appRows(running),
    settings({
      startup_get: () => saved,
      startup_set: (args: Record<string, unknown> | undefined) => {
        saved = { ...saved, ...(args?.preferences as object) };
        return saved;
      },
    }),
  );
  for (const r of rows(m)) expect(all(r.node, "button").map((b) => b.textContent)).not.toContain("Save");
  const signIn = row(m, "Open at sign-in");
  const box = all(signIn.node, "input")[0] as FakeNode;
  box.checked = false;
  await m.fire(box, "change");
  expect(m.commands("startup_set")).toEqual([
    {
      preferences: { autostart_enabled: false, silent_start_enabled: false, start_core_on_launch: true },
    },
  ]);
});

test("shared startup store: saving a row in General does not get undone when saving a row in Starting pluxy", async () => {
  let saved = startup({ autostart_enabled: false, silent_start_enabled: false, start_core_on_launch: true });
  const store = createStartupStore();
  const m = await mount(
    <StartupStoreContext.Provider value={store}>
      <AppRows connection={running} />
      <CoreStartRows />
    </StartupStoreContext.Provider>,
    settings({
      startup_get: () => saved,
      startup_set: (args: Record<string, unknown> | undefined) => {
        saved = { ...saved, ...(args?.preferences as object) };
        return saved;
      },
    }),
  );
  const signIn = all(row(m, "Open at sign-in").node, "input")[0] as FakeNode;
  signIn.checked = true;
  await m.fire(signIn, "change");
  const withApp = all(row(m, "Start pluxy with the app").node, "input")[0] as FakeNode;
  withApp.checked = false;
  await m.fire(withApp, "change");
  expect(m.commands("startup_set")).toEqual([
    {
      preferences: { autostart_enabled: true, silent_start_enabled: false, start_core_on_launch: true },
    },
    {
      preferences: { autostart_enabled: true, silent_start_enabled: false, start_core_on_launch: false },
    },
  ]);
});

test("a failed startup save puts the control back and shows the reason under the row", async () => {
  const m = await mount(
    page(running),
    settings({ startup_set: () => Promise.reject("the sign-in entry could not be written") }),
  );
  const withApp = row(m, "Start pluxy with the app");
  const box = all(withApp.node, "input")[0] as FakeNode;
  expect(box.checked).toBe(true);
  box.checked = false;
  await m.fire(box, "change");
  const after = row(m, "Start pluxy with the app");
  expect(after.node.textContent).toContain("the sign-in entry could not be written");
  expect((all(after.node, "input")[0] as FakeNode).checked).toBe(true);
  expect(after.node.textContent).not.toContain("Saving…");
});

test("the close choice saves on change, and a failed save goes back with the reason", async () => {
  let fail = false;
  const m = await mount(
    appRows(running),
    settings({
      window_set: (args: Record<string, unknown> | undefined) => {
        if (fail) return Promise.reject("window settings could not be written");
        return windowPrefs({ close_behavior: args?.closeBehavior as WindowPreferences["close_behavior"] });
      },
    }),
  );
  const choose = async (value: string) => {
    const close = row(m, "When you close the window");
    const radio = all(close.node, "input").find((i) => i.value === value) as FakeNode;
    radio.checked = true;
    await m.fire(radio, "change");
  };
  const checked = () => all(row(m, "When you close the window").node, "input").find((i) => i.checked)?.value;
  expect(checked()).toBe("minimize-to-tray");
  await choose("exit");
  expect(m.commands("window_set")).toEqual([{ closeBehavior: "exit" }]);
  expect(checked()).toBe("exit");
  fail = true;
  await choose("ask");
  expect(checked()).toBe("exit");
  expect(m.text()).toContain("window settings could not be written");
  expect(all(row(m, "When you close the window").node, "label").map((l) => l.textContent)).toEqual(
    expect.arrayContaining(["Keep in the tray", "Quit (stops pluxy)", "Ask"]),
  );
});

test("a local build offers no Open at sign-in: one line says it opens with its start, and Start in the tray is not drawn", async () => {
  const m = await mount(appRows(running), settings({ startup_get: startup({ sign_in: false }) }));
  expect(rows(m).map((r) => r.name)).toEqual(["Open at sign-in", "When you close the window"]);
  const signIn = row(m, "Open at sign-in");
  expect(signIn.node.textContent).toContain(
    "This local build opens only with its start command, not at sign-in.",
  );
  expect(signIn.node.textContent).not.toContain("Opens this app when you sign in to the computer.");
  expect(all(signIn.node, "input")).toEqual([]);
  expect(all(signIn.node, "button")).toEqual([]);
});

test("Keep pluxy running asks the native side to turn the service on or off, and shows where its log is while on", async () => {
  let now: Background = { state: "off" };
  const m = await mount(
    page(running),
    settings({
      background_get: () => now,
      background_set: (args: Record<string, unknown> | undefined) => {
        now = args?.on ? { state: "on", logs: "journalctl --user -u pluxy.service" } : { state: "off" };
        return now;
      },
    }),
  );
  const keep = () => row(m, "Keep pluxy running when the app is closed");
  expect(keep().node.textContent).toContain(
    "Runs pluxy as a background service of your user, so your coding tools keep working with the app closed. It starts when the computer starts and comes back if it stops.",
  );
  expect(keep().node.textContent).not.toContain("journalctl");
  const box = () => all(keep().node, "input")[0] as FakeNode;
  expect(box().checked).toBe(false);
  box().checked = true;
  await m.fire(box(), "change");
  expect(m.commands("background_set")).toEqual([{ on: true }]);
  expect(box().checked).toBe(true);
  expect(keep().node.textContent).toContain("Its log: journalctl --user -u pluxy.service");
  box().checked = false;
  await m.fire(box(), "change");
  expect(m.commands("background_set")).toEqual([{ on: true }, { on: false }]);
  expect(box().checked).toBe(false);
  expect(keep().node.textContent).not.toContain("journalctl");
});

test("Keep pluxy running names another pluxy's background service and offers a button that takes it out", async () => {
  let now: Background = { state: "taken", config: "/home/a/.pluxy/config.json", asked: false };
  const m = await mount(
    page(running),
    settings({
      background_get: () => now,
      background_remove_taken: () => {
        now = { state: "off" };
        return now;
      },
    }),
  );
  const keep = () => row(m, "Keep pluxy running when the app is closed");
  expect(keep().node.textContent).toContain(
    "Another pluxy already runs in the background on this computer, with the config /home/a/.pluxy/config.json.",
  );
  expect(keep().node.textContent).not.toContain("pluxy service remove");
  expect(all(keep().node, "input")).toEqual([]);
  await m.click("Remove it");
  expect(m.commands("background_remove_taken")).toEqual([{ config: "/home/a/.pluxy/config.json" }]);
  expect(keep().node.textContent).not.toContain("Another pluxy already runs in the background");
  expect(keep().node.textContent).toContain("Runs pluxy as a background service of your user");
  expect(all(keep().node, "input").length).toBe(1);
});

test("Keep pluxy running says the setup's request waits for another pluxy's service, and is on once that is removed", async () => {
  let now: Background = { state: "taken", config: "/home/a/.pluxy/config.json", asked: true };
  const m = await mount(
    page(running),
    settings({
      background_get: () => now,
      background_remove_taken: () => {
        now = { state: "on", logs: "journalctl --user -u pluxy.service" };
        return now;
      },
    }),
  );
  const keep = () => row(m, "Keep pluxy running when the app is closed");
  expect(keep().node.textContent).toContain(
    "The setup asked to keep pluxy running in the background, but another pluxy already runs there, with the config /home/a/.pluxy/config.json. Only one can: remove it, and this pluxy takes its place.",
  );
  await m.click("Remove it");
  const box = () => all(keep().node, "input")[0] as unknown as { checked: boolean };
  expect(box().checked).toBe(true);
  expect(keep().node.textContent).toContain("Its log: journalctl --user -u pluxy.service");
});

test("Keep pluxy running shows why removing another pluxy's background service failed", async () => {
  const m = await mount(
    page(running),
    settings({
      background_get: { state: "taken", config: "/home/a/.pluxy/config.json", asked: false },
      background_remove_taken: () => Promise.reject("the service manager refused"),
    }),
  );
  await m.click("Remove it");
  expect(row(m, "Keep pluxy running when the app is closed").node.textContent).toContain(
    "the service manager refused",
  );
});

test("Keep pluxy running offers no removal when the other config is unknown", async () => {
  for (const config of [null, "", "   "]) {
    const m = await mount(
      page(running),
      settings({ background_get: { state: "taken", config, asked: true } }),
    );
    const keep = row(m, "Keep pluxy running when the app is closed").node;
    expect(keep.textContent).toContain("The app could not identify the other service's config.");
    expect(keep.textContent).not.toContain("Remove it");
    expect(m.commands("background_remove_taken")).toEqual([]);
  }
});

test("Keep pluxy running refreshes a changed service before another removal", async () => {
  const first = String.raw`C:\Users\A $& B\config.json`;
  const second = String.raw`C:\Users\C\config.json`;
  let config = first;
  const m = await mount(
    page(running),
    settings({
      background_get: () => ({ state: "taken", config, asked: false }),
      background_remove_taken: () => {
        config = second;
        return Promise.reject("The background service changed. Check the config and try again.");
      },
    }),
  );
  const keep = () => row(m, "Keep pluxy running when the app is closed").node.textContent;
  expect(keep()).toContain(first);
  await m.click("Remove it");
  expect(m.commands("background_remove_taken")).toEqual([{ config: first }]);
  expect(keep()).toContain("The background service changed.");
  expect(keep()).toContain(second);
  expect(keep()).not.toContain(first);
});

function watchScrolls() {
  const shown: FakeNode[] = [];
  const proto = FakeNode.prototype as unknown as { scrollIntoView?: unknown };
  proto.scrollIntoView = function (this: FakeNode) {
    shown.push(this);
  };
  return { shown, [Symbol.dispose]: () => delete proto.scrollIntoView };
}

test("when Keep pluxy running restarts pluxy and the page is drawn again, the row is back in view with pluxy's answer", async () => {
  using scrolls = watchScrolls();
  let now = 1_000_000;
  const store = createKeepRunningStore(() => now);
  const drawn = () => (
    <KeepRunningStoreContext.Provider value={store}>{page(running)}</KeepRunningStoreContext.Provider>
  );
  let fail: (why: string) => void = () => {};
  const m = await mount(
    drawn(),
    settings({
      background_set: () =>
        new Promise<Background>((_, reject) => {
          fail = reject;
        }),
    }),
  );
  const keep = () => row(m, "Keep pluxy running when the app is closed").node;
  const box = all(keep(), "input")[0] as FakeNode;
  box.checked = true;
  await m.fire(box, "change");
  await act(async () => fail("systemd did not load pluxy.service"));
  await settle();
  expect(keep().textContent).toContain("systemd did not load pluxy.service");
  expect(scrolls.shown).toEqual([]);
  await m.show(null);
  now += 2_000;
  await m.show(drawn());
  expect(scrolls.shown.length).toBe(1);
  expect(keep().contains(scrolls.shown[0] ?? null)).toBe(true);
  expect(keep().textContent).toContain("systemd did not load pluxy.service");
  await m.show(null);
  now += 60_000;
  await m.show(drawn());
  expect(scrolls.shown.length).toBe(1);
  expect(keep().textContent).not.toContain("systemd did not load pluxy.service");
});

test("a page drawn again while Keep pluxy running is still being saved shows the row in view with the value being saved", async () => {
  using scrolls = watchScrolls();
  const store = createKeepRunningStore();
  const drawn = () => (
    <KeepRunningStoreContext.Provider value={store}>{page(running)}</KeepRunningStoreContext.Provider>
  );
  let answer: (b: Background) => void = () => {};
  const m = await mount(
    drawn(),
    settings({
      background_set: () =>
        new Promise<Background>((resolve) => {
          answer = resolve;
        }),
    }),
  );
  const keep = () => row(m, "Keep pluxy running when the app is closed").node;
  const box = all(keep(), "input")[0] as FakeNode;
  box.checked = true;
  await m.fire(box, "change");
  await m.show(null);
  await m.show(drawn());
  expect(scrolls.shown.length).toBe(1);
  expect(keep().contains(scrolls.shown[0] ?? null)).toBe(true);
  expect((all(keep(), "input")[0] as FakeNode).checked).toBe(true);
  expect(m.commands("background_get").length).toBe(1);
  await act(async () => answer({ state: "on", logs: "journalctl --user -u pluxy.service" }));
  await settle();
  expect(keep().textContent).toContain("Its log: journalctl --user -u pluxy.service");
  expect(m.commands("background_set")).toEqual([{ on: true }]);
});

test("a failed Keep pluxy running shows pluxy's reason and reads the setting again", async () => {
  const m = await mount(
    page(running),
    settings({
      background_set: () =>
        Promise.reject("127.0.0.1:8400 is in use by another program, so the service could not listen there"),
    }),
  );
  const keep = () => row(m, "Keep pluxy running when the app is closed");
  const box = all(keep().node, "input")[0] as FakeNode;
  box.checked = true;
  await m.fire(box, "change");
  expect(keep().node.textContent).toContain(
    "127.0.0.1:8400 is in use by another program, so the service could not listen there",
  );
  expect((all(keep().node, "input")[0] as FakeNode).checked).toBe(false);
  expect(m.commands("background_get").length).toBe(2);
});

test("Keep pluxy running is off with pluxy's reason where it cannot run, and not drawn where it does not apply", async () => {
  const reason = "there is no systemd user manager for someone to run pluxy's service";
  const m = await mount(page(running), settings({ background_get: { state: "unavailable", reason } }));
  const keep = row(m, "Keep pluxy running when the app is closed");
  expect(keep.node.textContent).toContain(reason);
  expect(all(keep.node, "fieldset").some((f) => f.disabled)).toBe(true);
  const hidden = await mount(page(running), settings({ background_get: { state: "hidden" } }));
  expect(rows(hidden).map((r) => r.name)).not.toContain("Keep pluxy running when the app is closed");
  const other = await mount(page(remote), settings());
  expect(other.commands("background_get")).toEqual([]);
});

test("while pluxy runs in the background, the page says quitting leaves it running and switching takes it out", async () => {
  const background = managed(
    { state: "running", version: "0.1.0", background: true },
    { target: "http://127.0.0.1:41000", signed_in: true },
  );
  const m = await mount(
    <>
      {appRows(background)}
      {page(background)}
    </>,
    settings({ background_get: { state: "on", logs: "journalctl --user -u pluxy.service" } }),
  );
  expect(m.text()).toContain("pluxy runs in the background and keeps running when you quit the app.");
  expect(m.text()).not.toContain("This app runs pluxy and stops it when you quit the app.");
  expect(row(m, "When you close the window").node.textContent).toContain(
    "pluxy keeps running either way; this only decides whether the app stays in the tray.",
  );
  const radios = whereRadios(m);
  need(radios[1], "no radio").checked = true;
  await m.fire(radios[1] as FakeNode, "change");
  expect(m.text()).toContain(
    "Switching stops the pluxy this app runs and takes it out of the background, so it no longer starts with the computer.",
  );
});

test("another program owning the sign-in entry shows as a warning under Open at sign-in", async () => {
  const m = await mount(
    appRows(running),
    settings({ startup_get: startup({ registration_conflict: true }) }),
  );
  expect(m.text()).toContain("Another program owns the sign-in entry, so the app leaves it alone.");
});

test("the versions list puts the program to adopt first, and a change disables every button until its outcome arrives", async () => {
  let current = versions({
    available: [{ version: "0.2.0" }, { version: "0.0.9" }],
    installed: [
      { id: "0.1.0", kind: "bundled", version: "0.1.0" },
      { id: "0.0.9", kind: "signed", version: "0.0.9" },
    ],
    previous: "0.0.9",
    source: "/srv/releases.json",
    outcome: { seq: 1, action: "install", version: "0.0.9", result: "done" },
  });
  const m = await mount(
    page({ ...running, core: { ...need(running.core, "no core"), adopt: "/opt/pluxy/pluxy" } }),
    settings({ core_versions: () => current, core_rollback: null }),
  );
  expect(m.text()).toContain("Versions of pluxy on this computer");
  expect(m.text()).toContain("Came with the app");
  expect(m.text()).toContain("Running");
  expect(m.text()).toContain("Previous");
  expect(m.text()).toContain("Process 4242");
  expect(m.text()).toContain("Done");
  expect(m.labels().filter((l) => /version|program|Install/.test(l))).toEqual([
    "Use this program",
    "Switch to this version",
    "Install again",
    "Install 0.2.0",
  ]);
  await m.click("Switch to this version");
  expect(m.commands("core_rollback")).toEqual([{ version: "0.0.9" }]);
  expect(m.text()).toContain("Answer the confirmation window pluxy opened.");
  for (const l of ["Use this program", "Switch to this version", "Install again", "Install 0.2.0"])
    expect((m.button(l) as FakeNode).disabled).toBe(true);
  expect(m.text()).not.toContain("Done");
  current = { ...current, outcome: { seq: 2, action: "rollback", version: "0.0.9", result: "cancelled" } };
  await m.show(
    page({
      ...running,
      core: { ...need(running.core, "no core"), adopt: "/opt/pluxy/pluxy", detail: undefined },
    }),
  );
  expect(m.text()).not.toContain("Answer the confirmation window pluxy opened.");
  expect(m.text()).toContain("Cancelled: nothing changed");
  for (const l of ["Use this program", "Switch to this version", "Install again", "Install 0.2.0"])
    expect((m.button(l) as FakeNode).disabled).toBe(false);
});

test("Where pluxy runs for a pluxy the app connects to says how its key is kept and offers to enter it again", async () => {
  const m = await mount(page({ ...remote, ca_file: "/etc/pluxy/ca.pem" }), settings());
  expect(m.text()).toContain("Kept in this computer's keyring, so the app signs in by itself.");
  expect(m.text()).toContain("/etc/pluxy/ca.pem");
  expect(m.labels()).toContain("Enter it again");
  const session = await mount(page({ ...remote, remembered: false }), settings());
  expect(session.text()).toContain("Kept until the app quits.");
  const file = "/home/a/.config/work.pluxy.app/connection.json";
  const inFile = await mount(page({ ...remote, key_file: file }), settings());
  expect(inFile.text()).toContain(
    `Kept in ${file}, a file only you can read, because this computer has no keyring the app can use. The app signs in by itself.`,
  );
  expect(inFile.text()).not.toContain("keyring, so the app");
  const why = "the keyring's unlock prompt was closed";
  const refused = await mount(page({ ...remote, key_file: file, key_refused: why }), settings());
  expect(refused.text()).toContain(
    `Kept in ${file}, a file only you can read, because the keyring refused it (${why}). The app signs in by itself.`,
  );
  expect(refused.text()).not.toContain("no keyring");
  const error = `saving ${file}: Permission denied (os error 13)`;
  const unsaved = await mount(page({ ...remote, key_file: file, key_save_failed: error }), settings());
  expect(unsaved.text()).toContain(
    `Kept in ${file}, a file only you can read, because the app could not save that file to move the key into this computer's keyring (${error}). The app signs in by itself.`,
  );
  expect(unsaved.text()).not.toContain("no keyring");
});

test("no setting row or button says core, the old names, or Save", async () => {
  const m = await mount(page(running), settings());
  for (const old of [
    "Run core here",
    "Core source",
    "Core program",
    "Roll back to",
    "Restart core",
    "Start core",
  ])
    expect(m.text()).not.toContain(old);
  expect(m.text()).toContain("Release list");
  expect(m.text()).toContain("Your own pluxy program");
});

test("ConnectionPage with appRows shows This app after Starting pluxy and shares the startup store", async () => {
  let saved = startup({ autostart_enabled: false, silent_start_enabled: false, start_core_on_launch: true });
  const store = createStartupStore();
  const m = await mount(
    <StartupStoreContext.Provider value={store}>
      <ConnectionPage connection={running} onChange={noop} appRows />
    </StartupStoreContext.Provider>,
    settings({
      startup_get: () => saved,
      startup_set: (args: Record<string, unknown> | undefined) => {
        saved = { ...saved, ...(args?.preferences as object) };
        return saved;
      },
    }),
  );
  const headings = all(m.root, "h2").map((h) => h.textContent);
  expect(headings.indexOf("This app")).toBeGreaterThan(headings.indexOf("Starting pluxy"));
  expect(rows(m).map((r) => r.name)).toContain("Open at sign-in");
  expect(rows(m).map((r) => r.name)).toContain("Start in the tray");
  expect(rows(m).map((r) => r.name)).toContain("When you close the window");

  const signIn = all(row(m, "Open at sign-in").node, "input")[0] as FakeNode;
  signIn.checked = true;
  await m.fire(signIn, "change");
  const withApp = all(row(m, "Start pluxy with the app").node, "input")[0] as FakeNode;
  withApp.checked = false;
  await m.fire(withApp, "change");
  expect(m.commands("startup_set")).toEqual([
    {
      preferences: { autostart_enabled: true, silent_start_enabled: false, start_core_on_launch: true },
    },
    {
      preferences: { autostart_enabled: true, silent_start_enabled: false, start_core_on_launch: false },
    },
  ]);

  const without = await mount(page(running), settings());
  expect(all(without.root, "h2").map((h) => h.textContent)).not.toContain("This app");

  const other = await mount(<ConnectionPage connection={remote} onChange={noop} appRows />, settings());
  const otherHeadings = all(other.root, "h2").map((h) => h.textContent);
  expect(otherHeadings).not.toContain("Starting pluxy");
  expect(otherHeadings).toContain("This app");
  expect(rows(other).map((r) => r.name)).toContain("Open at sign-in");
  expect(rows(other).map((r) => r.name)).toContain("When you close the window");
});

const found = (over: Record<string, unknown> = {}) => ({
  state: "running",
  message: "",
  machines: [
    {
      name: "studio",
      os: "linux",
      ways: [
        { url: "https://studio.tail1234.ts.net", reach: "serve", remote_management: true },
        { url: "http://100.64.0.7:7589", reach: "direct", remote_management: false },
      ],
    },
    {
      name: "laptop",
      os: "macos",
      ways: [{ url: "http://100.64.0.9:7589", reach: "direct", remote_management: false }],
    },
  ],
  checked: 2,
  online: 2,
  complete: true,
  ...over,
});

test("On another computer looks on the Tailscale network only when asked, and a machine found fills in its address", async () => {
  const m = await mount(<FirstLaunch connection={view()} onChange={noop} />, {
    tailscale_pluxy_machines: () => found(),
  });
  await openThere(m);
  expect(m.commands("tailscale_pluxy_machines")).toEqual([]);
  await m.click("Look on my Tailscale network");
  expect(m.commands("tailscale_pluxy_machines")).toHaveLength(1);
  expect(m.labels()).toContain("studio, https://studio.tail1234.ts.net");
  expect(m.labels().some((l) => l.startsWith("laptop") || l.includes("100.64.0.7"))).toBe(false);
  await m.click("studio, https://studio.tail1234.ts.net");
  const address = all(m.root, "input")[0];
  expect(address?.value).toBe("https://studio.tail1234.ts.net");
});

test("when the Tailscale network has no pluxy to manage, or cannot be read, the form says so and still takes a typed address", async () => {
  const none = await mount(<FirstLaunch connection={view()} onChange={noop} />, {
    tailscale_pluxy_machines: () => found({ machines: [] }),
  });
  await openThere(none);
  await none.click("Look on my Tailscale network");
  expect(none.text()).toContain("No pluxy you can manage was found on your Tailscale network.");
  expect(all(none.root, "input")).toHaveLength(1);
  restoreDom();

  const off = await mount(<FirstLaunch connection={view()} onChange={noop} />, {
    tailscale_pluxy_machines: () =>
      found({ state: "not_installed", message: "Tailscale is not installed here.", machines: [] }),
  });
  await openThere(off);
  await off.click("Look on my Tailscale network");
  expect(off.text()).toContain("Tailscale is not installed here.");
  restoreDom();

  const broken = await mount(<FirstLaunch connection={view()} onChange={noop} />, {
    tailscale_pluxy_machines: () => Promise.reject("refused"),
  });
  await openThere(broken);
  await broken.click("Look on my Tailscale network");
  expect(broken.text()).toContain("Could not look on the Tailscale network.");
});

test("a start stopped by a damaged settings file or a taken address says so plainly and offers the one repair", async () => {
  const stopped = (repair?: "settings" | "address") =>
    view({
      mode: "managed",
      core: { state: "stopped", version: "0.1.0", detail: "exit status 1", repair, background: false },
    });
  const damaged = stopped("settings");
  const taken = stopped("address");
  expect([paneOf(damaged)?.heading, paneOf(damaged)?.primary]).toEqual([
    "pluxy cannot read its settings",
    "repair-settings",
  ]);
  expect([paneOf(taken)?.heading, paneOf(taken)?.primary]).toEqual([
    "Another program is using pluxy's address",
    "repair-address",
  ]);
  expect(paneOf(stopped())?.primary).toBe("start");
  for (const Screen of [NotRunningPane, ConnectionPage]) {
    for (const [connection, label] of [
      [taken, "Use a free address"],
      [damaged, "Put back the last settings"],
    ] as const) {
      const changed: Connection[] = [];
      const m = await mount(
        <Screen connection={connection} onChange={(c) => changed.push(c)} />,
        settings({ core_repair: running }),
      );
      await m.click(label);
      expect(m.commands("core_start")).toEqual([]);
      expect(m.commands("core_repair")).toEqual([{}]);
      expect(changed).toEqual([running]);
      restoreDom();
    }
  }
});

test("a home that stopped answering offers to show the device without signing out", async () => {
  const home = { ...remote, home: "server", unreachable: true };
  const back = view({ mode: "local", target: "http://127.0.0.1:8317", signed_in: true });
  const changed: Connection[] = [];
  const m = await mount(
    <ConnectionPage connection={home} onChange={(c) => changed.push(c)} />,
    settings({ view_device: back }),
  );
  expect(m.text()).toContain("Your home is not answering");
  expect(m.text()).not.toContain("Connected to");
  await m.click("Show this computer");
  expect(changed).toEqual([back]);
  expect(m.commands("sign_out")).toEqual([]);
});

test("Settings distinguish default ports for the same host, including with names hidden", () => {
  expect(displayAddress("http://studio.test")?.settingsHost).toBe("studio.test:80");
  expect(displayAddress("https://studio.test:443", privacyMasks(true))?.settingsHost).toBe("st***st:443");
  expect(displayAddress("http://[::1]:7589")?.settingsHost).toBe("[::1]:7589");
});

test("Hide names masks the host in the sign-in prompt and sidebar while retaining the port", async () => {
  const target = "https://studio.test:7589";
  const m = await mount(
    <PrivacyContext.Provider value={privacyMasks(true)}>
      {notRunning(view({ mode: "remote", target }))}
    </PrivacyContext.Provider>,
  );
  expect(m.text()).not.toContain("studio.test");
  expect(m.text()).toContain("Not signed in to pluxy at st***st:7589");
  expect(m.text()).toContain("https://st***st:7589");
});
