import type { ComponentChildren } from "preact";
import { useState } from "preact/hooks";
import { type Account, problem, type QuotaLimit, type QuotaReply } from "../api";
import { Meter, type Tone } from "../base";
import type { Reply } from "../host";
import { Icon, type IconName } from "../icons";
import {
  type AccountStatus,
  accountHref,
  FixButton,
  leftPercent,
  providerColour,
  providerName,
  QuotaMissed,
  quotaMiss,
  type RunFix,
  statusTone,
  type Windows,
} from "../parts";
import { usePrivacy } from "../privacy";
import { rich, strings } from "../strings";
import { fullTime } from "../time";
import { useKit, when } from "../ui";
import {
  balanceLabel,
  isBalanceLimit,
  isUnreadWindow,
  limitTitle,
  paidUsageReason,
  resetLabel,
} from "./account.helpers";
import { BankedResets } from "./bankedResets";
import { believableReset } from "./home.helpers";

const t = strings("account.parts", {
  said: "{provider} said: “{error}”",
  saidAt: "{provider} said: “{error}”, {when}",
  brokenFix:
    "Remove it and add it again. If you have a copy of its file, put it back and restart pluxy instead.",
  details: "Details",
  openSettingsFile: "Open the settings file",
  subscription: "{provider} subscription",
  apiKey: "{provider} API key, paid per use",
  otherKind: "{provider} account",
  inFile: "Set in pluxy's settings file",
  fromHome: "From your home",
  noLimit: "No limit",
  subscriptionEnds: "Subscription ends {date}",
  notRead: "pluxy reads its quota while it can take requests.",
  reading: "Reading quota…",
  none: "No quota reported",
  notReported: "{provider} doesn't report quota for it.",
  paidPerUse: "An API key is paid per use, so it has no quota to show.",
  unavailable: "Couldn't read its quota.",
});

export function useRun(reload: () => void) {
  const { unauthorized } = useKit();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const run = async (call: () => Promise<Reply<unknown>>, then?: () => void) => {
    setBusy(true);
    setError(undefined);
    const r = await call();
    setBusy(false);
    if (r.status === 401) return unauthorized();
    const why = problem(r);
    if (why !== undefined) return setError(why);
    reload();
    then?.();
  };
  return { busy, error, run };
}

export const kindLine = (a: Account) => {
  const provider = providerName(a.extension);
  const kind =
    a.kind === "oauth"
      ? t("subscription", { provider })
      : a.kind === "api_key"
        ? t("apiKey", { provider })
        : t("otherKind", { provider });
  if (a.source === "config") return `${kind} · ${t("inFile")}`;
  if (a.source === "home") return `${kind} · ${t("fromHome")}`;
  return kind;
};

export const kindIcon = (a: Account): IconName => {
  if (a.source === "home") return "home";
  if (a.source === "config") return "file";
  return a.kind === "api_key" ? "key" : "user";
};

const CALLOUT_ICON: Record<Tone, IconName> = {
  good: "checkCircle",
  warn: "alert",
  bad: "xCircle",
  info: "clock",
  muted: "circlePause",
};

export function Callout(props: {
  account: Account;
  status: AccountStatus;
  name: string;
  ids: readonly string[];
  signingIn?: boolean;
  onItsPage?: boolean;
  run: RunFix;
}) {
  const p = usePrivacy();
  const { account: a, status: s } = props;
  const plain = s.kind === "serving" && !s.sentence;
  if (plain || s.kind === "kept_aside" || s.kind === "quota_only") return null;
  const failing = s.group === "needs" || s.group === "waiting";
  const error = failing ? a.last_error : undefined;
  const provider = providerName(a.extension);
  const configKey = s.kind === "key_refused" && a.source === "config";
  const selfLink = props.onItsPage && s.fix?.kind === "link" && s.fix.href === accountHref(a.id);
  const showFix = s.fix && !selfLink && !(props.signingIn && s.fix.kind === "link");
  const tone = statusTone(s.group);
  return (
    <section class="account-callout" data-part="account-callout" data-tone={tone} aria-label={s.word}>
      <span class="account-callout-icon" aria-hidden="true">
        <Icon name={CALLOUT_ICON[tone]} size={16} />
      </span>
      <div class="account-callout-text">
        {s.sentence && <p class="account-callout-sentence">{p.text(s.sentence, props.ids)}</p>}
        {error && (
          <p class="account-said muted">
            {a.last_error_at
              ? rich(t("saidAt", { provider, error: p.text(error.message, props.ids) ?? "" }), {
                  when: when(a.last_error_at),
                })
              : t("said", { provider, error: p.text(error.message, props.ids) ?? "" })}
          </p>
        )}
        {s.kind === "unreadable" && (
          <>
            <p>{t("brokenFix")}</p>
            {a.health?.why && (
              <details class="account-details">
                <summary>{t("details")}</summary>
                <pre class="mono">{p.text(a.health.why, props.ids)}</pre>
              </details>
            )}
          </>
        )}
      </div>
      {(configKey || showFix) && (
        <div class="account-callout-actions">
          {configKey ? (
            <a
              class="b-button"
              data-part="button"
              data-variant="primary"
              data-size="medium"
              href={`#/settings/config-file?account=${encodeURIComponent(a.id)}`}
            >
              <span class="b-button-text">{t("openSettingsFile")}</span>
            </a>
          ) : s.fix ? (
            <FixButton account={a} fix={s.fix} name={props.name} size="medium" run={props.run} />
          ) : null}
        </div>
      )}
    </section>
  );
}

