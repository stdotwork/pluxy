import { expect, test } from "bun:test";
import { staysFor } from "../kit/base/toasts";
import type { Host, Reply } from "../kit/host";
import {
  type CoreNotification,
  createNotificationFeed,
  hiddenNotificationToast,
  notificationToast,
  parseNotification,
  REMEMBERED_NOTIFICATIONS,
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

function raised(n: number, at: string, title = `Note ${n}`) {
  return { id: `n-${n}`, package: "acme/quota-alerts", title, tone: "warn", at };
}

function feedWith(kept: () => unknown[], status = () => 200) {
  const shown: string[] = [];
  const reads: string[] = [];
  const host = {
    call: async <T>(_: string, path: string): Promise<Reply<T>> => {
      reads.push(path);
      return { status: status(), body: { notifications: kept() } as T };
    },
  } as unknown as Host;
  const feed = createNotificationFeed({ host, show: (n: CoreNotification) => shown.push(n.title) });
  return { feed, shown, reads };
}

const settled = () => new Promise((resolve) => setTimeout(resolve, 0));

test("the first read after sign-in replays nothing, and a later resync shows, oldest first, what is new", async () => {
  let kept = [raised(1, "2026-12-01T09:00:00Z")];
  const { feed, shown, reads } = feedWith(() => kept);
  feed.handle({ kind: "resync" });
  await settled();
  expect(shown).toEqual([]);
  kept = [raised(3, "2026-12-01T10:02:00Z"), raised(2, "2026-12-01T10:01:00Z"), ...kept];
  feed.handle({ kind: "resync" });
  await settled();
  expect(reads).toEqual(["/notifications", "/notifications"]);
  expect(shown).toEqual(["Note 2", "Note 3"]);
});

test("a notification shown live, or by an earlier resync, does not show again", async () => {
  let kept: unknown[] = [];
  const { feed, shown } = feedWith(() => kept);
  feed.handle({ kind: "resync" });
  await settled();
  const second = raised(2, "2026-12-01T10:02:00Z");
  feed.handle({ kind: "event", event: { id: 1, type: "notification", at: second.at, data: second } });
  kept = [raised(3, "2026-12-01T10:03:00Z"), second];
  feed.handle({ kind: "resync" });
  await settled();
  expect(shown).toEqual(["Note 2", "Note 3"]);
  feed.handle({ kind: "resync" });
  feed.handle({ kind: "event", event: { id: 2, type: "notification", at: second.at, data: second } });
  await settled();
  expect(shown).toEqual(["Note 2", "Note 3"]);
});

test("after core restarts its ids begin again, and a new notification with a used id still shows", async () => {
  let kept = [raised(1, "2026-12-01T10:01:00Z", "Before the restart")];
  const { feed, shown } = feedWith(() => kept);
  feed.handle({ kind: "resync" });
  await settled();
  kept = [raised(1, "2026-12-01T11:00:00Z", "After the restart"), ...kept];
  feed.handle({ kind: "resync" });
  await settled();
  expect(shown).toEqual(["After the restart"]);
});

test("a failed read, a malformed list or a stopped feed shows nothing, and a failed first read sets no baseline", async () => {
  const kept = [raised(1, "2026-12-01T10:01:00Z")];
  let status = 500;
  const failed = feedWith(
    () => kept,
    () => status,
  );
  failed.feed.handle({ kind: "resync" });
  await settled();
  status = 200;
  failed.feed.handle({ kind: "resync" });
  await settled();
  let stoppedKept: unknown[] = [];
  const stopped = feedWith(() => stoppedKept);
  stopped.feed.handle({ kind: "resync" });
  await settled();
  stoppedKept = kept;
  stopped.feed.handle({ kind: "resync" });
  stopped.feed.stop();
  let malformedKept: unknown[] = [];
  const malformed = feedWith(() => malformedKept);
  malformed.feed.handle({ kind: "resync" });
  await settled();
  malformedKept = [{ id: "n-1", title: "" }, "x"];
  malformed.feed.handle({ kind: "resync" });
  await settled();
  expect([failed.shown, stopped.shown, malformed.shown]).toEqual([[], [], []]);
});

test("a resync during a read waits for it, so an older read cannot replay what the baseline holds", async () => {
  const replies: Array<(kept: unknown[]) => void> = [];
  const shown: string[] = [];
  const host = {
    call: <T>(): Promise<Reply<T>> =>
      new Promise((resolve) => {
        replies.push((kept) => resolve({ status: 200, body: { notifications: kept } as T }));
      }),
  } as unknown as Host;
  const feed = createNotificationFeed({ host, show: (n: CoreNotification) => shown.push(n.title) });
  feed.handle({ kind: "resync" });
  feed.handle({ kind: "resync" });
  expect(replies).toHaveLength(1);
  replies[0]?.([raised(1, "2026-12-01T09:00:00Z", "Before sign-in")]);
  await settled();
  expect(replies).toHaveLength(2);
  replies[1]?.([raised(2, "2026-12-01T10:01:00Z", "New")]);
  await settled();
  expect(shown).toEqual(["New"]);
});

test("the feed remembers a bounded number of notifications", async () => {
  const kept: unknown[] = [];
  const { feed, shown } = feedWith(() => kept);
  feed.handle({ kind: "resync" });
  await settled();
  const first = raised(0, "2026-12-01T10:00:00Z", "First");
  feed.handle({ kind: "event", event: { id: 0, type: "notification", at: first.at, data: first } });
  for (let i = 1; i <= REMEMBERED_NOTIFICATIONS; i++) {
    const n = raised(i, "2026-12-01T10:00:00Z");
    feed.handle({ kind: "event", event: { id: i, type: "notification", at: n.at, data: n } });
  }
  feed.handle({ kind: "event", event: { id: 0, type: "notification", at: first.at, data: first } });
  expect(shown.filter((t) => t === "First")).toHaveLength(2);
});

test("a toast body keeps its line breaks, and the toast stack scrolls instead of outgrowing the viewport", async () => {
  const css = await Bun.file(new URL("../kit/base/layers.css", import.meta.url)).text();
  const rule = (selector: string) => {
    const at = css.lastIndexOf(`\n  ${selector} {`);
    return css.slice(at, css.indexOf("}", at));
  };
  expect(rule(".b-toast-body")).toContain("white-space: pre-line");
  expect(rule(".b-toast-stack")).toMatch(/max-height: 40dvh/);
  expect(rule(".b-toast-stack")).toContain("overflow-y: auto");
});

test("with names hidden, a notice names no account or computer, even when pluxy cannot read the names", () => {
  const n = {
    id: "n-4",
    package: "acme/quota-alerts",
    title: "Zorbax GmbH is running low",
    body: "Zorbax GmbH (zorbax-id): 10% left on Marions-Laptop, owner@zorbax.example",
    tone: "warn" as const,
    account: "zorbax-id",
    at: "2026-12-01T10:00:00Z",
  };
  const masked = hiddenNotificationToast(n, ["Zorbax GmbH", "Marions-Laptop"]);
  expect(`${masked.title} ${masked.body}`).not.toMatch(/zorbax|marion|owner/i);
  expect(masked.body).toContain("10% left");
  const unread = hiddenNotificationToast(n, undefined);
  expect(`${unread.title} ${unread.body}`).not.toMatch(/zorbax|marion|owner/i);
  expect(unread).toMatchObject({ source: "acme/quota-alerts" });
});
