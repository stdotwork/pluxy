import type { ComponentChildren } from "preact";
import { useState } from "preact/hooks";
import type { Account } from "../api/accounts";
import { Button, clockText, LinkButton, Meter, PlanPill, StateChip } from "../base";
import type { PoolMember } from "../base/pool";
import type { PlanLook } from "../base/tiers";
import { Icon } from "../icons";
import { accountIdentities, usePrivacy } from "../privacy";
import { strings } from "../strings";
import { useKit } from "../ui";
import { accountHref, type Billing, billingOf, billingWord } from "./account";
import { keepWindow, type Outcome, type QuotaMiss, useOutcome, windowsGeneration } from "./hooks";
import { providerId } from "./providers";
import { type AccountStatus, type FixRun, type StatusFix, statusTone } from "./status";

const t = strings("parts.accountLine", {
  checked: "Checked just now",
  now: "In use",
  next: "Next",
  nextFor: "Next for {model}",
  fromHome: "From your home",
  moving: "Moving to your home: not refreshed until it confirms",
  movingKey: "Moving to your home: waiting for it to confirm",
  requestsWeek: { one: "{n} request this week", other: "{n} requests this week" },
  noRequestsWeek: "No requests this week",
  notReadYet: "Quota not read yet",
  reading: "Reading quota…",
  fixFor: "{fix}: {name}",
  missed: "Not refreshed, read {time}",
  unread: "Could not read quota",
  needsCheck: "pluxy can't vouch for it, so check it in Extensions before you install it.",
  needsCheckHere: "pluxy can't vouch for it, so look at it in Devices before you install it.",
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
        r = await api.setDisabled(a.id, false, undefined, a.pause_revision);
        break;
      case "clearCooldown":
        r = await api.resetCooldown(a.id);
        break;
      case "checkQuota": {
        const from = windowsGeneration(a.id);
        const reply = await api.quota(a.id);
        if (from !== windowsGeneration(a.id)) return undefined;
        keepWindow(a.id, reply);
        r = reply;
        break;
      }
      case "enableService":
        r = a.extension ? await api.setEnabled(a.extension, true) : undefined;
        break;
      case "installService": {
        if (!a.extension) return undefined;
        const installed = await api.installFrom({ kind: "registry", id: a.extension });
        if (installed.kind === "gate") return t(a.source === "home" ? "needsCheckHere" : "needsCheck");
        r = installed.kind === "failed" ? installed.reply : undefined;
        break;
      }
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
  const ids = [...accountIdentities(props.account), props.account.id];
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
  return (
    <span
      class="b-chip al-mark"
      data-part="account-state-mark"
      data-tone={statusTone(props.group)}
      data-group={props.group}
      aria-hidden="true"
    >
      <span class="b-chip-dot" />
    </span>
  );
}

export function MiniWindow(props: { warning?: string; label?: string; member?: PoolMember; now: number }) {
  const m = props.member;
  const left = m?.usedPercent === undefined ? undefined : 100 - m.usedPercent;
  const at = m?.resetsAt !== undefined && m.resetsAt > props.now ? m.resetsAt : undefined;
  return (
    <span class="al-window" data-part="account-window" data-unread={left === undefined ? "" : undefined}>
      <Meter stacked label={props.label} left={left} resetsAt={at} now={props.now} />
      {props.warning && (
        <span class="quota-pace" data-short="true">
          {props.warning}
        </span>
      )}
    </span>
  );
}

export interface LineWindow {
  warning?: string;
  seconds: number;
  label: string;
  member?: PoolMember;
}

export type Turn = "now" | "next";

const SAID = new Set<AccountStatus["group"]>(["needs", "waiting", "unchecked", "serving"]);

export function StateWord(props: {
  status: AccountStatus;
  turn?: Turn;
  model?: string;
  ids: readonly string[];
}) {
  const p = usePrivacy();
  const { status: s, turn } = props;
  const sentence = s.sentence ? p.text(s.sentence, props.ids) : undefined;
  const title = turn === "next" && props.model ? t("nextFor", { model: props.model }) : sentence;
  return (
    <span class="al-state" data-part="account-status" data-group={s.group} data-turn={turn} title={title}>
      <StateChip tone={statusTone(s.group)}>{turn ? t(turn) : s.word}</StateChip>
    </span>
  );
}

export function StatusSentence(props: { status: AccountStatus; ids: readonly string[] }) {
  const p = usePrivacy();
  const { group, sentence } = props.status;
  if (!sentence || !SAID.has(group)) return null;
  const words = p.text(sentence, props.ids);
  return (
    <span class="al-sentence" title={words}>
      {words}
    </span>
  );
}

export function QuotaMissed(props: { miss?: QuotaMiss; now: number; ids: readonly string[] }) {
  const p = usePrivacy();
  const { miss } = props;
  if (!miss) return null;
  return (
    <span class="al-missed" data-part="quota-missed" title={p.text(miss.error, props.ids)}>
      <Icon name="alert" size={12} />
      {miss.readAt === undefined ? t("unread") : t("missed", { time: clockText(miss.readAt, props.now) })}
    </span>
  );
}

export type WindowsState = "reading" | "read" | "none" | "failed";

export function plainLine(input: { requests?: number; billing?: Billing; windows: WindowsState }): string {
  const { requests, billing } = input;
  const used =
    requests === undefined
      ? undefined
      : requests === 0
        ? t("noRequestsWeek")
        : t("requestsWeek", { count: requests, n: requests.toLocaleString() });
  if (billing) return [billingWord(billing), used].filter(Boolean).join(" · ");
  if (input.windows === "reading") return t("reading");
  return used ?? (input.windows === "failed" ? "" : t("notReadYet"));
}

export type LineBody = "windows" | "sentence" | "plain" | "none";

export function lineBody(s: AccountStatus, windows: readonly LineWindow[], saidAbove = false): LineBody {
  const read = windows.some((w) => w.member?.usedPercent !== undefined);
  if (saidAbove) return read ? "windows" : "none";
  if (s.kind === "exhausted" && read) return "windows";
  if (s.sentence && SAID.has(s.group)) return "sentence";
  if (s.group === "serving" || s.group === "aside") return windows.length > 0 ? "windows" : "plain";
  return "sentence";
}

export const lineFix = (s: AccountStatus, body: LineBody, saidAbove = false): StatusFix | undefined =>
  saidAbove || s.kind === "kept_aside" || (s.kind === "exhausted" && body === "windows") ? undefined : s.fix;

export interface LineSelect {
  checked: boolean;
  disabled: boolean;
  label: string;
  onChange: (on: boolean) => void;
}

export function LineName(
  props: Pick<LineProps, "account" | "name" | "select" | "href" | "picked" | "tags"> & { class: string },
) {
  const name = props.select ? (
    <span class={props.class}>{props.name}</span>
  ) : (
    <a
      class={props.class}
      href={props.href ?? accountHref(props.account.id)}
      title={props.name}
      aria-current={props.picked ? "true" : undefined}
    >
      {props.name}
    </a>
  );
  return props.tags ? (
    <span class="account-tagged">
      {name}
      <small title={props.tags}>{props.tags}</small>
    </span>
  ) : (
    name
  );
}

export function LinePick(props: { select: LineSelect }) {
  const { select } = props;
  return (
    <label class="al-pick" title={select.label}>
      <input
        type="checkbox"
        class="b-check"
        data-part="select"
        aria-label={select.label}
        checked={select.checked}
        disabled={select.disabled}
        onChange={(e) => select.onChange(e.currentTarget.checked)}
      />
    </label>
  );
}

export interface LineProps {
  account: Account;
  name: string;
  status: AccountStatus;
  turn?: Turn;
  model?: string;
  href?: string;
  picked?: boolean;
  plan?: PlanLook;
  windows: LineWindow[];
  windowsState: WindowsState;
  miss?: QuotaMiss;
  requests?: number;
  now: number;
  quietFix?: boolean;
  saidAbove?: boolean;
  run: RunFix;
  select?: LineSelect;
  tags?: string;
  found?: ComponentChildren;
  actions?: ComponentChildren;
}

export function LineBodyText(props: LineProps & { body: LineBody; ids: readonly string[]; note?: string }) {
  const { account: a, body, now } = props;
  return (
    <span class="al-body">
      {body === "windows" ? (
        <span class="al-windows">
          {props.windows.map((w) => (
            <MiniWindow key={w.seconds} label={w.label} member={w.member} now={now} warning={w.warning} />
          ))}
        </span>
      ) : body === "plain" ? (
        <span class="al-plain">
          {props.note ??
            plainLine({
              requests: props.status.kind === "quota_only" ? undefined : props.requests,
              billing: billingOf(a),
              windows: props.windowsState,
            })}
        </span>
      ) : body === "sentence" ? (
        <StatusSentence status={props.status} ids={props.ids} />
      ) : null}
      <QuotaMissed miss={props.miss} now={now} ids={props.ids} />
      {a.moving && (
        <span class="al-moving" data-part="account-moving">
          {t(a.kind === "api_key" ? "movingKey" : "moving")}
        </span>
      )}
      {props.found}
    </span>
  );
}

export function lineLook(props: Pick<LineProps, "account" | "status" | "windows" | "miss" | "saidAbove">) {
  return {
    "data-group": props.status.group,
    "data-status": props.status.kind,
    "data-body": lineBody(props.status, props.windows, props.saidAbove),
    "data-stale": props.miss ? "" : undefined,
    style: { "--b-colour": providerColour(props.account.extension) },
  };
}

export function LineCells(props: LineProps & { note?: string }) {
  const a = props.account;
  const s = props.status;
  const ids = [...accountIdentities(a), a.id];
  const body = lineBody(s, props.windows, props.saidAbove);
  const fix = lineFix(s, body, props.saidAbove);
  return (
    <>
      <span class="al-who">
        <LineName {...props} class="al-name" />
        {props.plan && <PlanPill name={props.plan.name} step={props.plan.step} about={props.plan.about} />}
        {a.source === "home" && <StateChip tone="info">{t("fromHome")}</StateChip>}
      </span>
      <StateWord status={s} turn={props.turn} model={props.model} ids={ids} />
      <LineBodyText {...props} body={body} ids={ids} />
      {fix && (
        <span class="al-act">
          <FixButton account={a} fix={fix} name={props.name} quiet={props.quietFix} run={props.run} />
        </span>
      )}
      {props.actions}
    </>
  );
}

export function AccountLine(props: LineProps) {
  return (
    <li
      class="al-row"
      data-part="account-row"
      data-selected={props.select?.checked ? "" : undefined}
      data-picked={props.picked ? "" : undefined}
      {...lineLook(props)}
    >
      {props.select && <LinePick select={props.select} />}
      <LineCells {...props} />
    </li>
  );
}
