import { afterEach, expect, test } from "bun:test";
import type { ComponentChildren } from "preact";
import { PrivacyContext, privacyMasks } from "../../ui/kit/privacy";
import type { CoreStatus } from "../../ui/kit/sidebar";
import { quitStops } from "../src/connectionCopy";
import { CoreSwitcher, HomeReport } from "../src/coreSwitcher";
import { connectionMenu, viewsOf } from "../src/frameStatus";
import type { Connection, KeyEntryResult } from "../src/host";
import { all, type FakeNode, restoreDom } from "./fakeDom";
import { mount } from "./pageMount";

afterEach(() => {
  restoreDom();
  Reflect.deleteProperty(globalThis, "location");
});

const device: Connection = {
  mode: "managed",
  target: "http://127.0.0.1:35247",
  signed_in: true,
  remembered: false,
};
const linked: CoreStatus = {
  state: "running",
  word: "Device of server",
  where: "Online",
  address: "http://100.101.102.103:7589",
  home: { id: "b".repeat(32), name: "server", panel: "http://100.101.102.103:7589/panel/" },
};
const home: Connection = {
  mode: "remote",
  target: "http://100.101.102.103:7589",
  url: "http://100.101.102.103:7589",
  signed_in: true,
  remembered: true,
  home: "server",
};

function switcher(c: Connection, link: CoreStatus | undefined, changed: (c: Connection) => void) {
  return <CoreSwitcher connection={c} items={connectionMenu(c, changed)} views={viewsOf(c, link, changed)} />;
}

const marked = (root: FakeNode, name: string, value?: string) =>
  all(root).filter((n) =>
    n.attributes?.some((a) => a.name === name && (value === undefined || a.value === value)),
  );

const part = (root: FakeNode, name: string) => marked(root, "data-part", name)[0];

const rows = (root: FakeNode) => {
  const menu = part(root, "view-menu");
  return menu ? marked(menu, "data-view") : [];
};

const shownRows = (root: FakeNode, attr: (n: FakeNode, name: string) => string | undefined) =>
  rows(root).map((r) => [r.textContent, attr(r, "aria-current") ?? ""]);

test("a device that is not linked keeps its own switcher, with no views", async () => {
  const m = await mount(switcher(device, undefined, () => {}));
  const button = part(m.root, "core-switcher") as FakeNode;
  expect(button.textContent).toBe("This computer");
  expect(m.attr(button, "aria-label")).toBe("pluxy in use: This computer. Change");
  await m.fire(button, "click");
  expect(part(m.root, "view-menu")).toBeUndefined();
  expect(m.text()).toContain("Where pluxy runs");
});

test("a linked device offers This device and its home in the switcher, and Home asks the app to show your home", async () => {
  const shownHome: KeyEntryResult = { status: "signed_in", connection: home };
  const got: Connection[] = [];
  const m = await mount(
    switcher(device, linked, (c) => got.push(c)),
    { view_home: shownHome },
  );
  const button = part(m.root, "core-switcher") as FakeNode;
  expect(button.textContent).toBe("This device");
  expect(m.attr(button, "aria-label")).toBe("Showing This device. Change");
  await m.fire(button, "click");
  expect(shownRows(m.root, m.attr)).toEqual([
    ["This device", "true"],
    ["Your home, server", ""],
  ]);
  expect(m.text()).toContain("Where pluxy runs");
  const [, toHome] = rows(m.root);
  await m.fire(toHome as FakeNode, "click");
  expect(m.commands("view_home")).toEqual([
    { address: "http://100.101.102.103:7589", id: "b".repeat(32), name: "server" },
  ]);
  expect(got).toEqual([home]);
});

test("while your home is shown, the switcher names it and This device goes back without a key", async () => {
  const got: Connection[] = [];
  const m = await mount(
    switcher(home, undefined, (c) => got.push(c)),
    { view_device: device },
  );
  const button = part(m.root, "core-switcher") as FakeNode;
  expect(button.textContent).toBe("Your home");
  expect(m.attr(button, "aria-label")).toBe("Showing Your home, server. Change");
  await m.fire(button, "click");
  expect(shownRows(m.root, m.attr)).toEqual([
    ["This device", ""],
    ["Your home, server", "true"],
  ]);
  const [toDevice] = rows(m.root);
  await m.fire(toDevice as FakeNode, "click");
  expect(m.commands("view_device")).toEqual([{}]);
  expect(m.commands("key_entry")).toEqual([]);
  expect(got).toEqual([device]);
});

const hidden = (tree: ComponentChildren) => (
  <PrivacyContext.Provider value={privacyMasks(true)}>{tree}</PrivacyContext.Provider>
);

test("while names are hidden the switcher masks your home, and still asks the app for the real one", async () => {
  const m = await mount(hidden(switcher(device, linked, () => {})), {
    view_home: { status: "cancelled", connection: device },
  });
  await m.fire(part(m.root, "core-switcher") as FakeNode, "click");
  expect(shownRows(m.root, m.attr)[1]).toEqual(["Your home, s***r", ""]);
  await m.fire(rows(m.root)[1] as FakeNode, "click");
  expect(m.commands("view_home")).toMatchObject([{ name: "server" }]);
});

