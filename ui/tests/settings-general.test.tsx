import { afterAll, afterEach, beforeAll, expect, test } from "bun:test";
import type { ComponentChildren } from "preact";
import { act } from "preact/test-utils";
import { api } from "../kit/api";
import type { Feature } from "../kit/host";
import { type GeneralOptions, GeneralPage } from "../kit/pages/general";
import { SettingRow } from "../kit/parts";
import { PrivacyState } from "../kit/privacy";
import { NamesHiddenButton } from "../kit/shell";
import { type Kit, KitContext } from "../kit/ui";
import { all, type FakeNode, infoButtons, mountIn, openInfo, restoreDom, settle } from "./fakeDom";
import { setup, stubStyleSheets } from "./themeHarness";

let restoreSheets = () => {};
beforeAll(() => {
  restoreSheets = stubStyleSheets();
});
afterAll(() => restoreSheets());
afterEach(restoreDom);

function world(features: Feature[] = ["signOut"], hidden = false) {
  const s = setup({}, features);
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
    expect(infoButtons(m.root).some((b) => attribute(b, "aria-label") === "About Sign out")).toBe(shown);
    if (shown) await openInfo(m.root, "About Sign out");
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
  await openInfo(m.root, "About Hide names");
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

test("the search field narrows the rows to what matches, and says when nothing does", async () => {
  const w = world();
  const m = await w.mount(<GeneralPage />);
  const search = all(m.root, "input").find((i) => attribute(i, "type") === "search");
  if (!search) throw new Error("no search field");
  expect(attribute(search, "aria-label")).toBe("Search settings");
  const names = () =>
    all(m.root, "span")
      .filter((s) => attribute(s, "class") === "setting-name")
      .map((s) => s.textContent);
  expect(names()).toEqual(["Hide names", "Suggest extensions", "Sign out"]);
  const type = async (text: string) => {
    search.value = text;
    await act(async () => {
      search.dispatchEvent(new Event("input"));
    });
    await settle();
  };
  await type("names");
  expect(names()).toEqual(["Hide names"]);
  await type("browser forgets");
  expect(names()).toEqual(["Sign out"]);
  await type("install button");
  expect(names()).toEqual(["Suggest extensions"]);
  await type("zzzz");
  expect(names()).toEqual([]);
  expect(m.text()).toContain("No setting matches that.");
  await type("");
  expect(names()).toEqual(["Hide names", "Suggest extensions", "Sign out"]);
  expect(m.text()).not.toContain("No setting matches that.");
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
