import { afterEach, beforeEach, expect, jest, test } from "bun:test";
import { DEVICE_ASKED, DEVICES_CHANGED, LINK_CHANGED } from "../kit/api/devices";
import {
  type CoreEvent,
  createEventHub,
  type EventSignal,
  MAX_STREAM_TYPES,
  PAGE_EVENTS,
  STABLE_MS,
} from "../kit/events";
import type { Host } from "../kit/host";

beforeEach(() => {
  jest.useFakeTimers();
});
afterEach(() => {
  jest.clearAllTimers();
  jest.useRealTimers();
});

interface Open {
  types: readonly string[];
  on: (event: CoreEvent) => void;
  ended: (why?: string) => void;
  stopped: boolean;
}

function fakeHost() {
  const opens: Open[] = [];
  const host = {
    events(types: readonly string[], on: (e: CoreEvent) => void, ended: (why?: string) => void) {
      const open: Open = { types, on, ended, stopped: false };
      opens.push(open);
      return () => {
        open.stopped = true;
      };
    },
  } as unknown as Host;
  return { host, opens };
}

const event = (type: string, more: Partial<CoreEvent> = {}): CoreEvent => ({
  id: 1,
  type,
  at: "2026-12-01T10:00:00Z",
  ...more,
});

function listen(hub: ReturnType<typeof createEventHub>, types: string[] = []) {
  const got: EventSignal[] = [];
  const off = hub.subscribe(types, (s) => got.push(s));
  return { got, off };
}

test("a host without events never follows, and subscribing opens nothing", () => {
  const hub = createEventHub({} as Host);
  const states: boolean[] = [];
  const off = hub.subscribe(
    [],
    () => {},
    (live) => states.push(live),
  );
  expect(states).toEqual([false]);
  off();
});

test("every listener shares one stream, opened by the first and stopped by the last to leave", () => {
  const { host, opens } = fakeHost();
  const hub = createEventHub(host);
  const a = listen(hub);
  const b = listen(hub);
  expect(opens).toHaveLength(1);
  a.off();
  expect(opens[0]?.stopped).toBe(false);
  b.off();
  b.off();
  expect(opens[0]?.stopped).toBe(true);
});

test("a listener gets the types it asked for, ready means read again, and ready itself is not passed on", () => {
  const { host, opens } = fakeHost();
  const hub = createEventHub(host);
  const packages = listen(hub, ["package.changed"]);
  const all = listen(hub);
  const open = opens[0] as Open;
  open.on(event("ready", { id: 0 }));
  open.on(event("package.changed", { id: 2 }));
  open.on(event("other", { id: 3 }));
  expect(packages.got).toEqual([
    { kind: "resync" },
    { kind: "event", event: event("package.changed", { id: 2 }) },
  ]);
  expect(all.got).toEqual([
    { kind: "resync" },
    { kind: "event", event: event("package.changed", { id: 2 }) },
    { kind: "event", event: event("other", { id: 3 }) },
  ]);
});

test("an event with lost reaches every listener as read again, whatever its type", () => {
  const { host, opens } = fakeHost();
  const hub = createEventHub(host);
  const packages = listen(hub, ["package.changed"]);
  (opens[0] as Open).on(event("other", { lost: 4 }));
  expect(packages.got).toEqual([{ kind: "resync" }]);
});

test("a stream that ends is opened again after 1 s, doubling to 30 s, and each new ready reads again", () => {
  const { host, opens } = fakeHost();
  const hub = createEventHub(host);
  const l = listen(hub);
  const waits: number[] = [];
  for (let i = 0; i < 8; i++) {
    const open = opens.at(-1) as Open;
    const count = opens.length;
    open.ended();
    let waited = 0;
    while (opens.length === count) {
      jest.advanceTimersByTime(500);
      waited += 500;
    }
    waits.push(waited);
  }
  expect(waits).toEqual([1_000, 2_000, 4_000, 8_000, 16_000, 30_000, 30_000, 30_000]);
  (opens.at(-1) as Open).on(event("ready", { id: 0 }));
  expect(l.got).toEqual([{ kind: "resync" }]);
});

