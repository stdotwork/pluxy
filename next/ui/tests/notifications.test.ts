import { expect, test } from "bun:test";
import { staysFor } from "../kit/base/toasts";
import { notificationToast, parseNotification } from "../kit/notifications";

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
