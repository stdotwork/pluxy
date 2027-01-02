import { afterAll, afterEach, beforeAll, expect, test } from "bun:test";
import type { ComponentChildren } from "preact";
import { act } from "preact/test-utils";
import { api } from "../kit/api";
import type { Feature, Method, Reply } from "../kit/host";
import { type GeneralOptions, GeneralPage } from "../kit/pages/general";
import { StartWithComputerRow } from "../kit/pages/startWithComputer";
import { SettingRow } from "../kit/parts";
import { PrivacyState } from "../kit/privacy";
import { NamesHiddenButton } from "../kit/shell";
import { type Kit, KitContext } from "../kit/ui";
import { all, type FakeNode, mountIn, restoreDom, settle } from "./fakeDom";
import { RefreshFrame } from "./refreshFrame";
import { setup, stubStyleSheets } from "./themeHarness";

let restoreSheets = () => {};
beforeAll(() => {
  restoreSheets = stubStyleSheets();
});
afterAll(() => restoreSheets());
afterEach(restoreDom);

type Answer = (path: string, body: unknown) => Reply<unknown> | Promise<Reply<unknown>> | undefined;

function world(features: Feature[] = ["signOut"], hidden = false, reply?: Answer) {
  const s = setup({}, features);
  const core = s.host.call;
  if (reply) {
    s.host.call = async <T,>(method: Method, path: string, body?: unknown) =>
      ((await reply(path, body)) as Reply<T> | undefined) ?? core<T>(method, path, body);
  }
  const themes = s.state();
  const privacy = new PrivacyState(hidden, () => {});
  const kit = {
    host: s.host,
    api: api(s.host),
    themes,
    privacy,
    unauthorized() {},
    extensionsChanged() {},
  } as Kit;
  const mount = (tree: ComponentChildren) =>
    mountIn(<KitContext.Provider value={kit}>{tree}</KitContext.Provider>);
  return { ...s, themes, privacy, mount };
}

const attribute = (node: FakeNode, name: string) => node.attributes.find((a) => a.name === name)?.value;
const buttons = (root: FakeNode) => all(root, "button").map((b) => b.textContent);
const press = async (node: FakeNode) => {
  await act(async () => {
    node.dispatchEvent(new Event("click"));
  });
  await settle();
};
const switchOf = (root: FakeNode) => {
  const found = all(root, "input").find((i) => attribute(i, "role") === "switch");
  if (!found) throw new Error("no switch");
  return found;
};
const change = async (node: FakeNode) => {
  await act(async () => {
    node.dispatchEvent(new Event("change"));
  });
  await settle();
};

test("Sign out is a row only where the host can sign out and the build keeps it", async () => {
  const cases: [Feature[], GeneralOptions | undefined, boolean][] = [
    [[], undefined, false],
    [["signOut"], { signOut: false }, false],
    [["signOut"], undefined, true],
    [["signOut"], { signOut: true }, true],
  ];
  for (const [features, options, shown] of cases) {
    const w = world(features);
    const m = await w.mount(<GeneralPage options={options} />);
    expect(buttons(m.root).includes("Sign out")).toBe(shown);
    expect(m.text().includes("This browser forgets the management key")).toBe(shown);
    await m.unmount();
    restoreDom();
  }
});

test("one press of Sign out asks; only Yes, sign out signs out, and Cancel does not", async () => {
  const w = world();
  const m = await w.mount(<GeneralPage />);
  const find = (label: string) => {
    const b = all(m.root, "button").find((n) => n.textContent === label);
    if (!b) throw new Error(`no button ${label} among ${buttons(m.root).join(", ")}`);
    return b;
  };
  await press(find("Sign out"));
  expect(w.signedOut.times).toBe(0);
  expect(buttons(m.root)).toContain("Yes, sign out");
  expect(buttons(m.root)).toContain("Cancel");
  await press(find("Cancel"));
  expect(w.signedOut.times).toBe(0);
  expect(buttons(m.root)).toContain("Sign out");
  await press(find("Sign out"));
  await press(find("Yes, sign out"));
  expect(w.signedOut.times).toBe(1);
});

