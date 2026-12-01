import { useEffect, useState } from "preact/hooks";
import type { Account } from "../api/accounts";
import type { QuotaLimit } from "../api/quota";
import { Icon, type IconName } from "../icons";
import { Meter, meterTone, useThresholds } from "../meter";
import { accountIdentities, usePrivacy } from "../privacy";
import { strings } from "../strings";
import { shortDuration } from "../time";
import { Button } from "../ui";
import {
  accountCondition,
  accountFix,
  accountHref,
  accountReason,
  accountServer,
  type Condition,
  conditionTall,
  conditionWord,
  type Group,
  leftPercent,
  planTier,
  providerName,
  resetsIn,
  rowWindows,
  uncheckedReason,
  uncheckedWord,
  windowName,
  windowShort,
} from "./account";
import { type Outcome, useNaming, useOutcome, type Windows } from "./hooks";
import { ProviderMark } from "./providerMark";
import { isQuotaOnly, QuotaOnlyChip, quotaOnlyState } from "./quotaOnly";

const t = strings("parts.accountRow", {
  left: "{percent}% left",
  usedUp: "Used up",
  noLimit: "No limit",
  reading: "Reading limits…",
  none: "No limits reported",
  notReported: "Not reported by {provider}",
  unavailable: "Limits unavailable",
  notRead: "Limits not read",
  notReadTitle: "Open the account to see its limits.",
  titleLeft: "{name}: {percent}% left",
  titleUsedUp: "{name}: used up",
  titleNoLimit: "{name}: no limit",
  titleResets: "{title}, resets in {duration}",
  gauge: "{account}, {name}",
  week: "{count} this week",
});

const MARK: Record<Group, IconName> = {
  needs: "needsYou",
  waiting: "waiting",
  serving: "serving",
  off: "off",
};

function Dot(props: { label: string }) {
  return (
    <svg class="state-dot" viewBox="0 0 10 10" role="img" aria-label={props.label} focusable="false">
      <circle cx="5" cy="5" r="4" />
    </svg>
  );
}

export function GroupMark(props: { c: Condition; unchecked?: boolean; dot?: boolean }) {
  if (props.unchecked) {
    return (
      <span class="group-mark" data-group="unchecked" data-dot={props.dot ? "" : undefined}>
        {props.dot ? <Dot label={uncheckedWord()} /> : <Icon name="waiting" label={uncheckedWord()} />}
      </span>
    );
  }
  const group = props.c.group;
  return (
    <span class="group-mark" data-group={group} data-dot={props.dot ? "" : undefined}>
      {props.dot ? (
        <Dot label={conditionWord(props.c)} />
      ) : (
        <Icon name={MARK[group]} label={conditionWord(props.c)} />
      )}
    </span>
  );
}

export function PlanPill(props: { plan: string; provider?: string }) {
  const plan = props.plan.trim();
  if (!plan) return null;
  return (
    <span class="plan-pill" data-part="plan-pill" data-plan-tier={planTier(plan, props.provider)}>
      {plan}
    </span>
  );
}

function useNow(every = 30_000) {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    const timer = setInterval(() => setNow(Date.now()), every);
    return () => clearInterval(timer);
  }, [every]);
  return now;
}

export function Limits(props: {
  windows?: Windows;
  account: string;
  identities?: readonly string[];
  now?: number;
  provider?: string;
}) {
  const p = usePrivacy();
  const w = props.windows;
  const now = props.now ?? Date.now();
  if (!w) {
    return (
      <span class="limits" data-part="limits" data-state="unread" title={t("notReadTitle")}>
        {t("notRead")}
      </span>
    );
  }
  if (w.state !== "read" || rowWindows(w.limits).length === 0) {
    const word =
      w.state === "reading"
        ? t("reading")
        : w.state === "failed"
          ? t("unavailable")
          : props.provider
            ? t("notReported", { provider: props.provider })
            : t("none");
    return (
      <span
        class="limits"
        data-part="limits"
        data-state={w.state === "read" ? "none" : w.state}
        title={p.text(w.error, props.identities)}
      >
        {word}
      </span>
    );
  }
  return (
    <span class="limits" data-part="limits" data-state="read">
      {rowWindows(w.limits).map((l) => (
        <LimitLine key={l.id} limit={l} account={props.account} now={now} />
      ))}
    </span>
  );
}

export function LimitLine(props: { limit: QuotaLimit; account: string; now?: number; long?: boolean }) {
  const l = props.limit;
  const now = props.now ?? Date.now();
  const thresholds = useThresholds();
  const name = windowName(l);
  const left = leftPercent(l);
  const reset = resetsIn(l, now);
  const countdown = reset === undefined ? undefined : shortDuration(reset / 1000);
  const said = l.unlimited
    ? t("titleNoLimit", { name })
    : left === undefined
      ? name
      : left === 0
        ? t("titleUsedUp", { name })
        : t("titleLeft", { name, percent: left });
  const title = countdown ? t("titleResets", { title: said, duration: countdown }) : said;
  const word = l.unlimited
    ? t("noLimit")
    : left === undefined
      ? ""
      : left === 0
        ? t("usedUp")
        : t("left", { percent: left });
  return (
    <span
      class="limit"
      title={title}
      data-tone={left === undefined ? undefined : meterTone(left, thresholds)}
    >
      <span class="limit-name">{props.long ? windowName(l) : windowShort(l)}</span>
      {left !== undefined ? (
        <Meter
          mode="left"
          percent={left}
          label={t("gauge", { account: props.account, name })}
          valueText={word}
        />
      ) : (
        <span class="meter" data-mode="left" data-tone="none" aria-hidden="true" />
      )}
      <span class="limit-left">{word}</span>
      {countdown && <span class="limit-reset">{countdown}</span>}
    </span>
  );
}

