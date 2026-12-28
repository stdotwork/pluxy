export const API = "/v0/management";
export const KEY = "pluxy.session";
export const EARLY = "pluxyEarly";
export const EARLY_LASTS_MS = 8_000;
export const EARLY_SHARED_MS = 1_000;
export const CATCH_UP_AFTER_MS = 1_500;

export type PanelResponse = Pick<Response, "ok" | "status" | "headers" | "text">;

export interface EarlyReplies {
  key: string;
  at: number;
  taken?: number;
  replies: Map<string, Promise<PanelResponse>>;
}

const held = () => (globalThis as { [EARLY]?: EarlyReplies })[EARLY];

export const hasEarly = () => (held()?.replies.size ?? 0) > 0;

export function takeEarly(path: string, key: string | undefined, now = Date.now()) {
  const early = held();
  if (!early || early.key !== key || now - early.at > EARLY_LASTS_MS) return undefined;
  early.taken ??= now;
  if (now - early.taken > EARLY_SHARED_MS) return undefined;
  return early.replies.get(path);
}

export function forgetEarly() {
  held()?.replies.clear();
}
