import type { ComponentChildren } from "preact";
import type { ClientKey, Package } from "../api";
import type { LinkRequest } from "../api/devices";
import { LinkButton } from "../base";
import { DEVICES_ADDRESS } from "../homeLink";
import { Icon } from "../icons";
import { FixButton, ProviderMark, type RunFix, requestHref, requestSource, useNaming } from "../parts";
import { usePrivacy } from "../privacy";
import { failureWord } from "../states";
import { strings } from "../strings";
import { clockText, parseTime } from "../time";
import { providerAccountsHash } from "./accounts.helpers";
import { lower } from "./activity";
import type { AccountsProblem, OutProblem, ToolsProblem } from "./homeProblems";
import { SourceMark } from "./requestsRunning";

const t = strings("home.band", {
  title: "Needs you",
  failing: "Its last {count} requests for {model} failed: {reason}",
  failingMany: "Their last requests for {model} failed: {reason}",
  seeWhy: "See why",
  seeWhyOf: "See why {tool} fails",
  aTool: "A coding tool",
  others: { one: "{names} and 1 more", other: "{names} and {count} more" },
  more: { one: "1 more on Accounts", other: "{count} more on Accounts" },
  seeAccounts: "See the accounts",
  wantsLink: "{name} wants to link to this pluxy",
  sameWords: "Approve it only if it shows the same words: {match}",
  look: "Look at it",
});

const SHOWN = 4;
const NAMES_SHOWN = 4;

function listed(names: readonly string[]): string {
  const shown = names.slice(0, NAMES_SHOWN).join(", ");
  const count = names.length - NAMES_SHOWN;
  return count > 0 ? t("others", { names: shown, count }) : shown;
}

function Line(props: {
  part?: string;
  mark: ComponentChildren;
  name: ComponentChildren;
  why?: ComponentChildren;
  under?: string;
  fix?: ComponentChildren;
}) {
  return (
    <li class="home-need" data-part={props.part}>
      <Icon name="needsYou" size={14} />
      {props.mark}
      <span class="home-need-text">
        {props.name}
        <span class="home-need-why">{props.why}</span>
        {props.under && <span class="home-need-under">{props.under}</span>}
      </span>
      {props.fix && <span class="home-need-fix">{props.fix}</span>}
    </li>
  );
}

export function HomeProblemsBand(props: {
  accounts: AccountsProblem[];
  out: OutProblem[];
  tools: ToolsProblem[];
  asking: readonly LinkRequest[];
  keys?: ClientKey[];
  packages?: Package[];
  run: RunFix;
  now: number;
}) {
  const p = usePrivacy();
  const naming = useNaming();
  const { accounts, out, tools, asking } = props;
  if (accounts.length + out.length + tools.length + asking.length === 0) return null;
  const more = accounts.slice(SHOWN).reduce((sum, x) => sum + x.accounts.length, 0);
  return (
    <section class="home-needs" data-part="needs-band" aria-label={t("title")}>
      <h2 class="sr-only">{t("title")}</h2>
      <ul class="home-needs-list">
        {asking.map((x) => (
          <Line
            key={x.id}
            part="home-asking"
            mark={
              <span class="req-mark" aria-hidden="true">
                <Icon name="devices" size={14} />
              </span>
            }
            name={<span class="home-need-name">{t("wantsLink", { name: p.id(x.name) })}</span>}
            why={t("sameWords", { match: x.match })}
            fix={
              <LinkButton size="small" variant="primary" href={DEVICES_ADDRESS}>
                {t("look")}
              </LinkButton>
            }
          />
        ))}
        {tools.slice(0, SHOWN).map(({ key, tools: failing }) => {
          const [first] = failing;
          if (!first) return null;
          const { newest, cause, count } = first;
          const names = [
            ...new Set(
              failing.map(
                (x) =>
                  requestSource({ event: x.newest, keys: props.keys, packages: props.packages, mask: p.id })
                    ?.name ?? t("aTool"),
              ),
            ),
          ];
          const at = parseTime(newest.timestamp);
          const said = { model: p.text(newest.model), reason: lower(failureWord(cause)) };
          return (
            <Line
              key={key}
              part="home-failing"
              mark={<SourceMark event={newest} keys={props.keys} name={names[0] ?? ""} kind="key" />}
              name={<span class="home-need-name">{listed(names)}</span>}
              why={
                <>
                  {names.length > 1 ? t("failingMany", said) : t("failing", { count, ...said })}
                  {at && ` · ${clockText(at, props.now)}`}
                </>
              }
              fix={
                <LinkButton
                  size="small"
                  href={requestHref(cause.id)}
                  label={t("seeWhyOf", { tool: listed(names) })}
                >
                  {t("seeWhy")}
                </LinkButton>
              }
            />
          );
        })}
        {out.map((x) => (
          <Line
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
            <Line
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
