import { useState } from "preact/hooks";
import { type Account, type AccountChange, problem } from "../api";
import { accountIdentities, usePrivacy } from "../privacy";
import { strings } from "../strings";
import { useKit } from "../ui";
import { sameEditableAccount } from "./accountSettings.helpers";

const t = strings("accountSave", {
  failed: "Couldn’t load the latest settings. Try again to reload them. Your edit is still here.",
  replaced: "This account or its sign-in changed. Reopen the account before editing.",
});

export function useAccountSave() {
  const { api, unauthorized } = useKit();
  const privacy = usePrivacy();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const [conflict, setConflict] = useState<Account>();
  const [retry, setRetry] = useState<Account>();
  const reset = () => {
    setRetry(undefined);
    setError(undefined);
    setConflict(undefined);
  };
  const compare = async (base: Account, why?: string) => {
    setConflict(undefined);
    const fresh = await api.account(base.id);
    if (fresh.status === 401) return unauthorized();
    const current = fresh.body?.account;
    if (!current || problem(fresh)) {
      setRetry(base);
      return setError(t("failed"));
    }
    setRetry(undefined);
    if (!current.settings_revision || !sameEditableAccount(base, current)) return setError(t("replaced"));
    if (why && current.settings_revision === base.settings_revision) return setError(why);
    setConflict(current);
  };
  const save = async (base: Account, change: AccountChange, done: (saved: Account) => void) => {
    if (busy) return;
    setBusy(true);
    setError(undefined);
    try {
      if (retry) return await compare(retry);
      const revision = base.settings_revision;
      const reply = await api.setAccount(
        base.id,
        revision ? { ...change, settings_revision: revision } : change,
      );
      if (reply.status === 401) return unauthorized();
      const why = problem(reply);
      if (why === undefined) {
        reset();
        return done(reply.body?.account ?? base);
      }
      if (
        revision &&
        reply.status === 409 &&
        (reply.error?.code === "settings_changed" || reply.error?.code === "conflict")
      ) {
        return await compare(
          base,
          reply.error.code === "conflict" ? privacy.text(why, accountIdentities(base)) : undefined,
        );
      }
      setError(privacy.text(why, accountIdentities(base)));
    } finally {
      setBusy(false);
    }
  };
  return { busy, error, conflict, reset, save, retry };
}
