import type { Package } from "../api/packages";
import { StateChip, type Tone } from "../base";
import { Icon, type IconName } from "../icons";
import { hasMark, ProviderMark } from "../parts";
import { strings } from "../strings";
import {
  type Entry,
  isKind,
  type Kind,
  kindLabel,
  primaryKinds,
  runsProgram,
  type Trust,
  trustAbout,
  trustLabel,
} from "./catalog";

const t = strings("extensions.look", {
  on: "On",
  onTrial: "On trial",
  off: "Turned off",
  starting: "Starting",
  crashed: "Stopped after a crash",
  quarantined: "Stopped: it kept crashing",
  failed: "Could not start",
  paused: "Paused in safe mode",
  draining: "Finishing requests",
  withdrawn: "Withdrawn",
  notInstalled: "Not installed",
});

const KIND_ICON: Record<Kind, IconName> = {
  provider: "accounts",
  quota_reader: "usage",
  strategy: "routing",
  virtual_model: "routing",
  rules: "key",
  hook: "pulse",
  piece: "usage",
  listener: "info",
  command: "log",
  theme: "appearance",
  client: "tools",
};

function seriesOf(id: string): number {
  let h = 0;
  for (const ch of id) h = (h * 31 + (ch.codePointAt(0) ?? 0)) >>> 0;
  return (h % 6) + 1;
}

export function ExtMark(props: { entry: Pick<Entry, "id" | "kinds">; size?: "small" | "large" }) {
  const e = props.entry;
  if (e.kinds.includes("provider") && hasMark(e.id)) return <ProviderMark extension={e.id} />;
  const first = e.kinds.find(isKind);
  return (
    <span
      class="ext-mark"
      data-part="ext-mark"
      data-series={seriesOf(e.id)}
      data-size={props.size}
      aria-hidden="true"
    >
      <Icon name={first ? KIND_ICON[first] : "extensions"} size={props.size === "large" ? 20 : 15} />
    </span>
  );
}

const TRUST_TONE: Record<Trust["tier"], string> = {
  bundled: "bundled",
  verified: "verified",
  unverified: "unverified",
  revoked: "revoked",
};

export function TrustBadge(props: { trust: Trust }) {
  return (
    <span
      class="ext-trust"
      data-part="ext-trust"
      data-tier={TRUST_TONE[props.trust.tier]}
      title={trustAbout(props.trust)}
    >
      <Icon
        name={props.trust.tier === "unverified" || props.trust.tier === "revoked" ? "info" : "check"}
        size={12}
      />
      {trustLabel(props.trust)}
    </span>
  );
}

export function KindChips(props: { kinds: readonly string[]; most?: number }) {
  const shown = primaryKinds(props.kinds, props.most);
  if (shown.length === 0) return null;
  return (
    <span class="ext-kinds">
      {shown.map((k) => (
        <span key={k} class="ext-kind" data-part="ext-kind">
          {kindLabel(k)}
        </span>
      ))}
    </span>
  );
}

export interface StateWord {
  word: string;
  tone: Tone;
}

export function stateOf(p: Package): StateWord {
  if (p.revoked) return { word: t("withdrawn"), tone: "bad" };
  switch (p.state) {
    case "disabled":
      return { word: t("off"), tone: "muted" };
    case "starting":
      return { word: t("starting"), tone: "warn" };
    case "crashed":
      return { word: t("crashed"), tone: "bad" };
    case "quarantined":
      return { word: t("quarantined"), tone: "bad" };
    case "failed":
      return { word: t("failed"), tone: "bad" };
    case "stopped":
      return { word: t("paused"), tone: "warn" };
    case "draining":
      return { word: t("draining"), tone: "warn" };
    default:
      return p.trial ? { word: t("onTrial"), tone: "info" } : { word: t("on"), tone: "good" };
  }
}

export const troubled = (p: Package): boolean => stateOf(p).tone === "bad";

export function PackageState(props: { pkg: Package }) {
  const s = stateOf(props.pkg);
  return <StateChip tone={s.tone}>{s.word}</StateChip>;
}

export const notInstalledWord = () => t("notInstalled");

export const hasProgram = (e: Pick<Entry, "kinds">): boolean => runsProgram(e.kinds);
