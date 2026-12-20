import type { Package } from "../api/packages";
import { StateChip, type Tone } from "../base";
import { Icon, type IconName } from "../icons";
import { ToolMark } from "../pages/tools";
import { hasMark, ProviderMark, seriesOf } from "../parts";
import { strings } from "../strings";
import {
  type Entry,
  isKind,
  type Kind,
  kindLabel,
  primaryKinds,
  type ShelfId,
  shelfLabel,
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
  provider: "plug",
  quota_reader: "gauge",
  strategy: "routing",
  virtual_model: "routing",
  rules: "shield",
  hook: "pulse",
  piece: "grid",
  listener: "bell",
  command: "terminal",
  theme: "appearance",
  client: "tools",
};

const SHELF_ICON: Record<ShelfId, IconName> = {
  services: "plug",
  routing: "routing",
  checks: "shield",
  cards: "grid",
  background: "bell",
  commands: "terminal",
  themes: "appearance",
  tools: "tools",
  other: "extensions",
};

export function ShelfHead(props: { id: ShelfId; count: number; headingId: string }) {
  return (
    <h3 class="ext-shelf-title" id={props.headingId} data-part="ext-shelf-title">
      <span class="ext-shelf-icon" aria-hidden="true">
        <Icon name={SHELF_ICON[props.id]} size={14} />
      </span>
      {shelfLabel(props.id)}
      <span class="ext-shelf-count">{props.count}</span>
    </h3>
  );
}

export function ExtMark(props: { entry: Pick<Entry, "id" | "kinds" | "title">; size?: "small" | "large" }) {
  const e = props.entry;
  const large = props.size === "large";
  if (e.kinds.includes("client")) {
    const id = e.id.slice(e.id.lastIndexOf("/") + 1).replace(/-setup$/, "");
    return (
      <ToolMark id={id === "grok" ? "grok-build" : id} name={e.title} size={large ? "large" : "medium"} />
    );
  }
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
      <Icon name={first ? KIND_ICON[first] : "extensions"} size={large ? 24 : 16} />
    </span>
  );
}

const TRUST_ICON: Record<Trust["tier"], IconName> = {
  bundled: "extensions",
  verified: "serving",
  unverified: "info",
  revoked: "alert",
};

export function TrustBadge(props: { trust: Trust }) {
  return (
    <span
      class="ext-trust"
      data-part="ext-trust"
      data-tier={props.trust.tier}
      title={trustAbout(props.trust)}
    >
      <Icon name={TRUST_ICON[props.trust.tier]} size={13} />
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
