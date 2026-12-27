import { afterEach, expect, jest, test } from "bun:test";
import { act } from "preact/test-utils";
import type { UsageEvent } from "../kit/api/usageEvents";
import { refreshesPage } from "../kit/commands";
import { withOlder } from "../kit/pages/requests";
import { createRefreshHub, REFRESH_DONE_SHOWS_MS, REFRESH_WAIT_MS, type RefreshHub } from "../kit/refresh";
import { RefreshControl } from "../kit/refreshControl";
import { all, type FakeNode, mountIn, restoreDom } from "./fakeDom";

afterEach(() => {
  jest.useRealTimers();
  restoreDom();
});

const attribute = (node: FakeNode, name: string) => node.attributes.find((a) => a.name === name)?.value;

const phaseOf = (hub: RefreshHub) => {
  const state = hub.state();
  return state.offered ? state.phase : "none";
};
const offered = () => {
  const hub = createRefreshHub();
  hub.offer({ disabled: false });
  return hub;
};
const flush = async () => {
  for (let i = 0; i < 10; i++) await Promise.resolve();
};

test("a page that offers no refresh shows no control and reads nothing", async () => {
  const hub = createRefreshHub();
  let reads = 0;
  hub.setSource({}, { what: "status", read: async () => ++reads > 0 });
  await hub.refresh();
  expect(reads).toBe(0);
  const m = await mountIn(<RefreshControl hub={hub} short={false} />);
  expect(all(m.root, "button")).toHaveLength(0);
});

test("one refresh reads every source once, however often it is asked while it runs, then says it is done", async () => {
  jest.useFakeTimers();
  const hub = offered();
  const slow = Promise.withResolvers<boolean>();
  const reads = { fast: 0, slow: 0 };
  hub.setSource({}, { what: "status", read: async () => ++reads.fast > 0 });
  hub.setSource(
    {},
    {
      what: "status",
      read: () => {
        reads.slow++;
        return slow.promise;
      },
    },
  );
  void hub.refresh();
  void hub.refresh();
  await flush();
  expect(phaseOf(hub)).toBe("running");
  expect(reads).toEqual({ fast: 1, slow: 1 });
  slow.resolve(true);
  await flush();
  expect(phaseOf(hub)).toBe("done");
  jest.advanceTimersByTime(REFRESH_DONE_SHOWS_MS);
  expect(phaseOf(hub)).toBe("idle");
});

test("a source that fails, throws or never answers makes the refresh fail, not hang", async () => {
  jest.useFakeTimers();
  for (const read of [
    async () => false,
    () => Promise.reject(new Error("no")),
    () => new Promise<boolean>(() => {}),
  ]) {
    const hub = offered();
    hub.setSource({}, { what: "status", read });
    void hub.refresh();
    await flush();
    if (phaseOf(hub) === "running") jest.advanceTimersByTime(REFRESH_WAIT_MS);
    await flush();
    expect(phaseOf(hub)).toBe("failed");
    jest.advanceTimersByTime(60 * 60_000);
    expect(phaseOf(hub)).toBe("failed");
  }
});

test("a late answer counts while another read makes progress, without hiding failures", async () => {
  jest.useFakeTimers();
  for (const failed of [undefined, "devices", "quota"] as const) {
    const hub = offered();
    const devices = Promise.withResolvers<boolean>();
    const quota = Promise.withResolvers<boolean>();
    const removed = {};
    hub.setSource(removed, { what: "link", read: async () => false });
    hub.setSource({}, { what: "devices", read: () => devices.promise });
    hub.setSource(
      {},
      {
        what: "quota",
        read: (progress) => {
          setTimeout(progress, REFRESH_WAIT_MS / 2);
          return quota.promise;
        },
      },
    );
    const refreshing = hub.refresh();
    jest.advanceTimersByTime(REFRESH_WAIT_MS + 1);
    await flush();
    expect(phaseOf(hub)).toBe("running");
    hub.dropSource(removed);
    devices.resolve(failed !== "devices");
    await flush();
    expect(phaseOf(hub)).toBe("running");
    quota.resolve(failed !== "quota");
    await refreshing;
    const state = hub.state();
    expect(state.offered && state.unread).toEqual(failed ? [{ what: failed }] : []);
    expect(phaseOf(hub)).toBe(failed ? "failed" : "done");
  }
});