test("Hide names is a switch that hides names at once, with nothing to save", async () => {
  const w = world();
  const m = await w.mount(<GeneralPage />);
  expect(m.text()).toContain(
    "Hides e-mail addresses and the names of accounts and computers, for sharing your screen. A name can still show in a computer's address, a command to copy, a field you edit and older lines of pluxy's log.",
  );
  expect(buttons(m.root)).not.toContain("Save");
  const hide = switchOf(m.root);
  expect(hide.checked).toBe(false);
  hide.checked = true;
  await change(hide);
  expect(w.privacy.on).toBe(true);
  hide.checked = false;
  await change(hide);
  expect(w.privacy.on).toBe(false);
});

test("the header strip shows Names hidden only while names are hidden, and pressing it shows them again", async () => {
  const w = world(["signOut"], false);
  const m = await w.mount(<NamesHiddenButton privacy={w.privacy} />);
  expect(all(m.root, "button")).toHaveLength(0);
  await act(async () => w.privacy.set(true));
  await settle();
  const [button] = all(m.root, "button");
  expect(button?.textContent).toBe("Names hidden");
  expect(button && attribute(button, "data-part")).toBe("privacy-toggle");
  expect(button && attribute(button, "aria-pressed")).toBe("true");
  expect(button && attribute(button, "title")).toBe("Show names again");
  if (button) await press(button);
  expect(w.privacy.on).toBe(false);
  expect(all(m.root, "button")).toHaveLength(0);
});

test("a change to Hide names says Saved beside it", async () => {
  const m = await world().mount(<GeneralPage />);
  expect(m.text()).not.toContain("Saved");
  const hide = switchOf(m.root);
  hide.checked = true;
  await change(hide);
  expect(m.text()).toContain("Saved");
});

test("appRows lead one This app group, and the panel calls the same group This browser", async () => {
  const without = await world().mount(<GeneralPage />);
  expect(all(without.root, "h2").map((h) => h.textContent)).toEqual(["This browser"]);
  await without.unmount();
  restoreDom();

  const withApp = await world().mount(
    <GeneralPage
      options={{
        signOut: false,
        startRow: null,
        appRows: () => (
          <SettingRow name="Open at sign-in" description="Opens this app when you sign in.">
            {null}
          </SettingRow>
        ),
      }}
    />,
  );
  expect(all(withApp.root, "h2").map((h) => h.textContent)).toEqual(["This app"]);
  expect(withApp.text()).toContain("Open at sign-in");
  expect(
    all(withApp.root, "span")
      .filter((s) => attribute(s, "class") === "setting-name")
      .map((s) => s.textContent),
  ).toEqual(["Open at sign-in", "Hide names", "Suggest extensions"]);
});

test("General has no Look group and no Appearance row", async () => {
  const m = await world().mount(<GeneralPage />);
  expect(all(m.root, "h2").map((h) => h.textContent)).not.toContain("Look");
  expect(m.text()).not.toContain("Appearance");
  expect(m.text()).not.toContain("Follow the system");
  expect(all(m.root, "input").filter((i) => attribute(i, "type") === "radio")).toHaveLength(0);
});

const starts = (status: object, reply?: Answer) =>
  world(
    ["signOut"],
    false,
    (path, body) => reply?.(path, body) ?? (path === "/status" ? { status: 200, body: status } : undefined),
  );

test("Start with the computer is a switch, and says why a change was refused", async () => {
  let refuse = false;
  const sent: unknown[] = [];
  const m = await starts({ starts_with_computer: false, can_start_with_computer: true }, (path, body) => {
    if (path !== "/start-with-computer") return undefined;
    sent.push(body);
    return refuse
      ? { status: 422, error: { code: "refused", message: "no service manager here" } }
      : { status: 200, body };
  }).mount(<GeneralPage />);
  await settle();
  expect(all(m.root, "code")).toHaveLength(0);
  const flip = async (on: boolean) => {
    const box = switchOf(m.root);
    box.checked = on;
    await change(box);
  };
  await flip(true);
  expect(sent).toEqual([{ on: true }]);
  refuse = true;
  await flip(false);
  expect(m.text()).toContain("no service manager here");
});

