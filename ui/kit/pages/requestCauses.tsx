import { useState } from "preact/hooks";
import type { UsageEvent } from "../api";
import { Button } from "../base";
import { Icon } from "../icons";
import { FAILURE_GROUPS, type FailureGroup, failureGroupOf, failureGroupWord } from "../states";
import { strings } from "../strings";
import { clockText, parseTime } from "../time";
import { onAnotherComputer } from "./activity";
import { devicesHash } from "./computers";

const t = strings("requests.causes", {
  title: "Why they failed",
  from: "Counted over the last {count} failed requests pluxy keeps.",
  auth: "Sign-in or key refused",
  last: "last {time}",
  accounts: { one: "{names}", other: "{count} accounts" },
  models: { one: "{names}", other: "{count} models" },
  "do.not_found": "The model was unavailable here at the time. Check which models are available now.",
  pinnedModel:
    "Each request counted here was pinned to an account that could not serve the model. To allow another account, change the pin in your tool or session.",
  mixedModel:
    "For pinned requests, change the pin in your tool or session to allow another account. For other requests, check available models where they ran.",
  pinnedQuota:
    "Each request counted here was pinned to an account with no quota left. Wait for a reset or change the pin in your tool or session to allow another account.",
  mixedQuota:
    "Wait for a reset, top up, or add another account. For pinned requests, change the pin in your tool or session to allow another account.",
  onDevice: "The model was unavailable on {computer} at the time. Check Tools → Models there.",
  acrossComputers:
    "The model was unavailable where the request ran. Open a request to see which computer to check.",
  checkDevice: "View in Devices",
  "do.quota": "The account has nothing left. Wait for its reset, top it up, or add another account.",
  "do.rate_limit": "The provider slowed the account down. pluxy tries it again by itself.",
  "do.auth": "A key or a sign-in was refused. Sign in to the account again, or connect the tool again.",
  "do.refused": "The provider refused the account, for example for a payment. Open a request to read why.",
  "do.account_closed": "The provider closed the account. Use another one.",
  "do.upstream": "The provider had an error. Try again in a moment.",
  "do.unavailable": "No account could take it at that moment. See which ones rest or need you.",
  "do.paused": "The provider kept failing, so pluxy paused it and tries again by itself.",
  "do.extension_timeout": "The provider took too long to answer. Try again.",
  "do.cancelled": "The tool or you stopped it. Nothing to fix.",
  "do.invalid_request": "The provider refused what the tool sent. Open a request to read why.",
  "do.unsupported": "The provider cannot do what the tool asked for. Pick another model in the tool.",
  "do.providerStopped": "The provider's extension stopped in the middle. See if it runs now.",
  "do.internal": "Check pluxy’s log on the computer that handled the request.",
  more: { one: "Show 1 more cause", other: "Show {count} more causes" },
  openAccount: "Open account",
  openAccounts: "Open Accounts",
  openModels: "See models",
  openExtensions: "Open Extensions",
  openLogs: "Open the log",
});

const FIRST = 4;

export interface Cause {
  group: FailureGroup;
  count: number;
  newest?: UsageEvent;
  remote?: boolean;
  pinned: number;
  device?: string;
  accounts: string[];
  models: string[];
}

export function causesOf(events: readonly UsageEvent[]): Cause[] {
  const causes = new Map<FailureGroup, Cause>();
  for (const e of events) {
    const group = e.failed ? failureGroupOf(e.error_code) : undefined;
    if (!group) continue;
    const cause = causes.get(group) ?? {
      group,
      count: 0,
      pinned: 0,
      newest: e,
      device: e.device,
      accounts: [],
      models: [],
    };
    cause.count++;
    if (e.pinned_account) cause.pinned++;
    if (onAnotherComputer(e)) cause.remote = true;
    if (cause.device !== e.device) cause.device = undefined;
    if (e.account && !cause.accounts.includes(e.account)) cause.accounts.push(e.account);
    if (e.model && !cause.models.includes(e.model)) cause.models.push(e.model);
    causes.set(group, cause);
  }
  return FAILURE_GROUPS.flatMap((group) => causes.get(group) ?? []).sort((a, b) => b.count - a.count);
}

