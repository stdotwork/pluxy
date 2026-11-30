import { afterEach, beforeEach, expect, test } from "bun:test";
import { act } from "preact/test-utils";
import type { CoreEvent } from "../kit/events";
import type { Host, Reply } from "../kit/host";
import type { PrivacyState } from "../kit/privacy";
import { type PageDef, Shell } from "../kit/shell";
import type { ThemeState } from "../kit/theme/state";
import { mountIn, restoreDom, settle } from "./fakeDom";

const originalLocation = Object.getOwnPropertyDescriptor(globalThis, "location");

beforeEach(() => {
  Object.defineProperty(globalThis, "location", { configurable: true, value: { hash: "", replace() {} } });
});

afterEach(() => {
  restoreDom();
  if (originalLocation) Object.defineProperty(globalThis, "location", originalLocation);
  else Reflect.deleteProperty(globalThis, "location");
});

test("the shell reads the extensions' pages again when a package changes", async () => {
  const uiReads: number[] = [];
  let deliver: ((e: CoreEvent) => void) | undefined;
  const host: Host = {
    call: async <T,>(_: string, path: string): Promise<Reply<T>> => {
      if (path === "/ui") uiReads.push(Date.now());
      if (path === "/setup") return { status: 200, body: { first_run: false } as T };
      if (path === "/ui") return { status: 200, body: { extensions: [] } as T };
      return { status: 200, body: {} as T };
    },
    events(_types, on) {
      deliver = on;
      return () => {
        deliver = undefined;
      };
    },
    signedIn: () => true,
    signIn: async () => undefined,
    signOut: () => {},
    prefs: { get: () => null, set: () => {} },
    features: new Set(),
  };
  const themes = {
    resolved: { layout: { nav: "sidebar", tabs: "top" } },
    connect: () => () => {},
    subscribe: () => () => {},
  } as unknown as ThemeState;
  const privacy = { on: false, set: () => {}, subscribe: () => () => {} } as unknown as PrivacyState;
  const pages: PageDef[] = [{ id: "status", dest: "home", title: "Home", render: () => <p>Home body</p> }];

  await mountIn(<Shell host={host} themes={themes} privacy={privacy} pages={pages} extensionPages={true} />);
  await settle();
  expect(deliver).toBeDefined();
  const before = uiReads.length;
  expect(before).toBeGreaterThan(0);

  await act(async () => {
    deliver?.({ id: 1, type: "account.changed", at: "2026-12-01T10:00:00Z" });
  });
  await settle();
  expect(uiReads.length).toBe(before);

  await act(async () => {
    deliver?.({
      id: 2,
      type: "package.changed",
      at: "2026-12-01T10:00:01Z",
      data: { id: "acme/pages", old_state: "not_installed", state: "active" },
    });
  });
  await settle();
  expect(uiReads.length).toBe(before + 1);
});