test("a stream that stayed up starts again from 1 s, one that ended at once does not", () => {
  const { host, opens } = fakeHost();
  const hub = createEventHub(host);
  listen(hub);
  (opens[0] as Open).ended();
  jest.advanceTimersByTime(1_000);
  expect(opens).toHaveLength(2);
  (opens[1] as Open).on(event("ready", { id: 0 }));
  jest.advanceTimersByTime(STABLE_MS - 1);
  (opens[1] as Open).ended();
  jest.advanceTimersByTime(1_999);
  expect(opens).toHaveLength(2);
  jest.advanceTimersByTime(1);
  expect(opens).toHaveLength(3);
  (opens[2] as Open).on(event("ready", { id: 0 }));
  jest.advanceTimersByTime(STABLE_MS);
  (opens[2] as Open).ended();
  jest.advanceTimersByTime(1_000);
  expect(opens).toHaveLength(4);
});

test("a stream refused as unauthorized or unsupported is not opened again", () => {
  for (const why of ["unauthorized", "unsupported"]) {
    const { host, opens } = fakeHost();
    const hub = createEventHub(host);
    listen(hub);
    (opens[0] as Open).ended(why);
    jest.advanceTimersByTime(120_000);
    expect(opens).toHaveLength(1);
  }
});

test("when the last listener leaves, a waiting reconnect is cancelled and a late end is ignored", () => {
  const { host, opens } = fakeHost();
  const hub = createEventHub(host);
  const l = listen(hub);
  (opens[0] as Open).ended();
  l.off();
  jest.advanceTimersByTime(60_000);
  expect(opens).toHaveLength(1);
  const again = listen(hub);
  expect(opens).toHaveLength(2);
  (opens[0] as Open).ended();
  (opens[0] as Open).on(event("ready", { id: 0 }));
  jest.advanceTimersByTime(60_000);
  expect(opens).toHaveLength(2);
  expect(again.got).toEqual([]);
});

test("a listener is told it follows only from ready until the stream ends, and again after the next ready", () => {
  const { host, opens } = fakeHost();
  const hub = createEventHub(host);
  const states: boolean[] = [];
  hub.subscribe(
    [],
    () => {},
    (live) => states.push(live),
  );
  expect(states).toEqual([false]);
  (opens[0] as Open).on(event("other", { id: 3 }));
  expect(states).toEqual([false]);
  (opens[0] as Open).on(event("ready", { id: 0 }));
  (opens[0] as Open).on(event("ready", { id: 0 }));
  expect(states).toEqual([false, true]);
  (opens[0] as Open).ended("status 502");
  expect(states).toEqual([false, true, false]);
  jest.advanceTimersByTime(1_000);
  (opens[1] as Open).on(event("ready", { id: 0 }));
  expect(states).toEqual([false, true, false, true]);
});

test("a stream refused as unsupported never follows", () => {
  const { host, opens } = fakeHost();
  const hub = createEventHub(host);
  const states: boolean[] = [];
  hub.subscribe(
    [],
    () => {},
    (live) => states.push(live),
  );
  (opens[0] as Open).ended("unsupported");
  expect(states).toEqual([false]);
});

test("a listener that joins a live stream is told at once", () => {
  const { host, opens } = fakeHost();
  const hub = createEventHub(host);
  listen(hub);
  (opens[0] as Open).on(event("ready", { id: 0 }));
  const states: boolean[] = [];
  hub.subscribe(
    [],
    () => {},
    (live) => states.push(live),
  );
  expect(states).toEqual([true]);
});

test("the stream asks core only for the types its listeners want", () => {
  const { host, opens } = fakeHost();
  const hub = createEventHub(host);
  listen(hub, ["package.changed", "link.changed"]);
  expect(opens[0]?.types).toEqual(["link.changed", "package.changed"]);
});

