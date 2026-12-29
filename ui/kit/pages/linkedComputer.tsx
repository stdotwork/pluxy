import type { ComponentChildren } from "preact";
import type { Device } from "../api/devices";
import { Icon } from "../icons";
import { ProviderMark } from "../parts";
import { usePrivacy } from "../privacy";
import { strings } from "../strings";
import { CommandLine } from "./commandLine";
import { problemOf } from "./computers";
import { MissingProviders } from "./deviceProviders";
import type { LentRow } from "./devices.helpers";

const t = strings("linkedComputer", {
  linked: "{name} is linked.",
  joined: "Joined {group}.",
  connecting: "Waiting for it to connect.",
  connected: "It is connected.",
  shares: { one: "This home shares one account.", other: "This home shares {count} accounts." },
  chosenNone: "No accounts were chosen.",
  unavailable: "Chosen accounts unavailable.",
  usesNone: "Add an account to share",
  own: {
    one: "One account was on it already and stays there: {names}. To use it on all your computers, open it there and choose Move to your home.",
    other:
      "{count} accounts were on it already and stay there: {names}. To use one on all your computers, open it there and choose Move to your home.",
  },
  group: "In Devices, open the group, choose accounts and select Save group.",
  access: "In Devices, select {name}. Under Accounts from home, choose an account and select Save access.",
  check: "On the linked computer, choose Check again in Setup. Connect tools once an account is ready.",
  tools: "Once an account is ready, open Tools on the linked computer or run this there.",
});

function Line(props: { done?: boolean; children: ComponentChildren }) {
  return (
    <li data-done={props.done ? "" : undefined}>
      {props.done ? <Icon name="check" size={16} /> : <span class="joined-wait" aria-hidden="true" />}
      <span>{props.children}</span>
    </li>
  );
}

export function LinkedComputer(props: {
  device: Device;
  groupName?: (name: string) => string;
  rows: readonly LentRow[];
  reload: () => void;
}) {
  const p = usePrivacy();
  const { device: d } = props;
  const name = p.id(d.name);
  const lent = props.rows.filter((r) => r.lent && (!d.limited_to || d.limited_to.includes(r.id)));
  const providers = [...new Set(lent.flatMap((r) => (r.extension ? [r.extension] : [])))];
  const own = (d.status?.accounts ?? []).filter((a) => a.source !== "home");
  const problem = problemOf(d);
  const needsProvider = problem?.kind === "missing" || problem?.kind === "adding";
  return (
    <section class="joined" aria-label={name}>
      <p class="joined-title" role="status">
        <Icon name="computer" size={18} />
        <strong>{t("linked", { name })}</strong>
      </p>
      <ul class="joined-lines">
        {d.group && <Line done>{t("joined", { group: props.groupName?.(d.group) ?? p.id(d.group) })}</Line>}
        <Line done={d.online}>{t(d.online ? "connected" : "connecting")}</Line>
        <Line done>
          {lent.length > 0 ? (
            <span class="joined-uses">
              {t("shares", { count: lent.length })}
              {providers.map((id) => (
                <ProviderMark key={id} extension={id} size="small" named />
              ))}
            </span>
          ) : d.limited_to ? (
            t(d.limited_to.length ? "unavailable" : "chosenNone")
          ) : (
            <a href="#/accounts">{t("usesNone")}</a>
          )}
        </Line>
        {own.length > 0 && (
          <Line done>
            {t("own", { count: own.length, names: own.map((a) => p.text(a.label || a.name)).join(", ") })}
          </Line>
        )}
      </ul>
      <MissingProviders name={name} problem={problem} online={d.online} device={d.id} reload={props.reload} />
      {!needsProvider && (
        <>
          {!lent.length && d.limited_to && <p>{t(d.group ? "group" : "access", { name })}</p>}
          {lent.length > 0 && d.online ? (
            <>
              <p>{t("tools")}</p>
              <CommandLine command="pluxy setup" />
            </>
          ) : (
            <p>{t("check")}</p>
          )}
        </>
      )}
    </section>
  );
}
