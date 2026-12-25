import type { Package } from "../api/packages";
import type { ExtensionStatus } from "../api/status";
import type { Tone } from "../base";
import { Icon, type IconName } from "../icons";
import { ToolMark } from "../pages/tools";
import { hasMark, ProviderMark, seriesOf } from "../parts";
import { strings } from "../strings";
import {
  type Entry,
  isKind,
  type Kind,
  type Purpose,
  purposeAbout,
  purposeLabel,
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
  running: "Running",
  ready: "Ready",
  readyWhy: "It starts by itself when it is needed.",
  noProgram: "It runs no program, so it uses no memory.",
  memory: "Memory its program uses now",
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

const PURPOSE_ICON: Record<Purpose, IconName> = {
  providers: "plug",
  quota: "gauge",
  choose: "routing",
  requests: "shield",
  jobs: "bell",
  look: "appearance",
  tools: "tools",
  other: "extensions",
};

export function PurposeHead(props: { purpose: Purpose; headingId: string }) {
  return (
    <header class="ext-purpose-head" data-part="ext-purpose-head">
      <span class="ext-purpose-icon" aria-hidden="true">
        <Icon name={PURPOSE_ICON[props.purpose]} size={14} />
      </span>
      <h2 id={props.headingId}>{purposeLabel(props.purpose)}</h2>
      <p>{purposeAbout(props.purpose)}</p>
    </header>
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

export interface Run extends StateWord {
  memory?: number;
  why?: string;
}

export function runOf(e: Entry, copy: ExtensionStatus | undefined): Run | undefined {
  const p = e.installed;
  if (!p) return undefined;
  const state = stateOf(p);
  if (state.tone !== "good" && state.tone !== "info") return state;
  if (!runsProgram(e.kinds)) return { ...state, why: t("noProgram") };
  if (!copy?.pid) return p.trial ? state : { word: t("ready"), tone: "muted", why: t("readyWhy") };
  return {
    word: p.trial ? state.word : t("running"),
    tone: state.tone,
    memory: copy.memory_bytes,
    why: t("memory"),
  };
}

export function memoryText(bytes: number): string {
  const mb = bytes / (1024 * 1024);
  if (mb >= 1024) return `${(mb / 1024).toFixed(1)} GB`;
  return `${mb < 1 ? "<1" : Math.round(mb)} MB`;
}

export const notInstalledWord = () => t("notInstalled");
