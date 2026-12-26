import { afterEach, beforeEach, expect, test } from "bun:test";
import { act } from "preact/test-utils";
import { type CoreEvent, PAGE_EVENTS } from "../kit/events";
import type { Host, Reply } from "../kit/host";
import type { PrivacyState } from "../kit/privacy";
import { type PageDef, Shell } from "../kit/shell";
import type { ThemeState } from "../kit/theme/state";
import { useCoreEvents, useKit, useLoad } from "../kit/ui";
import { type FakeNode, mountIn, restoreDom, settle } from "./fakeDom";

function parts(root: FakeNode, name: string): FakeNode[] {
  return [
    ...(root.attributes?.some((a) => a.name === "data-part" && a.value === name) ? [root] : []),
    ...root.childNodes.flatMap((child) => parts(child, name)),
  ];
}

const originalLocation = Object.getOwnPropertyDescriptor(globalThis, "location");

beforeEach(() => {
  Object.defineProperty(globalThis, "location", { configurable: true, value: { hash: "", replace() {} } });
});

afterEach(() => {
  restoreDom();
  if (originalLocation) Object.defineProperty(globalThis, "location", originalLocation);
  else Reflect.deleteProperty(globalThis, "location");
});

test("the shell reads the extensions' pages and the themes again when a package changes", async () => {
  const uiReads: number[] = [];
  let themeReads = 0;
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
    refresh: async () => {
      themeReads++;
    },
  } as unknown as ThemeState;
  const privacy = { on: false, set: () => {}, subscribe: () => () => {} } as unknown as PrivacyState;
  const pages: PageDef[] = [{ id: "home", title: "Home", render: () => <p>Home body</p> }];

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
  expect(themeReads).toBe(0);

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
  expect(themeReads).toBe(1);
});

