import { useState } from "preact/hooks";
import type { Account } from "../api/accounts";
import { Button, LinkButton, PlanPill, StateChip } from "../base";
import type { PoolMember } from "../base/meter";
import type { PlanLook } from "../base/tiers";
import { resetText } from "../base/when";
import { Icon } from "../icons";
import { useThresholds } from "../meter";
import { accountIdentities, usePrivacy } from "../privacy";
import { strings } from "../strings";
import { clockText } from "../time";
import { useKit } from "../ui";
import { accountHref } from "./account";
import { keepWindow, type Outcome, useOutcome } from "./hooks";
import { providerId } from "./providers";
import { type AccountStatus, type FixRun, type StatusFix, statusTone } from "./status";

const t = strings("parts.accountLine", {
  resets: "resets",
  left: "left",
  checked: "Checked just now",
  resetsTitle: "Resets {when}",
  paidPerUse: "Paid per use",
  fromHome: "From your home",
  moving: "Moving to your home: not refreshed until it confirms",
  movingKey: "Moving to your home: waiting for it to confirm",
  requestsWeek: { one: "{n} request this week", other: "{n} requests this week" },
  noRequestsWeek: "No requests this week",
  notRead: "Not read",
  notReadYet: "Quota not read yet",
  reading: "Reading quota…",
  fixFor: "{fix}: {name}",
});

export const providerColour = (extension?: string) =>
  `var(--px-color-provider-${providerId(extension) || "none"}, var(--px-quota-fallback))`;

export type RunFix = (a: Account, run: FixRun) => Promise<string | undefined>;

export function useFix(done: () => unknown): RunFix {
  const { api } = useKit();
  const outcome = useOutcome();
  return async (a, run) => {
    let r: Outcome;
    switch (run) {
      case "turnOn":
        r = await api.setDisabled(a.id, false);
        break;
      case "clearCooldown":
        r = await api.resetCooldown(a.id);
        break;
      case "checkQuota": {
        const reply = await api.quota(a.id);
        keepWindow(a.id, reply);
        r = reply;
        break;
      }
      case "enableService":
        r = a.extension ? await api.setEnabled(a.extension, true) : undefined;
        break;
      case "useForRequests":
        r = await api.setAccount(a.id, { quota_only: false });
        break;
      default: {
        const never: never = run;
        return never;
      }
    }
    const error = outcome(r);
    if (error === undefined || run === "checkQuota") await done();
    return error;
  };
}

export function FixButton(props: {
  account: Account;
  fix: StatusFix;
  name: string;
  quiet?: boolean;
  size?: "small" | "medium";
  run: RunFix;
}) {
  const p = usePrivacy();
  const [error, setError] = useState<string>();
  const [checked, setChecked] = useState(false);
  const { fix } = props;
  const variant = fix.primary && !props.quiet ? "primary" : "secondary";
  const label = t("fixFor", { fix: fix.label, name: props.name });
  const ids = accountIdentities(props.account);
  return (
    <span class="al-fix" data-part="account-fix">
      {fix.kind === "link" ? (
        <LinkButton href={fix.href} variant={variant} size={props.size ?? "small"} label={label}>
          {fix.label}
        </LinkButton>
      ) : (
        <Button
          variant={variant}
          size={props.size ?? "small"}
          label={label}
          onClick={async () => {
            setError(undefined);
            setChecked(false);
            try {
              const failed = await props.run(props.account, fix.run);
              setError(failed);
              setChecked(failed === undefined && fix.run === "checkQuota");
            } catch (err) {
              setError(err instanceof Error ? err.message : String(err));
            }
          }}
        >
          {fix.label}
        </Button>
      )}
      {checked && !error && (
        <span class="al-fix-note" role="status">
          {t("checked")}
        </span>
      )}
      {error && (
        <span class="al-fix-error" role="alert">
          {p.text(error, ids)}
        </span>
      )}
    </span>
  );
}

export function StatusMark(props: { group: AccountStatus["group"] }) {
  const tone = statusTone(props.group);
  return (
    <span
      class="al-mark"
      data-part="account-state-mark"
      data-tone={tone}
      data-group={props.group}
      aria-hidden="true"
    >
      {props.group === "waiting" ? (
        <Icon name="clock" size={14} />
      ) : props.group === "needs" ? (
        <Icon name="alert" size={14} />
      ) : (
        <span class="al-mark-dot" />
      )}
    </span>
  );
}

export function MiniWindow(props: { label: string; member?: PoolMember; now: number }) {
  const m = props.member;
  const thresholds = useThresholds();
  const left = m?.usedPercent === undefined ? undefined : Math.round(100 - m.usedPercent);
  const at = m?.resetsAt !== undefined && m.resetsAt > props.now ? m.resetsAt : undefined;
  const level =
    left === undefined ? undefined : left <= 0 ? "out" : left < thresholds.low ? "low" : undefined;
  return (
    <span
      class="al-window"
      data-part="account-window"
      data-level={level}
      data-low={left !== undefined && left <= 20 ? "" : undefined}
      data-unread={left === undefined ? "" : undefined}
    >
      <span class="al-window-label">{props.label}</span>
      {left === undefined ? (
        <span class="al-window-track" data-empty="">
          {t("notRead")}
        </span>
      ) : (
        <span class="al-window-track" aria-hidden="true">
          {left > 0 && <span class="al-window-fill" style={{ width: `${left}%` }} />}
        </span>
      )}
      <span class="al-window-left num">
        {left !== undefined && (
          <>
            {left}
            <span class="al-window-unit">%</span>
            <span class="sr-only"> {t("left")}</span>
          </>
        )}
      </span>
      <span
        class="al-window-reset"
        title={at !== undefined ? t("resetsTitle", { when: resetText(at, props.now) }) : undefined}
      >
        {at !== undefined && (
          <>
            <Icon name="refresh" size={12} />
            <span class="sr-only">{t("resets")} </span>
            {clockText(at, props.now)}
          </>
        )}
      </span>
    </span>
  );
}

