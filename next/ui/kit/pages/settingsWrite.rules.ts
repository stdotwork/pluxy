import type { Api } from "../api";
import type { CoreSettings } from "../api/settings";
import type { Reply } from "../host";
import { nest, settingAt } from "./routing.rules";

const MAX_SENDS = 3;

export interface GuardedChange {
  reply: Reply<CoreSettings>;
  fresh?: CoreSettings;
}

const same = (a: unknown, b: unknown) => JSON.stringify(a) === JSON.stringify(b);

export async function changeSettingGuarded(
  api: Pick<Api, "coreSettings" | "changeCoreSettings">,
  seen: CoreSettings | undefined,
  key: string,
  value: unknown,
  words: { changedElsewhere: string; notLoaded: string },
): Promise<GuardedChange> {
  const change = nest(key, value);
  let base = seen?.hash;
  if (!seen || !base) return { reply: await api.changeCoreSettings(change) };
  let fresh: CoreSettings | undefined;
  for (let sends = 1; ; sends++) {
    const reply = await api.changeCoreSettings({ ...change, base_hash: base });
    if (reply.status !== 409 || sends === MAX_SENDS) return { reply, fresh };
    const read = await api.coreSettings();
    if (read.status < 200 || read.status >= 300 || !read.body) return { reply, fresh };
    fresh = read.body;
    if (!same(settingAt(fresh, key), settingAt(seen, key))) {
      return { reply: { status: 409, error: { code: "conflict", message: words.changedElsewhere } }, fresh };
    }
    if (fresh.hash === base)
      return { reply: { status: 409, error: { code: "conflict", message: words.notLoaded } }, fresh };
    base = fresh.hash;
  }
}
