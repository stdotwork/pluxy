import type { Api } from "../api";
import type { CoreSettings, SettingsChange } from "../api/settings";
import type { Reply } from "../host";

export const settingAt = (settings: CoreSettings, key: string): unknown =>
  key.split(".").reduce<unknown>((v, k) => (v as Record<string, unknown> | undefined)?.[k], settings);

export function nest(key: string, value: unknown): SettingsChange {
  const path = key.split(".");
  const last = path.pop() as string;
  const out: Record<string, unknown> = {};
  let at = out;
  for (const k of path) {
    const inner: Record<string, unknown> = {};
    at[k] = inner;
    at = inner;
  }
  at[last] = value;
  return out as SettingsChange;
}

const MAX_SENDS = 3;

export interface GuardedChange {
  reply: Reply<CoreSettings>;
  fresh?: CoreSettings;
}

export const same = (a: unknown, b: unknown) => JSON.stringify(a) === JSON.stringify(b);

export function withSetting(settings: CoreSettings, key: string, value: unknown): CoreSettings {
  const [first, ...rest] = key.split(".");
  const at = settings as unknown as Record<string, unknown>;
  const inner = rest.length
    ? withSetting((at[first as string] ?? {}) as CoreSettings, rest.join("."), value)
    : value;
  return { ...at, [first as string]: inner } as unknown as CoreSettings;
}

export function settingsAfterSave(
  before: CoreSettings,
  key: string,
  saved: CoreSettings,
  fresh?: CoreSettings,
): CoreSettings {
  return { ...withSetting(fresh ?? before, key, settingAt(saved, key)), hash: saved.hash };
}

export async function changeSettingGuarded(
  api: Pick<Api, "coreSettings" | "changeCoreSettings">,
  seen: CoreSettings | undefined,
  key: string,
  value: unknown,
  words: { changedElsewhere: string },
): Promise<GuardedChange> {
  const change = nest(key, value);
  let base = seen?.hash;
  if (!seen || !base) return { reply: await api.changeCoreSettings(change) };
  let fresh: CoreSettings | undefined;
  for (let sends = 1; ; sends++) {
    const reply = await api.changeCoreSettings({ ...change, base_hash: base });
    if ((reply.status !== 409 && reply.status !== 0) || sends === MAX_SENDS) return { reply, fresh };
    const read = await api.coreSettings();
    if (read.status < 200 || read.status >= 300 || !read.body) return { reply, fresh };
    fresh = read.body;
    if (same(settingAt(fresh, key), value)) return { reply: { status: 200, body: fresh }, fresh };
    if (reply.status === 0) return { reply, fresh };
    if (!same(settingAt(fresh, key), settingAt(seen, key))) {
      return { reply: { status: 409, error: { code: "conflict", message: words.changedElsewhere } }, fresh };
    }
    if (fresh.hash === base) return { reply, fresh };
    base = fresh.hash;
  }
}

export type VersionedSend<R> = { kind: "sent"; reply: Reply<R> } | { kind: "changed" };

export async function sendOnVersion<R>(o: {
  etag: string | undefined;
  send: (ifMatch: string | undefined) => Promise<Reply<R>>;
  reread: () => Promise<{ etag?: string; unchanged: boolean } | undefined>;
}): Promise<VersionedSend<R>> {
  let etag = o.etag;
  for (let sends = 1; ; sends++) {
    const reply = await o.send(etag);
    if (reply.status !== 412 || sends === MAX_SENDS) return { kind: "sent", reply };
    const now = await o.reread();
    if (!now || now.etag === undefined || now.etag === etag) return { kind: "sent", reply };
    if (!now.unchanged) return { kind: "changed" };
    etag = now.etag;
  }
}
