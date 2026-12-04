import type { ComponentChildren } from "preact";
import { type PlanPrice, planLook, type TierStep } from "./tiers";

export type Tone = "good" | "warn" | "bad" | "info" | "muted";

export function Pill(props: { hue?: string; children: ComponentChildren }) {
  return (
    <span
      class="b-pill"
      data-part="pill"
      data-hue={props.hue ? "" : undefined}
      style={props.hue ? { "--b-label": props.hue } : undefined}
    >
      {props.children}
    </span>
  );
}

export function PlanPill(props: { name: string; step?: TierStep; about?: string }) {
  const { about } = props;
  return (
    <span class="b-pill b-plan" data-part="plan-pill" data-tier={props.step} title={about}>
      {about ? (
        <>
          <span aria-hidden="true">{props.name}</span>
          <span class="sr-only">{about}</span>
        </>
      ) : (
        props.name
      )}
    </span>
  );
}

export function ProviderPlanPill(props: {
  provider: string;
  plan: string;
  price?: PlanPrice;
  tier?: string;
}) {
  const look = planLook(props);
  return <PlanPill name={look.name} step={look.step} about={look.about} />;
}

export function StateChip(props: { tone: Tone; children: string }) {
  return (
    <span class="b-chip" data-part="state-chip" data-tone={props.tone}>
      <span class="b-chip-dot" aria-hidden="true" />
      {props.children}
    </span>
  );
}
