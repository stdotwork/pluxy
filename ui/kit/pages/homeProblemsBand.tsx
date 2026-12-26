import type { ComponentChildren } from "preact";
import type { ClientKey, Package } from "../api";
import { LinkButton } from "../base";
import { FixButton, ProviderMark, type RunFix, requestHref, requestSource, useNaming } from "../parts";
import { usePrivacy } from "../privacy";
import { failureWord } from "../states";
import { strings } from "../strings";
import { clockText, parseTime } from "../time";
import { providerAccountsHash } from "./accounts.helpers";
import { lower } from "./activity";
import { NeedLine } from "./homeNeedLine";
import type { AccountsProblem, OutProblem, ToolsProblem } from "./homeProblems";
import { SourceMark } from "./requestsRunning";

const t = strings("home.band", {
  title: "Needs you",
  failing: "Its last {count} requests for {model} failed: {reason}",
  failingMany: "Their last requests for {model} failed: {reason}",
  failingModels: "Requests for {count} models keep failing: {reason}",
  seeWhy: "See why",
  seeWhyOf: "See why {tool} fails",
  aTool: "A coding tool",
  onComputer: "{tool} on {computer}",
  onComputers: "{tool} on {count} computers",
  others: { one: "{names} and 1 more", other: "{names} and {count} more" },
  more: { one: "1 more on Accounts", other: "{count} more on Accounts" },
  seeAccounts: "See the accounts",
});

const SHOWN = 4;
const NAMES_SHOWN = 4;

function listed(names: readonly string[]): string {
  const shown = names.slice(0, NAMES_SHOWN).join(", ");
  const count = names.length - NAMES_SHOWN;
  return count > 0 ? t("others", { names: shown, count }) : shown;
}

export function HomeProblemsBand(props: {
  accounts: AccountsProblem[];
  out: OutProblem[];
  tools: ToolsProblem[];
  outages?: ComponentChildren;
  broken?: ComponentChildren;
  keys?: ClientKey[];
  packages?: Package[];
  run: RunFix;
  now: number;
}) {
  const p = usePrivacy();
  const naming = useNaming();
  const { accounts, out, tools } = props;
  if (accounts.length + out.length + tools.length === 0 && !props.outages && !props.broken) return null;
  const more = accounts.slice(SHOWN).reduce((sum, x) => sum + x.accounts.length, 0);
  return (
    <section class="home-needs" data-part="needs-band" aria-label={t("title")}>
      <h2 class="sr-only">{t("title")}</h2>
      <ul class="home-needs-list">
        {props.outages}
        {props.broken}
        {tools.slice(0, SHOWN).map(({ key, tools: failing, models }) => {
          const [first] = failing;
          if (!first) return null;
          const { newest, cause, count } = first;
          const { keys, packages } = props;
          const names = [
            ...new Set(
              failing.map(
                (x) => requestSource({ event: x.newest, keys, packages, mask: p.id })?.name ?? t("aTool"),
              ),
            ),
          ];
          const computers = new Set(failing.map((x) => x.newest.device_name ?? ""));
          const [computer] = computers;
          const who =
            computers.size > 1
              ? t("onComputers", { tool: listed(names), count: computers.size })
              : computer
                ? t("onComputer", { tool: listed(names), computer: p.id(computer) })
                : listed(names);
          const at = parseTime(newest.timestamp);
          const said = { model: p.text(newest.model), reason: lower(failureWord(cause)) };
          return (
            <NeedLine
              key={key}
              part="home-failing"
              mark={<SourceMark event={newest} keys={props.keys} name={names[0] ?? ""} kind="key" />}
              name={<span class="home-need-name">{who}</span>}
              why={
                <>
                  {models.length > 1
                    ? t("failingModels", { count: models.length, reason: said.reason })
                    : names.length > 1
                      ? t("failingMany", said)
                      : t("failing", { count, ...said })}
                  {at && ` · ${clockText(at, props.now)}`}
                </>
              }
              under={models.length > 1 ? listed(models.map((model) => p.text(model))) : undefined}
              fix={
                <LinkButton
                  size="small"
                  href={models.length > 1 ? "#/requests?failed=1" : requestHref(cause.id)}
                  label={t("seeWhyOf", { tool: who })}
                >
                  {t("seeWhy")}
                </LinkButton>
              }
            />
          );
        })}
        {out.map((x) => (
          <NeedLine
            key={x.extension}
            part="home-out"
            mark={<ProviderMark extension={x.extension} />}
            name={<span class="home-need-name">{x.title}</span>}
            why={x.why}
            fix={
              <LinkButton size="small" href={providerAccountsHash(x.extension)}>
                {t("seeAccounts")}
              </LinkButton>
            }
          />
        ))}
        {accounts.slice(0, SHOWN).map((x) => {
          const [first] = x.accounts;
          if (!first) return null;
          const names = x.accounts.map(naming.of);
          return (
            <NeedLine
              key={x.key}
              part="home-need"
              mark={<ProviderMark extension={x.extension} />}
              name={
                x.title ? (
                  <span class="home-need-name">{x.title}</span>
                ) : (
                  <a class="home-need-name" href={`#/accounts/${encodeURIComponent(first.id)}`}>
                    {names[0]}
                  </a>
                )
              }
              why={x.why ?? p.text(x.status.sentence)}
              under={x.title ? listed(names) : undefined}
              fix={
                x.fix && (
                  <FixButton account={first} fix={x.fix} name={x.title ?? names[0] ?? ""} run={props.run} />
                )
              }
            />
          );
        })}
      </ul>
      {more > 0 && (
        <a class="home-more" href="#/accounts?show=needs">
          {t("more", { count: more })}
        </a>
      )}
    </section>
  );
}
