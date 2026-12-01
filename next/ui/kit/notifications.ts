import type { ToastInput, ToastTone } from "./base/toasts";
import type { EventSignal } from "./events";
import type { Host } from "./host";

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

export interface NotificationFeed {
  handle(signal: EventSignal): void;
  stop(): void;
}

export function createNotificationFeed(options: {
  host: Host;
  show: (notification: CoreNotification) => void;
  now?: () => number;
}): NotificationFeed {
  const since = (options.now ?? Date.now)();
  const shown = new Set<string>();
  let live = true;

  const showOnce = (n: CoreNotification) => {
    const key = `${n.id}@${n.at}`;
    if (shown.has(key)) return;
    shown.add(key);
    options.show(n);
  };

  const catchUp = async () => {
    const reply = await options.host.call<{ notifications?: unknown }>("GET", "/notifications");
    const kept = reply.body?.notifications;
    if (!live || reply.status !== 200 || !Array.isArray(kept)) return;
    const missed = kept
      .flatMap((data) => parseNotification(data) ?? [])
      .filter((n) => Date.parse(n.at) >= since);
    for (const n of missed.reverse()) showOnce(n);
  };

  return {
    handle(signal) {
      if (signal.kind === "resync") {
        void catchUp();
        return;
      }
      const n = parseNotification(signal.event.data);
      if (n) showOnce(n);
    },
    stop() {
      live = false;
    },
  };
}
