import type { Account, Package } from "../api";
import { LinkButton } from "../base";
import { ProviderMark, providerName } from "../parts";
import { strings } from "../strings";
import { MAIN_KINDS } from "./setup.helpers";

const t = strings("notSignedIn", {
  title: "Not signed in yet",
  short: "Not signed in",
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

const signInHref = (id: string) => `#/add-account?provider=${encodeURIComponent(id)}`;

export function SignInLinks(props: { services: readonly string[] }) {
  return (
    <div class="sign-in-links" data-part="not-signed-in">
      <span class="sign-in-links-title">{t("short")}</span>
      {props.services.map((id) => {
        const name = providerName(id);
        return (
          <a
            key={id}
            class="sign-in-link"
            href={signInHref(id)}
            aria-label={t("signInTo", { provider: name })}
            data-extension={id}
          >
            <ProviderMark extension={id} size="small" />
            {name}
          </a>
        );
      })}
    </div>
  );
}

export function NotSignedIn(props: { services: readonly string[] }) {
  if (props.services.length === 0) return null;
  return (
    <section class="not-signed-in" data-part="not-signed-in" aria-labelledby="not-signed-in-title">
      <h2 class="not-signed-in-title" id="not-signed-in-title">
        {t("title")}
      </h2>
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
              <LinkButton href={signInHref(id)} label={t("signInTo", { provider: name })}>
                {t("signIn")}
              </LinkButton>
            </li>
          );
        })}
      </ul>
    </section>
  );
}
