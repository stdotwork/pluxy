import { flowsQuery, trendQuery } from "../kit/pages/homeToday";
import { API, EARLY, type EarlyReplies, KEY } from "./places";

const HOME = /^#?\/?(home)?$/;

export const homeReads = (now: number): string[] => [
  "/setup",
  "/accounts",
  "/status",
  `/usage?${flowsQuery(now)}`,
  `/usage?${trendQuery(now)}`,
  "/usage/events?before=0&limit=40&since=7d",
  "/client-keys",
  "/devices",
  "/settings",
  "/link",
  "/packages",
  "/outages",
];

export const everyPageReads = ["/setup", "/accounts", "/status", "/packages", "/link"];

function heldKey(): string | null {
  try {
    return sessionStorage.getItem(KEY) ?? localStorage.getItem(KEY);
  } catch {
    return null;
  }
}

export function readEarly(hash: string, key: string | null, now: number, ask: typeof fetch): EarlyReplies {
  const replies = new Map<string, Promise<Response>>();
  if (!key) return { key: "", at: now, replies };
  for (const path of HOME.test(hash) ? homeReads(now) : everyPageReads) {
    const reply = ask(API + path, {
      headers: { Authorization: `Bearer ${key}`, "X-Pluxy-Client": "panel" },
      credentials: "omit",
      cache: "no-store",
      redirect: "error",
      referrerPolicy: "no-referrer",
    });
    replies.set(path, reply);
    const drop = () => replies.delete(path);
    reply.then((r) => r.ok || drop(), drop);
  }
  return { key, at: now, replies };
}

if (typeof document !== "undefined")
  Object.assign(window, { [EARLY]: readEarly(location.hash, heldKey(), Date.now(), fetch) });
