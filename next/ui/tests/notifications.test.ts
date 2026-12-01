import { expect, test } from "bun:test";
import { staysFor } from "../kit/base/toasts";
import type { Host, Reply } from "../kit/host";
import {
  type CoreNotification,
  createNotificationFeed,
  notificationToast,
  parseNotification,
} from "../kit/notifications";

test("a notification event's data becomes a toast that names its package", () => {
  const n = parseNotification({
    id: "n-3",
    package: "acme/quota-alerts",
    title: "Limit used up",
    body: "alpha-1 has used all of its 5-hour limit.",
    tone: "bad",
    at: "2026-12-01T10:00:00Z",
  });
  expect(n).toBeDefined();
  if (!n) return;
  expect(notificationToast(n)).toEqual({
    kind: "note",
    tone: "bad",
    title: "Limit used up",
    body: "alpha-1 has used all of its 5-hour limit.",
    source: "acme/quota-alerts",
  });
});

test("an unknown tone reads as info, and data without a title or package is refused", () => {
  expect(parseNotification({ id: "n-1", package: "acme/x", title: "Hi", tone: "loud" })?.tone).toBe("info");
  expect(parseNotification({ id: "n-1", package: "acme/x", title: "" })).toBeUndefined();
  expect(parseNotification({ id: "n-1", title: "Hi" })).toBeUndefined();
  expect(parseNotification("Hi")).toBeUndefined();
});

test("warnings and failures stay until dismissed; other notes leave by themselves", () => {
  expect(staysFor({ kind: "note", tone: "warn", title: "Running low" })).toBeUndefined();
  expect(staysFor({ kind: "note", tone: "bad", title: "Used up" })).toBeUndefined();
  expect(staysFor({ kind: "note", tone: "info", title: "Hello" })).toBeNumber();
});

const SIGNED_IN = Date.parse("2026-12-01T10:00:00Z");

function raised(n: number, at: string, title = `Note ${n}`) {
  return { id: `n-${n}`, package: "acme/quota-alerts", title, tone: "warn", at };
}

function feedWith(kept: () => unknown[], status = 200) {
  const shown: string[] = [];
  const reads: string[] = [];
  const host = {
    call: async <T>(_: string, path: string): Promise<Reply<T>> => {
      reads.push(path);
      return { status, body: { notifications: kept() } as T };
    },
  } as unknown as Host;
  const feed = createNotificationFeed({
    host,
    now: () => SIGNED_IN,
    show: (n: CoreNotification) => shown.push(n.title),
  });
  return { feed, shown, reads };
}

const settled = () => new Promise((resolve) => setTimeout(resolve, 0));

test("a resync shows, oldest first, what was raised since sign-in and not yet shown, and replays nothing older", async () => {
  const kept = [
    raised(4, "2026-12-01T10:03:00Z"),
    raised(3, "2026-12-01T10:02:00Z"),
    raised(2, "2026-12-01T10:01:00Z"),
    raised(1, "2026-12-01T09:00:00Z"),
  ];
  const { feed, shown, reads } = feedWith(() => kept);
  feed.handle({ kind: "resync" });
  await settled();
  expect(reads).toEqual(["/notifications"]);
  expect(shown).toEqual(["Note 2", "Note 3", "Note 4"]);
});

test("a notification shown live, or by an earlier resync, does not show again", async () => {
  const kept = [raised(2, "2026-12-01T10:02:00Z"), raised(1, "2026-12-01T10:01:00Z")];
  const { feed, shown } = feedWith(() => kept);
  feed.handle({
    kind: "event",
    event: { id: 1, type: "notification", at: kept[1]?.at ?? "", data: kept[1] },
  });
  feed.handle({ kind: "resync" });
  await settled();
  expect(shown).toEqual(["Note 1", "Note 2"]);
  feed.handle({ kind: "resync" });
  feed.handle({
    kind: "event",
    event: { id: 2, type: "notification", at: kept[0]?.at ?? "", data: kept[0] },
  });
  await settled();
  expect(shown).toEqual(["Note 1", "Note 2"]);
});

test("after core restarts its ids begin again, and a new notification with a used id still shows", async () => {
  let kept = [raised(1, "2026-12-01T10:01:00Z", "Before the restart")];
  const { feed, shown } = feedWith(() => kept);
  feed.handle({ kind: "resync" });
  await settled();
  kept = [raised(1, "2026-12-01T11:00:00Z", "After the restart"), ...kept];
  feed.handle({ kind: "resync" });
  await settled();
  expect(shown).toEqual(["Before the restart", "After the restart"]);
});

test("a failed read, a malformed list or a stopped feed shows nothing", async () => {
  const kept = [raised(1, "2026-12-01T10:01:00Z")];
  const failed = feedWith(() => kept, 500);
  failed.feed.handle({ kind: "resync" });
  const stopped = feedWith(() => kept);
  stopped.feed.handle({ kind: "resync" });
  stopped.feed.stop();
  const malformed = feedWith(() => [{ id: "n-1", title: "" }, "x", { ...raised(2, "nonsense"), id: "n-2" }]);
  malformed.feed.handle({ kind: "resync" });
  await settled();
  expect([failed.shown, stopped.shown, malformed.shown]).toEqual([[], [], []]);
});

test("a toast body keeps its line breaks, and the toast stack scrolls instead of outgrowing the viewport", async () => {
  const css = await Bun.file(new URL("../kit/base/layers.css", import.meta.url)).text();
  const rule = (selector: string) => {
    const at = css.lastIndexOf(`\n  ${selector} {`);
    return css.slice(at, css.indexOf("}", at));
  };
  expect(rule(".b-toast-body")).toContain("white-space: pre-line");
  expect(rule(".b-toast-stack")).toMatch(/max-height: calc\(100dvh/);
  expect(rule(".b-toast-stack")).toContain("overflow-y: auto");
});
