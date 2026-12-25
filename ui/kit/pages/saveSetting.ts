import { useRef } from "preact/hooks";
import type { CoreSettings } from "../api/settings";
import { useKit } from "../ui";
import { configText } from "./configStrings";
import { changeSettingGuarded, settingsAfterSave } from "./settingsWrite.rules";

export function useSaveSetting(settings: CoreSettings, reload: () => void) {
  const { api } = useKit();
  const seen = useRef(settings);
  const given = useRef(settings);
  if (given.current !== settings) {
    given.current = settings;
    seen.current = settings;
  }
  return async (key: string, value: unknown) => {
    const { reply, fresh } = await changeSettingGuarded(api, seen.current, key, value, {
      changedElsewhere: configText("changedElsewhere"),
    });
    const ok = reply.status >= 200 && reply.status < 300;
    if (ok && reply.body) seen.current = settingsAfterSave(seen.current, key, reply.body, fresh);
    else if (fresh) seen.current = fresh;
    if (fresh || ok) reload();
    return reply;
  };
}