test("while names are hidden and your home is shown, neither the button nor its address names it", async () => {
  const at = "http://server.tail.lab:7589";
  const m = await mount(hidden(switcher({ ...home, target: at, url: at }, undefined, () => {})));
  const button = part(m.root, "core-switcher") as FakeNode;
  expect(m.attr(button, "aria-label")).toBe("Showing Your home, s***r. Change");
  expect(m.attr(button, "title")).toBe("Your home, s***r");
  await m.fire(button, "click");
  expect(m.text()).toContain("http://s***r.tail.lab:7589");
  expect(m.text()).not.toContain("server");
});

test("a report switches the app to the filtered route only after home sign-in succeeds", async () => {
  const route = `#/requests?device=${"c".repeat(32)}`;
  const got: Connection[] = [];
  const answers: KeyEntryResult[] = [
    { status: "cancelled", connection: device },
    { status: "signed_in", connection: home },
  ];
  const original = Object.getOwnPropertyDescriptor(globalThis, "history");
  const routes: unknown[][] = [];
  Object.defineProperty(globalThis, "history", {
    configurable: true,
    value: { replaceState: (...args: unknown[]) => routes.push(args) },
  });
  try {
    const m = await mount(
      <HomeReport
        connection={device}
        link={linked}
        route={route}
        label="Check"
        changed={(c) => got.push(c)}
      />,
      { view_home: () => answers.shift() },
    );
    await m.click("Check");
    expect(routes).toEqual([]);
    expect(got).toEqual([]);
    await m.click("Check");
    expect(routes).toEqual([[null, "", route]]);
    expect(got).toEqual([home]);
  } finally {
    if (original) Object.defineProperty(globalThis, "history", original);
    else Reflect.deleteProperty(globalThis, "history");
  }
});

test("a cancelled key entry leaves the device shown, and a refused key says so in the menu", async () => {
  const answers: KeyEntryResult[] = [
    { status: "cancelled", connection: device },
    { status: "wrong_key", connection: { ...device, error: "This management key was not accepted." } },
  ];
  const got: Connection[] = [];
  const m = await mount(
    switcher(device, linked, (c) => got.push(c)),
    {
      view_home: () => answers.shift(),
    },
  );
  await m.fire(part(m.root, "core-switcher") as FakeNode, "click");
  await m.fire(rows(m.root)[1] as FakeNode, "click");
  expect(all(m.root, "p").filter((p) => m.attr(p, "role") === "alert")).toEqual([]);
  await m.fire(rows(m.root)[1] as FakeNode, "click");
  const alerts = all(m.root, "p").filter((p) => m.attr(p, "role") === "alert");
  expect(alerts.map((p) => p.textContent)).toEqual(["That pluxy refused the key. Check it and try again."]);
  expect(got).toEqual([]);
});

test("a link still waiting for your home's approval, or with no address, offers no home", () => {
  const waiting: CoreStatus = { state: "unknown", word: "Asked server to link", where: "Approve it there" };
  expect(viewsOf(device, waiting, () => {})).toBeUndefined();
  expect(viewsOf(device, { ...linked, address: undefined }, () => {})).toBeUndefined();
  expect(viewsOf(device, linked, () => {})?.current).toBe("device");
  expect(viewsOf(home, undefined, () => {})?.current).toBe("home");
});

test("while your home is shown, quitting still says whether it stops the app's own pluxy", () => {
  expect(quitStops({ ...home, quit_stops: true })).toBe(true);
  expect(quitStops({ ...home, quit_stops: false })).toBe(false);
  expect(quitStops({ ...device, quit_stops: false })).toBe(false);
});

for (const hide of [false, true]) {
  test(`an unavailable home leaves this device selected and identifies the failed target (hide names: ${hide})`, async () => {
    const got: Connection[] = [];
    const address = "https://private-computer.example:7589";
    const tree = switcher(device, { ...linked, address }, (c) => got.push(c));
    const m = await mount(hide ? hidden(tree) : tree, {
      view_home: {
        status: "error",
        connection: { ...device, error: "The connection to pluxy failed (I/O)." },
      },
    });
    await m.fire(part(m.root, "core-switcher") as FakeNode, "click");
    await m.fire(rows(m.root)[1] as FakeNode, "click");
    const [error] = marked(m.root, "role", "alert");
    expect(error?.textContent).toContain(hide ? "your home" : "your home at private-computer.example:7589");
    expect(error?.textContent).toContain("this device");
    expect(error?.textContent).not.toContain("127.0.0.1");
    if (hide) {
      expect(m.text()).not.toContain("private-computer");
      expect(m.text()).not.toContain("server");
    }
    expect(got).toEqual([]);
  });
}

test("Hide names masks a direct remote connection in the switcher and its menu", async () => {
  const target = "https://studio.test:7589";
  const m = await mount(hidden(switcher({ ...device, mode: "remote", target }, undefined, () => {})));
  const button = part(m.root, "core-switcher") as FakeNode;
  expect(button.textContent).toBe("st***st:7589");
  expect(m.attr(button, "aria-label")).toBe("pluxy in use: st***st:7589. Change");
  await m.fire(button, "click");
  expect(m.text()).toContain("https://st***st:7589");
  expect(m.text()).not.toContain("studio.test");
});