test("a late answer from a previous refresh cannot clear a new failure", async () => {
  jest.useFakeTimers();
  const hub = offered();
  const first = Promise.withResolvers<boolean>();
  const key = {};
  hub.setSource(key, { what: "devices", read: () => first.promise });
  const refreshing = hub.refresh();
  jest.advanceTimersByTime(REFRESH_WAIT_MS);
  await refreshing;
  expect(phaseOf(hub)).toBe("failed");
  hub.setSource(key, { what: "devices", read: async () => false });
  await hub.refresh();
  first.resolve(true);
  await flush();
  expect(phaseOf(hub)).toBe("failed");
});

test("a refresh of a page that was left does not report on the next page", async () => {
  const hub = offered();
  const slow = Promise.withResolvers<boolean>();
  hub.setSource({}, { what: "status", read: () => slow.promise });
  void hub.refresh();
  hub.offer(undefined);
  hub.offer({ disabled: false });
  slow.resolve(false);
  await flush();
  expect(phaseOf(hub)).toBe("idle");
});

test("a page can ask first, and the refresh waits for its answer", async () => {
  const hub = createRefreshHub();
  let go: (() => void) | undefined;
  let reads = 0;
  hub.offer({
    disabled: false,
    asks: (run) => {
      go = run;
      return true;
    },
  });
  hub.setSource({}, { what: "status", read: async () => ++reads > 0 });
  await hub.refresh();
  expect(reads).toBe(0);
  go?.();
  await flush();
  expect(reads).toBe(1);
});

test("the control says the page is live, paused, or how old its data is", async () => {
  const hub = offered();
  const now = Date.now();
  const older = {};
  hub.setSource({}, { what: "status", read: async () => true, at: now });
  hub.setSource(older, { what: "status", read: async () => true, at: now - 1000 });
  const m = await mountIn(<RefreshControl hub={hub} short={false} />);
  const stamp = () => all(m.root, "time").map((n) => n.textContent);
  const state = () =>
    all(m.root, "span")
      .filter((n) => attribute(n, "data-part") === "refresh-state")
      .map((n) => n.textContent);
  expect(all(m.root, "button").map((b) => b.textContent)).toEqual(["Refresh"]);
  expect(all(m.root, "button").map((b) => attribute(b, "aria-keyshortcuts"))).toEqual(["R"]);
  expect(stamp()).toEqual(["Updated just now"]);
  await act(async () =>
    hub.setSource(older, { what: "status", read: async () => true, at: now - 6 * 60_000 }),
  );
  expect(stamp()).toEqual(["Updated 6m ago"]);
  await act(async () => hub.follow(older, true));
  expect(stamp()).toEqual([]);
  expect(state()).toEqual(["Live"]);
  await act(async () => hub.offer({ disabled: false, paused: "You are selecting." }));
  expect(state()).toEqual(["Paused"]);
  await act(async () => {
    hub.offer({ disabled: false });
    hub.follow(older, false);
  });
  expect(stamp()).toEqual(["Updated 6m ago"]);
  await act(async () => hub.dropSource(older));
  expect(stamp()).toEqual(["Updated just now"]);
});

test("R alone refreshes; R with a modifier is the browser's", () => {
  const press = (key: string, more = {}) => ({
    key,
    ctrlKey: false,
    metaKey: false,
    altKey: false,
    shiftKey: false,
    ...more,
  });
  expect(refreshesPage(press("r"))).toBe(true);
  expect(refreshesPage(press("R"))).toBe(true);
  expect(refreshesPage(press("t"))).toBe(false);
  for (const more of [{ ctrlKey: true }, { metaKey: true }, { altKey: true }, { shiftKey: true }])
    expect(refreshesPage(press("r", more))).toBe(false);
});

const rows = (...seqs: number[]) => seqs.map((seq) => ({ seq }) as UsageEvent);
const seqs = (r: { rows: UsageEvent[] }) => r.rows.map((e) => e.seq);

test("refreshing the requests keeps the older ones already shown when the lists meet", () => {
  const shown = { rows: rows(9, 8, 7, 6, 5), more: false };
  const met = withOlder({ rows: rows(10, 9, 8), more: true }, shown);
  expect(seqs(met)).toEqual([10, 9, 8, 7, 6, 5]);
  expect(met.more).toBe(false);
  const apart = withOlder({ rows: rows(30, 29, 28), more: true }, shown);
  expect(seqs(apart)).toEqual([30, 29, 28]);
  expect(apart.more).toBe(true);
  expect(seqs(withOlder({ rows: [], more: false }, shown))).toEqual([]);
});
