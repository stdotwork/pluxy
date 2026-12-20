import { Fragment } from "preact";
import { useRef, useState } from "preact/hooks";
import { useThresholds } from "../meter";
import { strings } from "../strings";
import { PlanPill } from "./pill";
import { type PoolInput, poolMaths, type SegmentMaths, segmentOf, type WindowReading } from "./pool";
import { Popover, useHoverOpen } from "./popover";
import type { TierStep } from "./tiers";
import { backText, resetText } from "./when";

const t = strings("base.meter", {
  left: "left",
  aheadOfPace: "Running out fast",
  aheadOfPaceWhy: "If you keep using quota at this rate it runs out before it resets.",
  refill: "The lighter part shows what comes back at reset.",
  pace: "The line shows how much would be left at an even pace.",
  leftAcross: "left across {count} accounts",
  leftAcrossOf: "left across {count} of {total} accounts",
  percentLeft: "{n}% left",
  notRead: "Not read",
  segment: "{name}: {n}% left",
  segmentNotRead: "{name}: not read",
  segmentNote: "{name}: {note}",
  showEmail: "Show email",
  hideEmail: "Hide email",
  email: "Email",
  pooled: "{label}, {n}% left across {count} of {total} accounts",
});

export interface MemberWindow {
  label: string;
  reading: WindowReading;
}

export interface PoolMember extends PoolInput {
  name: string;
  plan?: { name: string; step?: TierStep; about?: string };
  email?: string;
  windows?: MemberWindow[];
  note?: string;
}

export type MeterSource = { kind: "one"; reading: WindowReading } | { kind: "pool"; members: PoolMember[] };

export function MeterKey() {
  return (
    <p class="b-meter-key">
      <span class="b-key-refill">{t("refill")}</span> <span class="b-key-pace">{t("pace")}</span>
    </p>
  );
}

function Fill(props: { segment: SegmentMaths }) {
  const { left, refill, paceAt } = props.segment;
  const hatch = left === undefined || left >= 100 ? 0 : Math.min(100 - left, refill);
  const tick = paceAt === undefined ? undefined : `clamp(3px, ${paceAt}%, calc(100% - 3px))`;
  return (
    <>
      <span
        class="b-bar-clip"
        data-paced={tick ? "" : undefined}
        style={tick ? { "--b-tick": tick } : undefined}
      >
        {left !== undefined && left > 0 && <span class="b-bar-fill" style={{ width: `${left}%` }} />}
        {hatch > 0 && <span class="b-bar-refill" style={{ width: `${hatch}%` }} />}
      </span>
      {tick && <span class="b-bar-tick" style={{ left: tick }} />}
    </>
  );
}

function Bar(props: { reading: WindowReading; now: number }) {
  return (
    <span class="b-bar" aria-hidden="true">
      <Fill segment={segmentOf({ id: "one", ...props.reading }, props.now)} />
    </span>
  );
}

function Reveal(props: { email: string }) {
  const [shown, setShown] = useState(false);
  return (
    <button
      type="button"
      class="b-reveal"
      data-shown={shown ? "" : undefined}
      aria-label={shown ? t("hideEmail") : t("showEmail")}
      onClick={() => setShown(!shown)}
    >
      {shown ? props.email : t("showEmail")}
    </button>
  );
}

function windowLines(reading: WindowReading, now: number): string[] {
  const left = segmentOf({ id: "w", ...reading }, now).left;
  if (left === undefined) return [t("notRead")];
  const lines = [t("percentLeft", { n: left })];
  if (reading.resetsAt !== undefined) lines.push(resetText(reading.resetsAt, now));
  return lines;
}

function MemberCard(props: { member: PoolMember; label: string; now: number }) {
  const { member, now } = props;
  const windows = member.windows ?? [{ label: props.label, reading: member }];
  return (
    <div class="b-member">
      <div class="b-member-head">
        <span class="b-member-name">{member.name}</span>
        {member.plan && (
          <PlanPill name={member.plan.name} step={member.plan.step} about={member.plan.about} />
        )}
      </div>
      {member.note && <p class="b-member-note">{member.note}</p>}
      {member.email && (
        <div class="b-member-facts">
          <span class="b-member-key">{t("email")}</span>
          <Reveal email={member.email} />
        </div>
      )}
      <div class="b-member-facts">
        {windows.map((w) => (
          <Fragment key={w.label}>
            <span class="b-member-key">{w.label}</span>
            <span class="b-member-value">
              {windowLines(w.reading, now).map((line) => (
                <span key={line} class="b-member-line">
                  {line}
                </span>
              ))}
            </span>
          </Fragment>
        ))}
      </div>
    </div>
  );
}