test("a listener that wants a type the stream lacks opens it once more with every wanted type, and all read again", async () => {
  const { host, opens } = fakeHost();
  const hub = createEventHub(host);
  const packages = listen(hub, ["package.changed"]);
  (opens[0] as Open).on(event("ready", { id: 0 }));
  const requests = listen(hub, ["request.started"]);
  const links = listen(hub, ["link.changed"]);
  expect(opens).toHaveLength(1);
  await Promise.resolve();
  expect(opens).toHaveLength(2);
  expect(opens[0]?.stopped).toBe(true);
  expect(opens[1]?.types).toEqual(["link.changed", "package.changed", "request.started"]);
  (opens[0] as Open).on(event("package.changed", { id: 9 }));
  (opens[1] as Open).on(event("ready", { id: 0 }));
  expect(packages.got).toEqual([{ kind: "resync" }, { kind: "resync" }]);
  expect(requests.got).toEqual([{ kind: "resync" }]);
  expect(links.got).toEqual([{ kind: "resync" }]);
});

test("a listener the stream already serves, or one leaving, does not open it again", async () => {
  const { host, opens } = fakeHost();
  const hub = createEventHub(host);
  listen(hub, ["package.changed", "link.changed"]);
  const narrower = listen(hub, ["link.changed"]);
  narrower.off();
  await Promise.resolve();
  expect(opens).toHaveLength(1);
});

test("a listener with no types, or more types than one stream takes, makes the stream carry every type", async () => {
  const { host, opens } = fakeHost();
  const hub = createEventHub(host);
  listen(hub, ["package.changed"]);
  listen(hub);
  await Promise.resolve();
  expect(opens[1]?.types).toEqual([]);

  const other = fakeHost();
  const many = createEventHub(other.host);
  listen(
    many,
    Array.from({ length: MAX_STREAM_TYPES + 1 }, (_, i) => `t${i}`),
  );
  expect(other.opens[0]?.types).toEqual([]);
});

test("a stream that ended opens again with the types wanted then", () => {
  const { host, opens } = fakeHost();
  const hub = createEventHub(host);
  const packages = listen(hub, ["package.changed"]);
  listen(hub, ["link.changed"]);
  (opens[0] as Open).ended();
  packages.off();
  jest.advanceTimersByTime(1_000);
  expect(opens.at(-1)?.types).toEqual(["link.changed"]);
});

test("a hub given the types every page follows opens one stream, whatever listeners join later", async () => {
  const { host, opens } = fakeHost();
  const hub = createEventHub(host, PAGE_EVENTS);
  const links = listen(hub, ["link.changed"]);
  (opens[0] as Open).on(event("ready", { id: 0 }));
  for (const type of PAGE_EVENTS) listen(hub, [type]);
  await Promise.resolve();
  expect(opens).toHaveLength(1);
  expect(opens[0]?.types).toEqual([...PAGE_EVENTS]);
  expect(links.got).toEqual([{ kind: "resync" }]);
});

test("the Devices page follows its events on the stream every page shares", async () => {
  const { host, opens } = fakeHost();
  const hub = createEventHub(host, PAGE_EVENTS);
  listen(hub, ["link.changed"]);
  listen(hub, [DEVICE_ASKED, DEVICES_CHANGED, LINK_CHANGED]);
  await Promise.resolve();
  expect(opens).toHaveLength(1);
});

test("a listener that joins before ready reads again when core has set the stream up", () => {
  const { host, opens } = fakeHost();
  const hub = createEventHub(host, PAGE_EVENTS);
  const shell = listen(hub, ["link.changed"]);
  const page = listen(hub, ["account.changed"]);
  (opens[0] as Open).on(event("ready", { id: 0 }));
  expect(shell.got).toEqual([{ kind: "resync" }]);
  expect(page.got).toEqual([{ kind: "resync" }]);
});

test("a type no page follows is still added to the stream", async () => {
  const { host, opens } = fakeHost();
  const hub = createEventHub(host, PAGE_EVENTS);
  listen(hub, ["link.changed"]);
  listen(hub, ["package.log"]);
  await Promise.resolve();
  expect(opens).toHaveLength(2);
  expect(opens[1]?.types).toEqual([...PAGE_EVENTS, "package.log"].sort());
});

test("the types every page follows fit in one stream, as the app's native side takes them", () => {
  expect(PAGE_EVENTS.length).toBeLessThanOrEqual(MAX_STREAM_TYPES);
  for (const type of PAGE_EVENTS) expect(type).toMatch(/^[a-z0-9._-]{1,64}$/);
});
