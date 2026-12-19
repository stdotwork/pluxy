import { afterEach, beforeEach, expect, test } from "bun:test";
import { act } from "preact/test-utils";
import type { Host, Reply } from "../kit/host";
import type { PrivacyState } from "../kit/privacy";
import { type PageDef, SETUP_PAGE, Shell } from "../kit/shell";
import type { ThemeState } from "../kit/theme/state";
import { all, fakeWindow, mountIn, restoreDom, settle } from "./fakeDom";
import { attribute, withPart } from "./setupWorld";

const place = { hash: "" };
const originalLocation = Object.getOwnPropertyDescriptor(globalThis, "location");

beforeEach(() => {
  place.hash = "";
  Object.defineProperty(globalThis, "location", { configurable: true, value: place });
});

afterEach(() => {
  restoreDom();
  if (originalLocation) Object.defineProperty(globalThis, "location", originalLocation);
  else Reflect.deleteProperty(globalThis, "location");
});

const themes = {
  resolved: { layout: { nav: "sidebar", tabs: "top" } },
  connect: () => () => {},
  subscribe: () => () => {},
  refresh: async () => {},
} as unknown as ThemeState;
const privacy = { on: false, set: () => {}, subscribe: () => () => {} } as unknown as PrivacyState;
const pages: PageDef[] = [
  { id: "home", title: "Home", render: () => <p>Home body</p> },
  { id: "accounts", title: "Accounts", render: () => <p>Accounts body</p> },
  { id: SETUP_PAGE, title: "Setup", render: () => <p>Setup body</p> },
];

function hostWith(firstRun: boolean): Host {
  return {
    call: async <T,>(_: string, path: string): Promise<Reply<T>> =>
      path === "/setup"
        ? ({ status: 200, body: { first_run: firstRun } } as Reply<T>)
        : ({ status: 200, body: {} as T } as Reply<T>),
    signedIn: () => true,
    signIn: async () => undefined,
    signOut: () => {},
    prefs: { get: () => null, set: () => {} },
    features: new Set(),
  };
}

const strip = (root: Parameters<typeof withPart>[0]) => withPart(root, "back-to-setup");

async function mountAt(hash: string, firstRun: boolean) {
  place.hash = hash;
  const m = await mountIn(
    <Shell host={hostWith(firstRun)} themes={themes} privacy={privacy} pages={pages} />,
  );
  await settle();
  return m;
}

async function goTo(hash: string) {
  place.hash = hash;
  await act(async () => {
    fakeWindow().dispatch("hashchange");
  });
  await settle();
}

test("on a first run, a page other than Setup says so and links back to Setup", async () => {
  const m = await mountAt("#/accounts", true);
  expect(m.text()).toContain("Accounts body");
  const [bar] = strip(m.root);
  expect(bar?.textContent).toContain("You are in the middle of setting up pluxy.");
  const link = all(bar as NonNullable<typeof bar>, "a")[0];
  expect(link?.textContent).toBe("Back to setup");
  expect(link && attribute(link, "href")).toBe("#/setup");
});

test("once first run is over, a page the person opened themselves shows no such strip", async () => {
  const m = await mountAt("#/accounts", false);
  expect(m.text()).toContain("Accounts body");
  expect(strip(m.root)).toHaveLength(0);
});

test("leaving Setup for another page while it is unfinished shows the strip, and returning hides it", async () => {
  const m = await mountAt("#/setup", false);
  expect(m.text()).toContain("Setup body");
  expect(strip(m.root)).toHaveLength(0);
  await goTo("#/accounts");
  expect(m.text()).toContain("Accounts body");
  expect(strip(m.root)).toHaveLength(1);
  await goTo("#/setup");
  expect(m.text()).toContain("Setup body");
  await goTo("#/home");
  expect(strip(m.root)).toHaveLength(1);
});
