import type { ToastInput, ToastTone } from "./base/toasts";

export const NOTIFICATION_EVENT = "notification";

export interface CoreNotification {
  id: string;
  package: string;
  packageTitle?: string;
  title: string;
  body?: string;
  tone: ToastTone;
  account?: string;
  at: string;
}

const TONES: readonly ToastTone[] = ["info", "good", "warn", "bad"];

function isTone(value: unknown): value is ToastTone {
  return TONES.some((tone) => tone === value);
}

function optionalString(value: unknown): string | undefined {
  return typeof value === "string" && value !== "" ? value : undefined;
}

export function parseNotification(data: unknown): CoreNotification | undefined {
  if (typeof data !== "object" || data === null) return undefined;
  const d: Record<string, unknown> = { ...data };
  if (
    typeof d.id !== "string" ||
    typeof d.package !== "string" ||
    typeof d.title !== "string" ||
    d.title === ""
  ) {
    return undefined;
  }
  return {
    id: d.id,
    package: d.package,
    packageTitle: optionalString(d.package_title),
    title: d.title,
    body: optionalString(d.body),
    tone: isTone(d.tone) ? d.tone : "info",
    account: optionalString(d.account),
    at: typeof d.at === "string" ? d.at : "",
  };
}

export function notificationToast(n: CoreNotification): ToastInput {
  return { kind: "note", tone: n.tone, title: n.title, body: n.body, source: n.packageTitle ?? n.package };
}