function Segment(props: { member: PoolMember; segment: SegmentMaths; label: string; now: number }) {
  const { member, segment } = props;
  const anchor = useRef<HTMLButtonElement>(null);
  const hover = useHoverOpen();
  const known = segment.left !== undefined;
  const name = known
    ? t("segment", { name: member.name, n: segment.left ?? 0 })
    : member.note
      ? t("segmentNote", { name: member.name, note: member.note })
      : t("segmentNotRead", { name: member.name });
  const reset = known && member.resetsAt !== undefined ? resetText(member.resetsAt, props.now) : undefined;
  return (
    <>
      <button
        ref={anchor}
        type="button"
        class="b-segment-bar"
        data-part="pool-segment"
        data-unread={known ? undefined : ""}
        data-out={!known && member.note ? "" : undefined}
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
        <span class="b-segment-label" aria-hidden="true">
          <span class="b-segment-name">{member.name}</span>
          <span class="b-segment-left">{known ? `${segment.left}%` : (member.note ?? t("notRead"))}</span>
        </span>
        <span class="b-segment-track" aria-hidden="true">
          <Fill segment={segment} />
        </span>
      </button>
      <Popover
        anchor={anchor}
        open={hover.open}
        onClose={() => hover.setOpen(false)}
        label={member.name}
        onPointerEnter={hover.enter}
        onPointerLeave={hover.leave}
      >
        <MemberCard member={member} label={props.label} now={props.now} />
      </Popover>
    </>
  );
}

export function PooledBar(props: { label: string; members: PoolMember[]; now: number; colour?: string }) {
  const maths = poolMaths(props.members, props.now);
  return (
    <div
      class="b-pool"
      data-part="pooled-bar"
      style={props.colour ? { "--b-colour": props.colour } : undefined}
    >
      <ul
        class="b-pool-grid"
        aria-label={t("pooled", {
          label: props.label,
          n: maths.left ?? 0,
          count: maths.segments.filter((x) => x.left !== undefined).length,
          total: props.members.length,
        })}
      >
        {props.members.map((member, i) => {
          const segment = maths.segments[i];
          return segment ? (
            <li key={member.id} class="b-pool-item">
              <Segment member={member} segment={segment} label={props.label} now={props.now} />
            </li>
          ) : null;
        })}
      </ul>
    </div>
  );
}

export function WindowMeter(props: {
  label: string;
  source: MeterSource;
  now: number;
  colour?: string;
  unreported?: string;
  stale?: string;
}) {
  const { source, now } = props;
  const members: PoolInput[] = source.kind === "one" ? [{ id: "one", ...source.reading }] : source.members;
  const maths = poolMaths(members, now);
  const left = maths.left;
  const read = maths.segments.filter((x) => x.left !== undefined).length;
  const resetsAt = source.kind === "one" ? source.reading.resetsAt : undefined;
  const line =
    props.stale ??
    (maths.nextRefill && members.length > 1
      ? backText(maths.nextRefill.gain, maths.nextRefill.at, now)
      : resetsAt !== undefined
        ? resetText(resetsAt, now)
        : undefined);
  const unreported = props.unreported !== undefined || left === undefined;
  const thresholds = useThresholds();
  const level =
    unreported || props.stale || left === undefined
      ? undefined
      : left <= 0
        ? "out"
        : left < thresholds.low
          ? "low"
          : undefined;
  return (
    <div
      class="b-meter"
      data-part="window-meter"
      data-stale={props.stale ? "" : undefined}
      data-unreported={unreported ? "" : undefined}
      data-level={level}
      style={props.colour ? { "--b-colour": props.colour } : undefined}
    >
      <div class="b-meter-grid">
        <div class="b-meter-head">
          <span class="b-meter-label">{props.label}</span>
          {unreported ? (
            <span class="b-meter-unreported">{props.unreported ?? t("notRead")}</span>
          ) : (
            <span class="b-meter-big">
              <span class="b-meter-number">{left}%</span>
              <span class="b-meter-left">
                {members.length > 1
                  ? read === members.length
                    ? t("leftAcross", { count: read })
                    : t("leftAcrossOf", { count: read, total: members.length })
                  : t("left")}
              </span>
              {maths.pace === "ahead" && (
                <span class="b-meter-pace" title={t("aheadOfPaceWhy")}>
                  {t("aheadOfPace")}
                </span>
              )}
            </span>
          )}
          {!unreported && line && <span class="b-meter-line">{line}</span>}
        </div>
        {!unreported &&
          (source.kind === "one" ? (
            <Bar reading={source.reading} now={now} />
          ) : (
            <PooledBar label={props.label} members={source.members} now={now} />
          ))}
      </div>
    </div>
  );
}