test("the startup switch waits for the save, rolls back a refused undo and lets you retry", async () => {
  const status = { starts_with_computer: false, can_start_with_computer: true };
  const save = Promise.withResolvers<Reply<unknown>>();
  const reload = Promise.withResolvers<Reply<unknown>>();
  const writes: unknown[] = [];
  const w = starts(status, (path, body) => {
    if (path === "/status" && writes.length === 1) return reload.promise;
    if (path !== "/start-with-computer") return;
    writes.push(body);
    if (writes.length === 1) return save.promise;
    if (writes.length === 2)
      return { status: 422, error: { code: "refused", message: "Cannot disable service" } };
    return { status: 200, body };
  });
  const m = await w.mount(<GeneralPage />);
  await settle();
  const box = switchOf(m.root);
  box.checked = true;
  await change(box);
  expect(box.disabled).toBe(true);
  expect(m.text()).toContain("Saving…");
  save.resolve({ status: 200, body: { on: true } });
  await settle();
  expect(box.disabled).toBe(false);
  expect(box.checked).toBe(true);
  box.checked = false;
  await change(box);
  expect(box.checked).toBe(true);
  expect(m.text()).toContain("Cannot disable service");
  reload.resolve({ status: 200, body: { ...status, starts_with_computer: true } });
  await settle();
  expect(box.disabled).toBe(false);
  box.checked = false;
  await change(box);
  expect(writes).toEqual([{ on: true }, { on: false }, { on: false }]);
  expect(box.checked).toBe(false);
  expect(m.text()).not.toContain("Cannot disable service");
});

for (const { on, refused } of [
  { on: true, refused: false },
  { on: true, refused: true },
  { on: false, refused: false },
  { on: false, refused: true },
]) {
  test(`A pending startup change follows this host to ${on ? "General" : "Setup"} when ${refused ? "refused" : "accepted"}`, async () => {
    const status = { starts_with_computer: !on, can_start_with_computer: true };
    const save = Promise.withResolvers<Reply<unknown>>();
    const writes: unknown[] = [];
    const here = starts(status, (path, body) => {
      if (path === "/status") return { status: 200, body: { ...status } };
      if (path !== "/start-with-computer") return;
      writes.push(body);
      return save.promise;
    });
    const first = await here.mount(on ? <StartWithComputerRow setup /> : <GeneralPage />);
    const box = switchOf(first.root);
    box.checked = on;
    await change(box);
    await first.unmount();
    const other = await starts({ ...status, starts_with_computer: false }).mount(<GeneralPage />);
    expect(switchOf(other.root).disabled).toBe(false);
    expect(switchOf(other.root).checked).toBe(false);
    await other.unmount();
    const next = await here.mount(on ? <GeneralPage /> : <StartWithComputerRow setup />);
    const again = switchOf(next.root);
    expect(again.disabled).toBe(true);
    expect(again.checked).toBe(on);
    expect(next.text()).toContain("Saving…");
    status.starts_with_computer = refused ? !on : on;
    save.resolve(
      refused
        ? { status: 422, error: { code: "refused", message: "Service unavailable" } }
        : { status: 200, body: { on } },
    );
    await settle();
    expect(again.disabled).toBe(false);
    expect(switchOf(next.root).checked).toBe(status.starts_with_computer);
    expect(next.text().includes("Service unavailable")).toBe(refused);
    expect(writes).toEqual([{ on }]);
  });
}