test("a notification from core shows as a toast naming its package, and a malformed one shows nothing", async () => {
  let deliver: ((e: CoreEvent) => void) | undefined;
  const host: Host = {
    call: async <T,>(_: string, path: string): Promise<Reply<T>> => {
      if (path === "/setup") return { status: 200, body: { first_run: false } as T };
      if (path === "/ui") return { status: 200, body: { extensions: [] } as T };
      if (path === "/accounts")
        return { status: 200, body: { accounts: [{ id: "a1", label: "alpha-1" }] } as T };
      if (path === "/status") return { status: 200, body: { extensions: [] } as T };
      if (path === "/devices") return { status: 200, body: { devices: [], requests: [] } as T };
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
    refresh: async () => {},
  } as unknown as ThemeState;
  const privacy = { on: false, set: () => {}, subscribe: () => () => {} };
  const pages: PageDef[] = [{ id: "home", title: "Home", render: () => <p>Home body</p> }];

  const { root } = await mountIn(
    <Shell host={host} themes={themes} privacy={privacy as unknown as PrivacyState} pages={pages} />,
  );
  await settle();
  expect(deliver).toBeDefined();
  await act(async () => {
    deliver?.({ id: 1, type: "notification", at: "2026-12-01T10:00:00Z", data: { id: "n-1", title: "" } });
  });
  await settle();
  expect(parts(root, "toast").length).toBe(0);

  await act(async () => {
    deliver?.({
      id: 2,
      type: "notification",
      at: "2026-12-01T10:00:01Z",
      data: {
        id: "n-2",
        package: "acme/quota-alerts",
        package_title: "Quota alerts",
        title: "Running low",
        body: "alpha-1: 15% of the 5-hour limit left.",
        tone: "warn",
        at: "2026-12-01T10:00:01Z",
      },
    });
  });
  await settle();
  const toasts = parts(root, "toast");
  expect(toasts.length).toBe(1);
  const toast = toasts[0];
  expect(toast?.attributes.find((a) => a.name === "data-tone")?.value).toBe("warn");
  expect(toast && parts(toast, "toast-source")[0]?.textContent).toBe("Quota alerts");
  expect(toast?.textContent).toContain("Running low");
  expect(toast?.textContent).toContain("alpha-1: 15% of the 5-hour limit left.");

  privacy.on = true;
  await act(async () => {
    deliver?.({
      id: 3,
      type: "notification",
      at: "2026-12-01T10:00:02Z",
      data: {
        id: "n-3",
        package: "acme/quota-alerts",
        title: "Limit back",
        body: "alpha-1: all of it is back.",
      },
    });
  });
  await settle();
  const hidden = parts(root, "toast").find((x) => x.textContent.includes("Limit back"));
  expect(hidden?.textContent).toContain(": all of it is back.");
  expect(hidden?.textContent).not.toContain("alpha-1");
});

test("the shell shows the notifications it missed while its stream resynced, and none from before it signed in", async () => {
  let deliver: ((e: CoreEvent) => void) | undefined;
  const raisedAt = (ms: number) => new Date(Date.now() + ms).toISOString();
  let kept = [
    { id: "n-1", package: "acme/q", title: "Before sign-in", tone: "warn", at: raisedAt(-3_600_000) },
  ];
  let reads = 0;
  const host: Host = {
    call: async <T,>(_: string, path: string): Promise<Reply<T>> => {
      if (path === "/notifications") {
        reads++;
        return { status: 200, body: { notifications: kept } as T };
      }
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
    refresh: async () => {},
  } as unknown as ThemeState;
  const privacy = { on: false, set: () => {}, subscribe: () => () => {} } as unknown as PrivacyState;
  const pages: PageDef[] = [{ id: "home", title: "Home", render: () => <p>Home body</p> }];

  const { root } = await mountIn(<Shell host={host} themes={themes} privacy={privacy} pages={pages} />);
  await settle();
  await act(async () => {
    deliver?.({ id: 0, type: "ready", at: raisedAt(0) });
  });
  await settle();
  expect(reads).toBe(1);
  expect(parts(root, "toast")).toHaveLength(0);

  kept = [
    { id: "n-3", package: "acme/q", title: "Third", tone: "bad", at: raisedAt(3_000) },
    { id: "n-2", package: "acme/q", title: "Second", tone: "warn", at: raisedAt(2_000) },
    ...kept,
  ];
  await act(async () => {
    deliver?.({ id: 9, type: "notification", at: raisedAt(0), lost: 4 });
  });
  await settle();
  expect(reads).toBe(2);
  expect(parts(root, "toast").map((toast) => toast.textContent)).toEqual([
    expect.stringContaining("Second"),
    expect.stringContaining("Third"),
  ]);

  await act(async () => {
    deliver?.({ id: 0, type: "ready", at: raisedAt(0) });
  });
  await settle();
  expect(reads).toBe(3);
  expect(parts(root, "toast")).toHaveLength(2);
});

test("the shell and its page open one stream, and what several parts ask for at once is asked of core once", async () => {
  const reads: string[] = [];
  const opened: (readonly string[])[] = [];
  let deliver: ((e: CoreEvent) => void) | undefined;
  const host: Host = {
    call: async <T,>(_: string, path: string): Promise<Reply<T>> => {
      reads.push(path);
      if (path === "/setup") return { status: 200, body: { first_run: false } as T };
      if (path === "/accounts") return { status: 200, body: { accounts: [] } as T };
      return { status: 200, body: { extensions: [] } as T };
    },
    events(types, on) {
      opened.push(types);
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
    refresh: async () => {},
  } as unknown as ThemeState;
  const privacy = { on: false, set: () => {}, subscribe: () => () => {} } as unknown as PrivacyState;
  function Body() {
    const { api } = useKit();
    const accounts = useLoad("accounts", api.accounts);
    const status = useLoad("status", api.status);
    useCoreEvents(["request.finished"], accounts.reload);
    return <p>{status.phase}</p>;
  }
  const pages: PageDef[] = [{ id: "home", title: "Home", render: () => <Body /> }];
  const times = (path: string) => reads.filter((r) => r === path).length;

  await mountIn(<Shell host={host} themes={themes} privacy={privacy} pages={pages} />);
  await settle();
  expect([times("/accounts"), times("/status")]).toEqual([1, 1]);
  await act(async () => {
    deliver?.({ id: 0, type: "ready", at: "2026-12-01T10:00:00Z" });
  });
  await settle();
  expect(times("/status")).toBe(2);
  expect(opened).toEqual([PAGE_EVENTS]);
});