export interface LineWindow {
  seconds: number;
  label: string;
  member?: PoolMember;
}

export function StatusLine(props: { status: AccountStatus; ids: readonly string[]; chip?: boolean }) {
  const p = usePrivacy();
  const s = props.status;
  return (
    <span class="al-status" data-part="account-status">
      {props.chip !== false && <StateChip tone={statusTone(s.group)}>{s.word}</StateChip>}
      {s.sentence && (
        <span class="al-sentence" title={p.text(s.sentence, props.ids)}>
          {p.text(s.sentence, props.ids)}
        </span>
      )}
    </span>
  );
}

export type WindowsState = "reading" | "read" | "none";

export function plainLine(input: { requests?: number; key: boolean; windows: WindowsState }): string {
  const { requests } = input;
  const used =
    requests === undefined
      ? undefined
      : requests === 0
        ? t("noRequestsWeek")
        : t("requestsWeek", { count: requests, n: requests.toLocaleString() });
  if (input.key) return [t("paidPerUse"), used].filter(Boolean).join(" · ");
  if (input.windows === "reading") return t("reading");
  return used ?? t("notReadYet");
}

export interface LineSelect {
  checked: boolean;
  disabled: boolean;
  label: string;
  onChange: (on: boolean) => void;
}

export function AccountLine(props: {
  account: Account;
  name: string;
  status: AccountStatus;
  plan?: PlanLook;
  windows: LineWindow[];
  windowsState: WindowsState;
  requests?: number;
  now: number;
  quietFix?: boolean;
  run: RunFix;
  select?: LineSelect;
}) {
  const a = props.account;
  const s = props.status;
  const href = accountHref(a.id);
  const ids = [...accountIdentities(a), a.id];
  const quiet = (s.kind === "serving" || s.kind === "kept_aside") && !s.sentence;
  const hasReading = props.windows.some((w) => w.member?.usedPercent !== undefined);
  const waitingBars = s.group === "waiting" && hasReading && props.windows.length > 0;
  const bars = ((quiet || s.kind === "quota_only") && props.windows.length > 0) || waitingBars;
  const plain = (quiet || s.kind === "quota_only") && props.windows.length === 0;
  const noted = !quiet && s.kind !== "quota_only";
  return (
    <li
      class="al-row"
      data-part="account-row"
      data-group={s.group}
      data-status={s.kind}
      data-bars={bars ? "" : undefined}
      data-noted={noted ? "" : undefined}
      data-selected={props.select?.checked ? "" : undefined}
      style={{ "--b-colour": providerColour(a.extension) }}
    >
      {props.select && (
        <label class="al-pick">
          <input
            type="checkbox"
            class="b-check"
            data-part="select"
            aria-label={props.select.label}
            checked={props.select.checked}
            disabled={props.select.disabled}
            onChange={(e) => props.select?.onChange(e.currentTarget.checked)}
          />
        </label>
      )}
      <span class="al-who">
        <StatusMark group={s.group} />
        <a class="al-name" href={href} title={props.name}>
          {props.name}
        </a>
        {props.plan && <PlanPill name={props.plan.name} step={props.plan.step} about={props.plan.about} />}
        {s.kind === "quota_only" && <StateChip tone="muted">{s.word}</StateChip>}
        {a.source === "home" && <StateChip tone="info">{t("fromHome")}</StateChip>}
      </span>
      {bars ? (
        <span class="al-body">
          <span class="al-windows">
            {!noted && s.kind !== "quota_only" && <span class="sr-only">{s.word}. </span>}
            {props.windows.map((w) => (
              <MiniWindow key={w.seconds} label={w.label} member={w.member} now={props.now} />
            ))}
          </span>
        </span>
      ) : (
        plain && (
          <span class="al-body">
            <span class="al-plain">
              <span class="sr-only">{s.word}. </span>
              {plainLine({
                requests: s.kind === "quota_only" ? undefined : props.requests,
                key: a.kind === "api_key",
                windows: props.windowsState,
              })}
            </span>
          </span>
        )
      )}
      {(noted || a.moving || (s.fix && !noted)) && (
        <span class="al-note">
          {noted && (
            <StatusLine status={s} ids={ids} chip={s.kind !== "serving" && s.kind !== "kept_aside"} />
          )}
          <span class="al-act">
            {a.moving && (
              <span class="al-moving" data-part="account-moving">
                {t(a.kind === "api_key" ? "movingKey" : "moving")}
              </span>
            )}
            {s.fix && (
              <FixButton account={a} fix={s.fix} name={props.name} quiet={props.quietFix} run={props.run} />
            )}
          </span>
        </span>
      )}
    </li>
  );
}
