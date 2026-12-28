import type { ServedModel } from "../api";
import { Button, LinkButton } from "../base";
import { accountHref, tryAgainWord } from "../parts";
import { usePrivacy } from "../privacy";
import { rich, strings } from "../strings";
import { Notice, useKit, useLoad } from "../ui";

const t = strings("requests.noServe", {
  loading: "Reading the models pluxy serves…",
  failed: "Could not read the models pluxy serves.",
  fallback:
    "Set your tool to a model pluxy serves, or add a model alias to an account. {tools} shows where to set the model.",
  serves: "These accounts serve:",
  more: "{models} and {count} more",
  addAlias: "Add an alias",
  addAliasFor: "Add an alias on {account}",
  openAccount: "Open {account}",
  open: "Open",
  fix: "To make this request work, set the tool's model to one of these ({tools} has the text for each tool), or add a model alias to an account: an alias makes {model} go to one of that account's models.",
  tools: "Tools",
  pick: "Choose one of these models in your tool. {tools} shows where to set it.",
  none: "pluxy serves no models yet. Add an account, and then set the tool's model to one of its models.",
  addAccount: "Add an account",
});

const NAMED = 5;

export function modelsByAccount(models: ServedModel[]): { account: string; models: string[] }[] {
  const by = new Map<string, string[]>();
  for (const m of models) {
    for (const account of m.accounts) {
      const list = by.get(account) ?? [];
      list.push(m.id);
      by.set(account, list);
    }
  }
  return [...by].map(([account, list]) => ({ account, models: list }));
}

export const aliasHref = (accountId: string, alias: string) =>
  `${accountHref(accountId)}?alias=${encodeURIComponent(alias)}`;

export function NoServeHelp(props: {
  model: string;
  name: (account: string) => string;
  idOf: (account: string) => string;
  editable: (account: string) => boolean;
}) {
  const { api } = useKit();
  const p = usePrivacy();
  const served = useLoad("models", api.servedModels);
  if (served.phase === "loading") return <p class="muted">{t("loading")}</p>;
  const rows = modelsByAccount(served.data?.models ?? []);
  if (served.data && rows.length === 0) {
    return (
      <p class="request-next">
        {t("none")} <a href="#/add-account">{t("addAccount")}</a>
      </p>
    );
  }
  const advice = !served.data
    ? t("fallback")
    : rows.some((r) => props.editable(props.idOf(r.account)))
      ? t("fix", { model: p.text(props.model) })
      : t("pick");
  return (
    <>
      {served.data ? (
        <>
          <p>{t("serves")}</p>
          <ul class="request-served-models">
            {rows.map((r) => {
              const names = r.models.slice(0, NAMED).join(", ");
              const models =
                r.models.length > NAMED
                  ? t("more", { models: names, count: r.models.length - NAMED })
                  : names;
              const account = props.name(r.account);
              const id = props.idOf(r.account);
              const editable = props.editable(r.account);
              return (
                <li key={r.account}>
                  <span class="request-server">{account}</span>
                  <LinkButton
                    size="small"
                    href={editable ? aliasHref(id, props.model) : accountHref(id)}
                    label={
                      editable
                        ? rows.length > 1
                          ? t("addAliasFor", { account })
                          : t("addAlias")
                        : t("openAccount", { account })
                    }
                  >
                    {t(editable ? "addAlias" : "open")}
                  </LinkButton>
                  <span class="request-served-list">{p.text(models)}</span>
                </li>
              );
            })}
          </ul>
        </>
      ) : (
        <Notice tone="danger">
          {t("failed")} {served.error && p.text(served.error)}{" "}
          <Button size="small" disabled={served.loading} onClick={served.reload}>
            {tryAgainWord()}
          </Button>
        </Notice>
      )}
      <p class="request-next">{rich(advice, { tools: <a href="#/tools">{t("tools")}</a> })}</p>
    </>
  );
}