function FixButton(props: {
  account: Account;
  c: Condition;
  name: string;
  identities: readonly string[];
  quiet?: boolean;
  onTurnOn: (id: string) => Promise<Outcome> | Outcome;
  onClearCooldown: (id: string) => Promise<Outcome> | Outcome;
}) {
  const p = usePrivacy();
  const outcome = useOutcome();
  const [error, setError] = useState<string>();
  const fix = accountFix(props.account, props.c);
  if (!fix) return null;
  const variant = props.quiet && fix.variant === "primary" ? "quiet" : fix.variant;
  const label = `${fix.label}: ${props.name}`;
  const button = fix.href ? (
    <a class="btn" data-part="button" data-variant={variant} href={fix.href} aria-label={label}>
      {fix.label}
    </a>
  ) : (
    <Button
      variant={variant}
      label={label}
      onClick={async () => {
        setError(undefined);
        const run = fix.run === "turnOn" ? props.onTurnOn : props.onClearCooldown;
        try {
          setError(outcome(await run(props.account.id)));
        } catch (err) {
          setError(err instanceof Error ? err.message : String(err));
        }
      }}
    >
      {fix.label}
    </Button>
  );
  return (
    <span class="fix">
      {button}
      {error && (
        <span class="fix-error" role="alert" title={p.text(error, props.identities)}>
          {p.text(error, props.identities)}
        </span>
      )}
    </span>
  );
}

export function AccountRow(props: {
  account: Account;
  windows?: Windows;
  wide?: boolean;
  requests?: number;
  running?: ReadonlySet<string>;
  unchecked?: boolean;
  grouped?: boolean;
  quietFix?: boolean;
  onTurnOn: (id: string) => Promise<Outcome> | Outcome;
  onClearCooldown: (id: string) => Promise<Outcome> | Outcome;
}) {
  const p = usePrivacy();
  const naming = useNaming();
  const now = useNow();
  const a = props.account;
  const c = accountCondition(a, props.running, now);
  const name = naming.of(a);
  const address = accountServer(a);
  const ids = [...accountIdentities(a), a.id];
  const href = accountHref(a.id);
  const tall = conditionTall(c);
  const reason = props.unchecked ? uncheckedReason(a) : tall ? accountReason(a, c, now) : undefined;
  const limited = c.group === "serving" || c.group === "waiting";
  const fix = (
    <FixButton
      account={a}
      c={c}
      name={name}
      identities={ids}
      quiet={props.quietFix}
      onTurnOn={props.onTurnOn}
      onClearCooldown={props.onClearCooldown}
    />
  );
  const plan = props.windows?.plan ?? (a.quota?.quota?.plan?.trim() || undefined);
  const provider = a.extension ? providerName(a.extension) : undefined;
  const word = props.unchecked
    ? uncheckedWord()
    : isQuotaOnly(a) && c.kind === "serving"
      ? quotaOnlyState()
      : conditionWord(c);
  return (
    // biome-ignore lint/a11y/useKeyWithClickEvents: a pointer shortcut only; the name's link is the way to the page by keyboard
    // biome-ignore lint/a11y/noStaticElementInteractions: the same shortcut; the row is not a control of its own
    <div
      class="account-row"
      data-part="account-row"
      data-group={c.group}
      data-condition={props.unchecked ? "unchecked" : c.kind}
      data-tall={tall ? "" : undefined}
      data-wide={props.wide ? "" : undefined}
      onClick={(e) => {
        if ((e.target as Element).closest("a, button, input")) return;
        location.hash = href;
      }}
    >
      <div class="account-grid">
        <span class="account-mark">
          <ProviderMark extension={a.extension} named={!!reason && !props.grouped} />
          <GroupMark c={c} unchecked={props.unchecked} dot />
        </span>
        <span class="account-who">
          <span class="account-line">
            <a class="account-name" href={href} title={name}>
              {name}
            </a>
            {isQuotaOnly(a) && <QuotaOnlyChip />}
          </span>
          <span class="account-sub">
            <span class="account-word" aria-hidden="true">
              {word}
            </span>
            {reason ? (
              <span class="account-reason" title={p.text(reason, ids)}>
                {p.text(reason, ids)}
              </span>
            ) : (
              <span class="account-meta">
                {provider && !props.grouped && <span class="account-provider">{provider}</span>}
                {address && (
                  <span class="account-address" title={address}>
                    {address}
                  </span>
                )}
              </span>
            )}
          </span>
        </span>
        <span class="account-plan">{plan && <PlanPill plan={plan} provider={a.extension} />}</span>
        <span class="account-side">
          {limited ? (
            <Limits windows={props.windows} account={name} identities={ids} now={now} provider={provider} />
          ) : (
            !props.wide && fix
          )}
        </span>
        {props.wide && (
          <span class="account-week">
            {props.requests === undefined ? "" : t("week", { count: props.requests.toLocaleString() })}
          </span>
        )}
        {(props.wide || limited) && <span class="account-fix">{fix}</span>}
      </div>
    </div>
  );
}
