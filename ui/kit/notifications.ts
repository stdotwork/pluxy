import type { ToastInput, ToastTone } from "./base/toasts";
import type { EventSignal } from "./events";
import type { Host } from "./host";
import { textMasker } from "./privacy";
import { strings } from "./strings";

const t = strings("notifications", {
  hidden: "An extension has a notice",
  hiddenWhy: "Names are hidden, and pluxy could not check this notice for them.",
});

export const NOTIFICATION_EVENT = "notification";

export interface CoreNotification {
  alert?: boolean;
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
    ...(d.alert === true && { alert: true }),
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

export function hiddenNotificationToast(
  n: CoreNotification,
  names: readonly string[] | undefined,
): ToastInput {
  const toast = notificationToast(n);
  if (!names) return { ...toast, title: t("hidden"), body: t("hiddenWhy") };
  const mask = textMasker(n.account ? [...names, n.account] : names);
  return { ...toast, title: mask(toast.title), body: mask(toast.body) };
}

export interface NotificationFeed {
  handle(signal: EventSignal): void;
  stop(): void;
}

export const REMEMBERED_NOTIFICATIONS = 1000;

export function createNotificationFeed(options: {
  host: Host;
  show: (notification: CoreNotification) => void;
}): NotificationFeed {
  const shown = new Set<string>();
  let baseline = true;
  let live = true;
  let reading = false;
  let again = false;

  const key = (n: CoreNotification) => `${n.id}@${n.at}`;
  const remember = (n: CoreNotification) => {
    shown.add(key(n));
    for (const old of shown) {
      if (shown.size <= REMEMBERED_NOTIFICATIONS) break;
      shown.delete(old);
    }
  };
  const showOnce = (n: CoreNotification) => {
    if (shown.has(key(n))) return;
    remember(n);
    options.show(n);
  };

  const readOnce = async () => {
    const reply = await options.host.call<{ notifications?: unknown }>("GET", "/notifications");
    const kept = reply.body?.notifications;
    if (!live || reply.status !== 200 || !Array.isArray(kept)) return;
    const notifications = kept.flatMap((data) => parseNotification(data) ?? []);
    if (baseline) {
      baseline = false;
      for (const n of notifications) remember(n);
      return;
    }
    for (const n of notifications.reverse()) showOnce(n);
  };

  const catchUp = async () => {
    if (reading) {
      again = true;
      return;
    }
    reading = true;
    try {
      do {
        again = false;
        await readOnce();
      } while (again && live);
    } finally {
      reading = false;
    }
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

export const desktopAlerts = "desktop-alerts";

export function showDesktopAlert(title: string, tag: string) {
  const notification = new Notification("pluxy", { body: title, tag, silent: true });
  notification.onclick = () => {
    window.focus();
    notification.close();
  };
}
