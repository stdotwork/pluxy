import { homeQueries } from "../kit/pages/homeToday";
import { API, EARLY, type EarlyReplies, KEY } from "./places";

const HOME = /^#?\/?(home)?$/;

export function homeReads(now: number): string[] {
  const { today, yesterday } = homeQueries(new Date(now));
  return [
    "/setup",
    "/accounts",
    "/status",
    `/usage?${today}`,
    `/usage?${yesterday}`,
    "/usage/events?before=0&limit=40&since=7d",
    "/client-keys",
    "/devices",
    "/settings",
    "/link",
    "/packages",
    "/outages",
  ];
}

export const everyPageReads = ["/setup", "/accounts", "/status", "/packages", "/link"];

function heldKey(): string | null {
  try {
    return sessionStorage.getItem(KEY) ?? localStorage.getItem(KEY);
  } catch {
    return null;
  }
}

export function readEarly(
  hash: string,
  key: string | null,
  now: number,
  ask: (url: string, options: RequestInit) => Promise<Response>,
): EarlyReplies {
  const replies: EarlyReplies["replies"] = new Map();
  if (!key) return { key: "", at: now, replies };
  for (const path of HOME.test(hash) ? homeReads(now) : everyPageReads) {
    const drop = () => replies.delete(path);
    const reply = ask(API + path, {
      headers: { Authorization: `Bearer ${key}`, "X-Pluxy-Client": "panel" },
      credentials: "omit",
      cache: "no-store",
      redirect: "error",
      referrerPolicy: "no-referrer",
    }).then((response) => {
      if (!response.ok) drop();
      const text = response.text();
      text.catch(drop);
      return { ok: response.ok, status: response.status, headers: response.headers, text: () => text };
    });
    replies.set(path, reply);
    reply.catch(drop);
  }
  return { key, at: now, replies };
}

if (typeof document !== "undefined")
  Object.assign(window, { [EARLY]: readEarly(location.hash, heldKey(), Date.now(), fetch) });
