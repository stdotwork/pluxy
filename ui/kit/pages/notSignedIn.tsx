import type { Account, Package } from "../api";
import { LinkButton } from "../base";
import { ProviderMark, providerName } from "../parts";
import { strings } from "../strings";
import { MAIN_KINDS } from "./setup.helpers";

const t = strings("notSignedIn", {
  title: "Not signed in yet",
  about: "These AI services are installed, but no account of yours is in pluxy yet.",
  none: "No account yet.",
  signIn: "Sign in",
  signInTo: "Sign in to {provider}",
});

export function notSignedIn(
  packages: readonly Pick<Package, "id" | "enabled" | "kinds">[] | undefined,
  accounts: readonly Pick<Account, "extension">[] | undefined,
): string[] {
  if (!packages || !accounts) return [];
  const rank = (id: string) => {
    const i = MAIN_KINDS.findIndex((k) => k.id === id);
    return i < 0 ? MAIN_KINDS.length : i;
  };
  return packages
    .filter((p) => p.enabled && p.kinds?.includes("provider") && !accounts.some((a) => a.extension === p.id))
    .map((p) => p.id)
    .sort((a, b) => rank(a) - rank(b) || providerName(a).localeCompare(providerName(b)));
}

export function NotSignedIn(props: { services: readonly string[] }) {
  if (props.services.length === 0) return null;
  return (
    <section class="not-signed-in" data-part="not-signed-in" aria-labelledby="not-signed-in-title">
      <h2 class="not-signed-in-title" id="not-signed-in-title">
        {t("title")}
      </h2>
      <p class="not-signed-in-about">{t("about")}</p>
      <ul class="not-signed-in-list">
        {props.services.map((id) => {
          const name = providerName(id);
          return (
            <li key={id} class="not-signed-in-row" data-extension={id}>
              <ProviderMark extension={id} size="small" />
              <span class="not-signed-in-text">
                <strong>{name}</strong>
                <span>{t("none")}</span>
              </span>
              <LinkButton
                href={`#/add-account?provider=${encodeURIComponent(id)}`}
                label={t("signInTo", { provider: name })}
              >
                {t("signIn")}
              </LinkButton>
            </li>
          );
        })}
      </ul>
    </section>
  );
}
