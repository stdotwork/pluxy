import type { Account } from "../api";
import { accountHref } from "../parts";
import { strings } from "../strings";
import { Notice } from "../ui";
import { isGone } from "./whoMayUse.helpers";

const t = strings("goneKeys", {
  kept: {
    one: "An account is kept from a key that no longer exists here. Check who may use it:",
    other: "{count} accounts are kept from keys that no longer exist here. Check who may use them:",
  },
  choose: "Choose again for {name}",
});

export function GoneKeysNotice(props: { accounts: readonly Account[]; name: (a: Account) => string }) {
  const gone = props.accounts.filter(isGone);
  if (gone.length === 0) return null;
  return (
    <Notice tone="warn">
      {t("kept", { count: gone.length })}
      {gone.map((a) => (
        <span key={a.id}>
          {" "}
          <a href={accountHref(a.id)}>{t("choose", { name: props.name(a) })}</a>
        </span>
      ))}
    </Notice>
  );
}