test("Start with the computer gives the command to an older pluxy's person, takes the app's own row, or is left out", async () => {
  const old = await starts({ starts_with_computer: false, service_command: "pluxy service install" }).mount(
    <GeneralPage />,
  );
  await settle();
  expect(all(old.root, "code").map((c) => c.textContent)).toEqual(["pluxy service install"]);
  await old.unmount();
  restoreDom();
  const app = await world().mount(<GeneralPage options={{ startRow: () => <p>the app's own</p> }} />);
  expect(app.text()).toContain("the app's own");
  await app.unmount();
  restoreDom();
  for (const [status, options] of [
    [{}, undefined],
    [{ starts_with_computer: false }, { startRow: null }],
  ] as const) {
    const m = await starts(status).mount(<GeneralPage options={options} />);
    await settle();
    expect(m.text()).not.toContain("Start with the computer");
    expect(m.text()).not.toContain("This pluxy");
    await m.unmount();
    restoreDom();
  }
});

test("a refused startup change is reported when returning after it settled, until a retry", async () => {
  const status = { starts_with_computer: false, can_start_with_computer: true };
  const save = Promise.withResolvers<Reply<unknown>>();
  let writes = 0;
  const w = starts(status, (path) => {
    if (path !== "/start-with-computer") return;
    if (++writes === 1) return save.promise;
    status.starts_with_computer = true;
    return { status: 200, body: { on: true } };
  });
  const first = await w.mount(<StartWithComputerRow setup />);
  const box = switchOf(first.root);
  box.checked = true;
  await change(box);
  await first.unmount();
  save.resolve({ status: 422, error: { code: "refused", message: "Service unavailable" } });
  await settle();
  const next = await w.mount(<GeneralPage />);
  expect(next.text()).toContain("Service unavailable");
  const retry = switchOf(next.root);
  expect(retry.checked).toBe(false);
  expect(retry.disabled).toBe(false);
  retry.checked = true;
  await change(retry);
  expect(next.text()).not.toContain("Service unavailable");
  expect(writes).toBe(2);
  await next.unmount();
  const last = await w.mount(<GeneralPage />);
  expect(last.text()).not.toContain("Service unavailable");
  expect(switchOf(last.root).checked).toBe(true);
});

test("a fresh status overrides the startup switch after a successful save", async () => {
  const read = Promise.withResolvers<Reply<unknown>>();
  let saved = false;
  const status = { starts_with_computer: false, can_start_with_computer: true };
  const w = starts(status, (path) => {
    if (path === "/status" && saved) return read.promise;
    if (path !== "/start-with-computer") return;
    saved = true;
    return { status: 200, body: { on: true } };
  });
  const m = await w.mount(<GeneralPage />);
  const box = switchOf(m.root);
  box.checked = true;
  await change(box);
  expect(box.checked).toBe(true);
  read.resolve({ status: 200, body: { ...status } });
  await settle();
  expect(box.checked).toBe(false);
});

test("General keeps the saved startup choice during a failed refresh and follows the next read", async () => {
  let on = false;
  let offline = false;
  let writes = 0;
  const w = starts({}, (path) => {
    if (path === "/status")
      return offline
        ? { status: 0 }
        : { status: 200, body: { starts_with_computer: on, can_start_with_computer: true } };
    if (path !== "/start-with-computer") return;
    writes++;
    on = true;
    offline = true;
    return { status: 200, body: { on } };
  });
  const m = await w.mount(
    <RefreshFrame>
      <GeneralPage />
    </RefreshFrame>,
  );
  const box = switchOf(m.root);
  box.checked = true;
  await change(box);
  expect(box.checked).toBe(true);
  const click = async (label: string) => {
    const button = all(m.root, "button").find((b) => b.textContent === label);
    if (!button) throw new Error(`Missing ${label}`);
    await press(button);
  };
  await click("Refresh");
  expect(box.checked).toBe(true);
  on = false;
  offline = false;
  await click("Try again");
  expect(box.checked).toBe(false);
  expect(writes).toBe(1);
  await m.unmount();
});
