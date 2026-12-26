import { afterEach, beforeEach, expect, test } from "bun:test";
import { act } from "preact/test-utils";
import type { Account } from "../kit/api";
import type { Host, Reply } from "../kit/host";
import type { PrivacyState } from "../kit/privacy";
import { type PageDef, SETUP_PAGE, Shell } from "../kit/shell";
import type { ThemeState } from "../kit/theme/state";
import { all, fakeWindow, mountIn, restoreDom, settle } from "./fakeDom";
import { account, attribute, withPart } from "./setupWorld";

const place = { hash: "" };
const calls: string[] = [];
const originalLocation = Object.getOwnPropertyDescriptor(globalThis, "location");

beforeEach(() => {
  place.hash = "";
  calls.length = 0;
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

function hostWith(firstRun: boolean, accounts: Account[] = []): Host {
  const bodies: Record<string, unknown> = {
    "/setup": { first_run: firstRun, found: { clients: [], sign_ins: [], imports: [] } },
    "/accounts": { accounts },
    "/status": { extensions: [{ id: "pluxy/claude", state: "running" }] },
  };
  return {
    call: async <T,>(method: string, path: string): Promise<Reply<T>> => {
      calls.push(`${method} ${path}`);
      return { status: 200, body: (bodies[path.split("?")[0] ?? ""] ?? {}) as T };
    },
    signedIn: () => true,
    signIn: async () => undefined,
    signOut: () => {},
    prefs: { get: () => null, set: () => {} },
    features: new Set(),
  };
}

const strip = (root: Parameters<typeof withPart>[0]) => withPart(root, "back-to-setup");

async function mountAt(hash: string, firstRun: boolean, accounts?: Account[]) {
  place.hash = hash;
  const m = await mountIn(
    <Shell host={hostWith(firstRun, accounts)} themes={themes} privacy={privacy} pages={pages} />,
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
  expect(strip(m.root)).toHaveLength(0);
  await goTo("#/accounts");
  expect(strip(m.root)).toHaveLength(1);
});

test("setup ends by itself once an account serves", async () => {
  const m = await mountAt("#/accounts", true, [account("acc_1")]);
  expect(m.text()).toContain("Accounts body");
  expect(strip(m.root)).toHaveLength(0);
  expect(calls).toContain("POST /setup/done");
});

test("someone who leaves Setup with an account but no tool can still go back to it", async () => {
  const m = await mountAt("#/setup", true, [account("acc_1")]);
  await goTo("#/accounts");
  expect(strip(m.root)).toHaveLength(1);
  expect(calls).not.toContain("POST /setup/done");
});

test("Home does not ask to go back to Setup once an account serves", async () => {
  await mountAt("#/setup", true, [account("acc_1")]);
  await goTo("#/home");
  expect(calls).toContain("POST /setup/done");
});
