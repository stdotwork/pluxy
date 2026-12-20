import { Fragment } from "preact";
import { useRef } from "preact/hooks";
import { backText, PlanPill, Popover, resetText, useHoverOpen } from "../base";
import type { PoolMember } from "../base/meter";
import { segmentOf } from "../base/pool";
import { strings } from "../strings";
import { shortDuration } from "../time";
import type { ProviderState, WindowGlance } from "./home.helpers";

const t = strings("home.meter", {
  left: "left",
  across: "{count} accounts",
  acrossOf: "{count} of {total} accounts",
  fast: "Running out fast",
  fastWhy: "If you keep using quota at this rate it runs out before it resets.",
  gain: "+{gain}% in {duration}",
  resetsIn: "resets in {duration}",
  notRead: "Not read",
  segment: "{name}: {n}% left",
  segmentNoted: "{name}: {note}, {n}% left",
  segmentNotRead: "{name}: not read",
  segmentNote: "{name}: {note}",
  percentLeft: "{n}% left",
  keyLeft: "Left now",
  keyBack: "Back at reset",
  keyPace: "Even pace",
  keyLabel: "How to read the meters",
});

export type Tone = "good" | "warn" | "bad" | "muted";

export const toneOf = (state: ProviderState): Tone =>
  state === "out" ? "bad" : state === "low" ? "warn" : state === "ok" ? "good" : "muted";

export function StatusShape(props: { tone: Tone; size?: number }) {
  const size = props.size ?? 12;
  return (
    <svg
      class="hm-shape"
      data-tone={props.tone}
      viewBox="0 0 12 12"
      width={size}
      height={size}
      aria-hidden="true"
      focusable="false"
    >
      {props.tone === "good" && <circle cx="6" cy="6" r="4.5" fill="currentColor" />}
      {props.tone === "warn" && (
        <path d="M6 1.2 11 10.2H1Z" fill="currentColor" stroke="currentColor" stroke-linejoin="round" />
      )}
      {props.tone === "bad" && (
        <>
          <circle cx="6" cy="6" r="5" fill="currentColor" />
          <path d="M4 4l4 4M8 4l-4 4" class="hm-shape-cut" stroke-width="1.4" stroke-linecap="round" />
        </>
      )}
      {props.tone === "muted" && (
        <circle cx="6" cy="6" r="4" fill="none" stroke="currentColor" stroke-width="1.5" />
      )}
    </svg>
  );
}

function windowLines(member: PoolMember, now: number) {
  const windows = member.windows ?? [];
  return windows.map((w) => {
    const left = segmentOf({ id: "w", ...w.reading }, now).left;
    const lines = left === undefined ? [t("notRead")] : [t("percentLeft", { n: left })];
    if (left !== undefined && w.reading.resetsAt !== undefined)
      lines.push(resetText(w.reading.resetsAt, now));
    return { label: w.label, lines };
  });
}

function MemberCard(props: { member: PoolMember; now: number }) {
  const { member } = props;
  return (
    <div class="hm-member">
      <div class="hm-member-head">
        <span class="hm-member-name">{member.name}</span>
        {member.plan && (
          <PlanPill name={member.plan.name} step={member.plan.step} about={member.plan.about} />
        )}
      </div>
      {member.note && <p class="hm-member-note">{member.note}</p>}
      <dl class="hm-member-facts">
        {windowLines(member, props.now).map((w) => (
          <Fragment key={w.label}>
            <dt>{w.label}</dt>
            <dd>
              {w.lines.map((line) => (
                <span key={line}>{line}</span>
              ))}
            </dd>
          </Fragment>
        ))}
      </dl>
    </div>
  );
}