const WHERE: Partial<Record<FailureGroup, "accounts" | "models" | "extensions" | "logs">> = {
  not_found: "models",
  unsupported: "models",
  quota: "accounts",
  rate_limit: "accounts",
  auth: "accounts",
  refused: "accounts",
  account_closed: "accounts",
  unavailable: "accounts",
  providerStopped: "extensions",
  internal: "logs",
};

const PLACES = {
  models: { label: "openModels", href: "#/models" },
  extensions: { label: "openExtensions", href: "#/extensions" },
  logs: { label: "openLogs", href: "#/logs" },
  accounts: { label: "openAccounts", href: "#/accounts" },
} as const;

function advice(cause: Cause, computer?: string) {
  if (cause.group === "quota" && cause.pinned)
    return cause.pinned === cause.count ? t("pinnedQuota") : t("mixedQuota");
  if (cause.group === "not_found") {
    if (cause.pinned) return cause.pinned === cause.count ? t("pinnedModel") : t("mixedModel");
    if (cause.remote) return computer ? t("onDevice", { computer }) : t("acrossComputers");
  }
  return t(`do.${cause.group}`);
}

function wayOut(cause: Cause, idOf: (account: string) => string, computer?: string) {
  const where = WHERE[cause.group];
  if (!where || !cause.count) return undefined;
  if (cause.remote)
    return computer && where !== "logs"
      ? { label: t("checkDevice"), href: devicesHash({ pick: cause.device }) }
      : undefined;
  if (cause.group === "not_found" && cause.pinned) return undefined;
  const [only, second] = cause.accounts;
  if (where === "accounts" && only !== undefined && second === undefined)
    return { label: t("openAccount"), href: `#/accounts/${encodeURIComponent(idOf(only))}` };
  return { label: t(PLACES[where].label), href: PLACES[where].href };
}

export function RequestCauses(props: {
  causes: readonly Cause[];
  linked?: ReadonlyMap<string, string>;
  picked?: FailureGroup;
  counted: number;
  capped: boolean;
  now: number;
  accountName: (id: string) => string;
  modelName: (model: string) => string;
  idOf: (account: string) => string;
  onPick: (group: FailureGroup | undefined) => void;
}) {
  const [all, setAll] = useState(false);
  const shown = props.causes.filter((c, i) => all || i < FIRST || c.group === props.picked);
  const left = props.causes.length - shown.length;
  return (
    <section class="causes" aria-labelledby="request-causes" data-part="failure-reasons">
      <h2 id="request-causes">{t("title")}</h2>
      <ul>
        {shown.map((cause) => {
          const on = props.picked === cause.group;
          const computer = cause.device && props.linked?.get(cause.device);
          const out = wayOut(cause, props.idOf, computer);
          const at = cause.newest && parseTime(cause.newest.timestamp);
          const names = cause.accounts.length > 0 ? cause.accounts : cause.models;
          const who =
            names.length === 0
              ? undefined
              : cause.accounts.length > 0
                ? t("accounts", { count: names.length, names: props.accountName(names[0] ?? "") })
                : t("models", { count: names.length, names: props.modelName(names[0] ?? "") });
          return (
            <li key={cause.group} class="cause" data-picked={on ? "" : undefined}>
              <button
                type="button"
                class="reason-chip"
                data-reason={cause.group}
                aria-pressed={on}
                onClick={() => props.onPick(on ? undefined : cause.group)}
              >
                <span class="reason-count">{cause.count.toLocaleString()}</span>
                <span class="cause-text">
                  <span class="cause-name">
                    {cause.group === "auth" ? t("auth") : failureGroupWord(cause.group)}
                  </span>
                  <span class="cause-do">{advice(cause, computer)}</span>
                </span>
                <span class="cause-facts">
                  {who && <span>{who}</span>}
                  {at && <time>{t("last", { time: clockText(at, props.now) })}</time>}
                </span>
              </button>
              {out ? (
                <a class="cause-out" href={out.href}>
                  {out.label}
                  <Icon name="chevron" size={12} />
                </a>
              ) : (
                <span class="cause-out" />
              )}
            </li>
          );
        })}
      </ul>
      {left > 0 && (
        <div class="now-more">
          <Button size="small" variant="ghost" onClick={() => setAll(true)}>
            {t("more", { count: left })}
          </Button>
        </div>
      )}
      {props.capped && <p class="cause-note">{t("from", { count: props.counted.toLocaleString() })}</p>}
    </section>
  );
}
