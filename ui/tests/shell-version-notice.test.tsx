import { afterEach, beforeEach, expect, test } from "bun:test";
import type { ComponentChildren } from "preact";
import { MANAGEMENT_API } from "../kit/compat";
import type { Host, Reply } from "../kit/host";
import type { PrivacyState } from "../kit/privacy";
import { type PageDef, Shell } from "../kit/shell";
import type { ThemeState } from "../kit/theme/state";
import { mountIn, restoreDom, settle } from "./fakeDom";
import { withPart } from "./setupWorld";

const place = { hash: "", replace() {}, reload() {} };
const originalLocation = Object.getOwnPropertyDescriptor(globalThis, "location");

beforeEach(() => {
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
const pages: PageDef[] = [{ id: "home", title: "Home", render: () => <p>Home body</p> }];

function hostWith(status: object): Host {
  return {
    call: async <T,>(_: string, path: string): Promise<Reply<T>> =>
      path === "/status" ? { status: 200, body: status as T } : { status: 200, body: {} as T },
    signedIn: () => true,
    signIn: async () => undefined,
    signOut: () => {},
    prefs: { get: () => null, set: () => {} },
    features: new Set(),
  };
}

async function shown(status: object, extra?: { surface?: "app"; actions?: ComponentChildren }) {
  const m = await mountIn(
    <Shell
      host={hostWith(status)}
      themes={themes}
      privacy={privacy}
      pages={pages}
      {...(extra?.surface ? { surface: extra.surface } : {})}
      {...(extra?.actions ? { versionActions: () => extra.actions } : {})}
    />,
  );
  await settle();
  return m;
}

test("a core that speaks the same API gets no notice", async () => {
  const m = await shown({ management_api: MANAGEMENT_API.newest, version: "0.1.0" });
  expect(withPart(m.root, "version-notice")).toHaveLength(0);
});

test("an older pluxy under the app: one notice names the older side, and the host's actions sit beside it", async () => {
  const m = await shown(
    { management_api: MANAGEMENT_API.oldest - 1, version: "0.0.9" },
    { surface: "app", actions: <button type="button">Update pluxy to 0.2.0</button> },
  );
  const notice = withPart(m.root, "version-notice");
  expect(notice).toHaveLength(1);
  expect(m.text()).toContain("pluxy is older than this app.");
  expect(m.text()).toContain("Update pluxy to 0.2.0");
});

test("a page older than the pluxy that serves it offers a reload", async () => {
  const m = await shown({ management_api: MANAGEMENT_API.newest + 1, version: "9.0.0" });
  expect(m.text()).toContain("pluxy was updated after this page opened.");
  expect(m.text()).toContain("Reload page");
});

test("an app older than its pluxy says so and leaves the actions to the app", async () => {
  const m = await shown({ management_api: MANAGEMENT_API.newest + 1, version: "9.0.0" }, { surface: "app" });
  expect(m.text()).toContain("This app is older than pluxy.");
  expect(m.text()).not.toContain("Reload page");
});