function Segment(props: { member: PoolMember; now: number; clear?: string }) {
  const { member, now } = props;
  const anchor = useRef<HTMLButtonElement>(null);
  const hover = useHoverOpen();
  const seg = segmentOf(member, now);
  const known = seg.left !== undefined;
  const name = known
    ? member.note
      ? t("segmentNoted", { name: member.name, n: seg.left ?? 0, note: member.note })
      : t("segment", { name: member.name, n: seg.left ?? 0 })
    : member.note
      ? t("segmentNote", { name: member.name, note: member.note })
      : t("segmentNotRead", { name: member.name });
  const reset = known && member.resetsAt !== undefined ? resetText(member.resetsAt, now) : undefined;
  const left = seg.left ?? 0;
  const back = known && left < 100 ? Math.min(100 - left, seg.refill) : 0;
  const tick = seg.paceAt === undefined ? undefined : `clamp(2px, ${seg.paceAt}%, calc(100% - 2px))`;
  return (
    <>
      <button
        ref={anchor}
        type="button"
        class="hm-seg"
        data-part="home-segment"
        data-unread={known ? undefined : ""}
        data-out={!known && member.note ? "" : undefined}
        data-low={known && left <= 20 ? "" : undefined}
        data-exhausted={member.exhausted ? "" : undefined}
        aria-label={reset ? `${name}, ${reset}` : name}
        aria-haspopup="dialog"
        aria-expanded={hover.open ? "true" : "false"}
        onPointerEnter={hover.enter}
        onPointerLeave={hover.leave}
        onFocus={() => hover.setOpen(true)}
        onBlur={(e) => {
          const next = e.relatedTarget instanceof Element ? e.relatedTarget : null;
          if (!next?.closest('[data-part="popover"]')) hover.setOpen(false);
        }}
        onClick={() => hover.setOpen(true)}
      >
        <span class="hm-seg-track" aria-hidden="true">
          {known && left > 0 && <span class="hm-seg-fill" style={{ width: `${left}%` }} />}
          {back > 0 && <span class="hm-seg-back" style={{ left: `${left}%`, width: `${back}%` }} />}
          {tick && <span class="hm-seg-tick" style={{ left: tick }} />}
        </span>
      </button>
      <Popover
        anchor={anchor}
        open={hover.open}
        onClose={() => hover.setOpen(false)}
        label={member.name}
        clear={props.clear}
        onPointerEnter={hover.enter}
        onPointerLeave={hover.leave}
      >
        <MemberCard member={member} now={now} />
      </Popover>
    </>
  );
}

export function SplitMeter(props: {
  label: string;
  members: PoolMember[];
  now: number;
  size?: "thin" | "bold";
  clear?: string;
}) {
  return (
    <ul class="hm-split" data-size={props.size ?? "bold"} aria-label={props.label}>
      {props.members.map((m) => (
        <li key={m.id} class="hm-split-item">
          <Segment member={m} now={props.now} clear={props.clear} />
        </li>
      ))}
    </ul>
  );
}

export function whenText(w: WindowGlance, now: number): { short: string; full: string } | undefined {
  if (w.refill) {
    const duration = shortDuration(Math.max(0, w.refill.at - now) / 1000);
    return {
      short: t("gain", { gain: w.refill.gain, duration }),
      full: backText(w.refill.gain, w.refill.at, now),
    };
  }
  if (w.resetsAt === undefined) return undefined;
  return {
    short: t("resetsIn", { duration: shortDuration(Math.max(0, w.resetsAt - now) / 1000) }),
    full: resetText(w.resetsAt, now),
  };
}

export const acrossText = (w: WindowGlance) =>
  w.members.length <= 1
    ? undefined
    : w.read === w.members.length
      ? t("across", { count: w.read })
      : t("acrossOf", { count: w.read, total: w.members.length });

export function PaceChip() {
  return (
    <span class="hm-pace" title={t("fastWhy")}>
      <StatusShape tone="warn" size={10} />
      {t("fast")}
    </span>
  );
}

export function WindowCell(props: {
  window: WindowGlance;
  now: number;
  colour: string;
  size?: "thin" | "bold";
}) {
  const { window: w, now } = props;
  const when = whenText(w, now);
  const across = acrossText(w);
  const unread = w.left === undefined;
  return (
    <div
      class="hm-win"
      data-part="home-window"
      data-low={w.left !== undefined && w.left <= 20 ? "" : undefined}
      data-unread={unread ? "" : undefined}
      style={{ "--b-colour": props.colour }}
    >
      <div class="hm-win-top">
        <span class="hm-win-label">
          {w.label}
          {across && !unread && (
            <>
              {" "}
              <span class="hm-win-across num">· {across}</span>
            </>
          )}
        </span>
        {when && (
          <span class="hm-win-when num" title={when.full}>
            {when.short}
          </span>
        )}
      </div>
      <div class="hm-win-figure">
        {unread ? (
          <span class="hm-win-unread">{t("notRead")}</span>
        ) : (
          <>
            <span class="hm-win-num num">{w.left}%</span>
            <span class="hm-win-left">{t("left")}</span>
            {w.pace === "ahead" && <PaceChip />}
          </>
        )}
      </div>
      <SplitMeter label={w.label} members={w.members} now={now} size={props.size} />
    </div>
  );
}

export function MeterLegend() {
  return (
    <ul class="hm-legend" aria-label={t("keyLabel")}>
      <li>
        <span class="hm-legend-swatch" data-kind="left" aria-hidden="true" />
        {t("keyLeft")}
      </li>
      <li>
        <span class="hm-legend-swatch" data-kind="back" aria-hidden="true" />
        {t("keyBack")}
      </li>
      <li>
        <span class="hm-legend-swatch" data-kind="pace" aria-hidden="true" />
        {t("keyPace")}
      </li>
    </ul>
  );
}