function LimitNote(props: { limit: QuotaLimit; reason?: string }) {
  const text = [props.limit.note, props.reason].filter(Boolean).join(" ");
  return text ? <p class="account-limit-note">{text}</p> : null;
}

function AccountLimit(props: {
  limit: QuotaLimit;
  exhausted: boolean;
  now: number;
  colour: string;
  reason?: string;
  after?: ComponentChildren;
}) {
  const l = props.limit;
  if (isBalanceLimit(l)) {
    const b = balanceLabel(l);
    return (
      <div class="account-limit account-balance">
        <span class="account-limit-name" title={b.title}>
          {b.title}
        </span>
        <span class="account-balance-value">{b.value}</span>
        <LimitNote limit={l} reason={props.reason} />
      </div>
    );
  }
  const title = limitTitle(l);
  const left = leftPercent(l);
  if (left === undefined && !isUnreadWindow(l, props.now)) {
    const reset = resetLabel(l, props.now);
    return (
      <div class="account-limit account-limit-plain">
        <span class="account-limit-name" title={title}>
          {title}
        </span>
        <span class="account-limit-right">
          {l.unlimited && <span class="account-limit-value">{t("noLimit")}</span>}
          {reset &&
            (reset.at ? (
              <time class="account-limit-reset" dateTime={reset.at.toISOString()} title={fullTime(reset.at)}>
                {reset.text}
              </time>
            ) : (
              <span class="account-limit-reset">{reset.text}</span>
            ))}
        </span>
        <LimitNote limit={l} reason={props.reason} />
      </div>
    );
  }
  return (
    <div class="account-limit" title={title}>
      <Meter label={title} left={left} resetsAt={believableReset(l, props.now)} now={props.now} />
      {props.after}
      <LimitNote limit={l} reason={props.reason} />
    </div>
  );
}

function LimitsEmpty(props: { icon: IconName; text: string; title?: string; busy?: boolean }) {
  return (
    <div
      class="account-limits-empty"
      role={props.busy ? "status" : undefined}
      aria-busy={props.busy ? "true" : undefined}
      title={props.title}
    >
      <span class="account-limits-empty-icon" aria-hidden="true">
        <Icon name={props.icon} size={16} />
      </span>
      <p class="muted">{props.text}</p>
    </div>
  );
}

export function LimitList(props: {
  w?: Windows;
  name: string;
  account: Account;
  exhausted: boolean;
  ids: readonly string[];
  now: number;
  after?: (limit: QuotaLimit) => ComponentChildren;
  resetDone: (quota: QuotaReply | null) => void;
}) {
  const p = usePrivacy();
  const w = props.w;
  const a = props.account;
  if (!w) return <p class="muted">{t("notRead")}</p>;
  const noneText =
    a.kind === "api_key"
      ? t("paidPerUse")
      : a.extension
        ? t("notReported", { provider: providerName(a.extension) })
        : t("none");
  const hasFoot = w.endsAt !== undefined;
  return (
    <div class="account-limits" data-part="limits" data-state={w.state}>
      {w.state === "reading" && <LimitsEmpty icon="loader" text={t("reading")} busy />}
      {w.state === "none" && <LimitsEmpty icon={a.kind === "api_key" ? "coins" : "gauge"} text={noneText} />}
      {w.state === "failed" && (
        <LimitsEmpty icon="alertCircle" text={t("unavailable")} title={p.text(w.error, props.ids)} />
      )}
      {w.missed && <QuotaMissed miss={quotaMiss(w)} now={props.now} ids={props.ids} />}
      {w.limits.map((l) => (
        <AccountLimit
          key={l.id}
          limit={l}
          exhausted={props.exhausted}
          now={props.now}
          colour={providerColour(a.extension)}
          reason={l.paid ? paidUsageReason(w.limits, a.spend_paid_usage === true, props.now) : undefined}
          after={props.after?.(l)}
        />
      ))}
      {w.resets && <BankedResets account={a} name={props.name} resets={w.resets} done={props.resetDone} />}
      {hasFoot && (
        <div class="account-limits-foot">
          {w.endsAt !== undefined && (
            <span>
              <Icon name="clock" size={14} />
              {rich(t("subscriptionEnds"), { date: when(w.endsAt) })}
            </span>
          )}
        </div>
      )}
    </div>
  );
}
