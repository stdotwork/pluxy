import type { Gate, Package, Registry, RegistryPackage, RegistryRelease, Source } from "../api/packages";
import { strings } from "../strings";

const t = strings("extensions.catalog", {
  "kind.provider": "Provider",
  "kind.quota_reader": "Quota reader",
  "kind.strategy": "Routing",
  "kind.virtual_model": "Model",
  "kind.rules": "Request filter",
  "kind.hook": "Request check",
  "kind.piece": "Cards",
  "kind.listener": "Background",
  "kind.command": "Command",
  "kind.theme": "Themes",
  "kind.client": "Coding-tool add-on",
  "purpose.providers": "Use a provider",
  "purpose.quota": "Watch quota and usage",
  "purpose.choose": "Choose accounts and models",
  "purpose.requests": "Check and change requests",
  "purpose.jobs": "Do things for you",
  "purpose.look": "Change how pluxy looks",
  "purpose.tools": "Set up coding tools",
  "purpose.other": "Other",
  "purposeAbout.providers": "Each one connects pluxy to a provider, so you can add accounts from it.",
  "purposeAbout.quota": "See what each account has left, how it changed, and when it runs low.",
  "purposeAbout.choose": "Decide which account goes first, or which model answers.",
  "purposeAbout.requests": "Work on every request before it leaves this computer.",
  "purposeAbout.jobs": "Work in the background, or add a command you can run.",
  "purposeAbout.look": "Themes you can pick in Appearance.",
  "purposeAbout.tools":
    "Tools installs one of these when you connect a coding tool, so you rarely need to do it here.",
  "purposeAbout.other": "pluxy can't tell what these do until they are installed.",
  "slot.home.card": "Overview",
  "slot.account.detail": "Account pages",
  "slot.account.glance": "Accounts",
  "slot.usage.chart": "Usage",
  "slot.request.detail": "Requests",
  "slot.routing.strategy": "Routing settings",
  "slot.settings.section": "Settings",
  "slot.tools.connection": "Tools",
  "slot.extension.detail": "Its details",
  "slot.palette": "Command palette",
  "slot.nav": "Sidebar",
  "slot.tray": "Tray menu",
  "place.order": "Order & fallbacks",
  "place.models": "Models",
  "place.appearance": "Appearance",
  "place.everyRequest": "Works on every request",
  "place.palette": "Run it from the command palette",
  "place.background": "Works in the background",
  "tier.bundled": "Comes with pluxy",
  "tier.verified": "Verified",
  "tier.verifiedBy": "Verified by {signer}",
  "tier.unverified": "Unverified",
  "tier.revoked": "Withdrawn",
  "about.bundled": "Made by pluxy and shipped with this copy of pluxy, so it is as trusted as pluxy itself.",
  "about.verified": "The key {signer}, which this pluxy trusts, vouches for it.",
  "about.verifiedOfficial": "pluxy's own key vouches for it.",
  "about.unverified": "No one pluxy trusts has checked this {noun}.",
  "about.unverifiedSignedBy":
    "Its list is signed by {signer}, a key pluxy trusts, but {signer} does not vouch for this {noun}.",
  "about.unverifiedKey": "Its list is signed by a key pluxy does not trust ({key}).",
  "about.revoked": "Its publisher withdrew it: {reason}",
  "can.program": "Runs as its own program on this computer, with your permissions.",
  "can.programUnverified":
    "Runs as a program on this computer, as you. It could read your files, including pluxy's keys and every account's sign-in.",
  "can.provider":
    "Connects pluxy to a provider. It gets its own accounts' sign-ins and the requests sent to them.",
  "can.quota_reader": "Reads quota for its own accounts. It gets those accounts' sign-ins.",
  "can.strategy":
    "Chooses which of your accounts goes first. It sees your accounts' plans and quota, not your prompts.",
  "can.virtual_model": "Adds a model that reads your prompts to choose which model answers them.",
  "can.virtualModelBlind": "Adds a model that chooses which model answers, without reading your prompts.",
  "can.rules": "Changes the text of your requests before they leave this computer.",
  "can.hook": "Reads your requests before they are sent, and can change or stop them.",
  "can.listener": "Hears what happens in pluxy, such as requests finishing and accounts changing.",
  "can.command": "Adds commands you can run from the command palette or the terminal.",
  "can.piece": "Adds cards to pluxy's pages.",
  "can.theme": "Adds themes. It runs nothing.",
  "can.client": "Sets up a coding tool on this computer.",
  "can.accounts.read": "Sees your accounts' names and e-mail addresses.",
  "can.quota.read": "Sees how much quota each account has left.",
  "can.usage.read": "Sees your usage: which models and accounts your requests used.",
  "can.notify": "Can show you notifications.",
  "can.generate": "Can send its own requests through your accounts, which uses their quota.",
  "can.routing.write": "Can change how pluxy routes, such as clearing an account's cooldown.",
  "can.config.read": "Its page can read its own settings.",
  "can.config.write": "Its page can change its own settings.",
  "can.other": "Asks to {permission}.",
  "can.unknown":
    "pluxy can't see what it adds until it is downloaded. Treat it like any program you download.",
  "source.registry": "the {name} list",
  "source.bundled": "the list that comes with pluxy",
  "source.url": "the list at {url}",
  "source.github": "GitHub {repo}",
  "source.git": "{url}",
  "source.folder": "the folder {path}",
  "source.file": "a package file",
});

export type Kind =
  | "provider"
  | "quota_reader"
  | "strategy"
  | "virtual_model"
  | "rules"
  | "hook"
  | "piece"
  | "listener"
  | "command"
  | "theme"
  | "client";

const KINDS: readonly Kind[] = [
  "provider",
  "quota_reader",
  "strategy",
  "virtual_model",
  "rules",
  "hook",
  "piece",
  "listener",
  "command",
  "theme",
  "client",
];

export const isKind = (k: string): k is Kind => (KINDS as readonly string[]).includes(k);

export const PURPOSES = [
  "providers",
  "quota",
  "choose",
  "requests",
  "jobs",
  "look",
  "tools",
  "other",
] as const;
export type Purpose = (typeof PURPOSES)[number];

export const purposeLabel = (p: Purpose): string => t(`purpose.${p}`);
export const purposeAbout = (p: Purpose): string => t(`purposeAbout.${p}`);

const RUNS_NOTHING: readonly string[] = ["theme", "rules"];

export const kindLabel = (k: string): string => (isKind(k) ? t(`kind.${k}`) : k.replace(/[_-]+/g, " "));

export function slotLabel(slot: string): string {
  const key = `slot.${slot}`;
  return isSlotKey(key) ? t(key) : slot;
}

const SLOT_KEYS = [
  "slot.home.card",
  "slot.account.detail",
  "slot.account.glance",
  "slot.usage.chart",
  "slot.request.detail",
  "slot.routing.strategy",
  "slot.settings.section",
  "slot.tools.connection",
  "slot.extension.detail",
  "slot.palette",
  "slot.nav",
  "slot.tray",
] as const;
type SlotKey = (typeof SLOT_KEYS)[number];
const isSlotKey = (k: string): k is SlotKey => (SLOT_KEYS as readonly string[]).includes(k);

export type Trust =
  | { tier: "bundled" }
  | { tier: "verified"; signer?: string; official?: boolean }
  | { tier: "unverified"; signedBy?: string; keyId?: string }
  | { tier: "revoked"; reason: string };

export interface Release {
  version: string;
  runsHere: boolean;
  whyNot?: string;
  revoked?: string;
}

export interface Offer {
  registry: string;
  bundled: boolean;
  releases: Release[];
  newest?: Release;
}

export interface Entry {
  id: string;
  title: string;
  summary: string;
  publisher: string;
  kinds: string[];
  slots: string[];
  permissions: string[];
  categories: string[];
  trust: Trust;
  readsPrompt?: boolean;
  installed?: Package;
  offer?: Offer;
}

export function publisherOf(id: string): string {
  const at = id.indexOf("/");
  return at > 0 ? id.slice(0, at) : id;
}

export function titleOf(id: string, title?: string): string {
  if (title?.trim()) return title.trim();
  const own = id
    .slice(id.lastIndexOf("/") + 1)
    .replace(/[-_]+/g, " ")
    .trim();
  return own ? own.charAt(0).toUpperCase() + own.slice(1) : id;
}

const kindsOf = (p: Pick<RegistryPackage, "kind" | "kinds">): string[] =>
  p.kinds && p.kinds.length > 0 ? [...p.kinds] : p.kind ? [p.kind] : [];

function releaseOf(r: RegistryRelease): Release {
  const runsHere = r.runs_here ?? !r.revoked;
  return { version: r.version, runsHere, whyNot: r.why_not, revoked: r.revoked };
}

const TRUST_RANK: Record<Trust["tier"], number> = { bundled: 0, verified: 1, unverified: 2, revoked: 3 };

function registryTrust(reg: Registry, p: RegistryPackage): Trust {
  if (p.tier === "bundled") return { tier: "bundled" };
  if (p.tier === "verified") return { tier: "verified", signer: p.signer, official: reg.official };
  if (reg.signer) return { tier: "unverified", signedBy: reg.signer };
  if (reg.key_id) return { tier: "unverified", keyId: reg.key_id };
  return { tier: "unverified" };
}

export function installedTrust(p: Package): Trust {
  if (p.revoked) return { tier: "revoked", reason: p.revoked };
  if (p.tier === "bundled") return { tier: "bundled" };
  if (p.tier === "verified") return { tier: "verified", signer: p.signer };
  return { tier: "unverified" };
}

export function gateTrust(g: Gate): Trust {
  if (g.signed_by) return { tier: "unverified", signedBy: g.signed_by };
  if (g.key_id) return { tier: "unverified", keyId: g.key_id };
  return { tier: "unverified" };
}

function offerOf(reg: Registry, p: RegistryPackage): Offer {
  const releases = p.releases.map(releaseOf);
  return {
    registry: reg.name,
    bundled: reg.bundled === true,
    releases,
    newest: releases.find((r) => r.runsHere),
  };
}

function betterOffer(entry: Entry, current: Entry): boolean {
  const runs = entry.offer?.newest !== undefined;
  const currentRuns = current.offer?.newest !== undefined;
  if (runs !== currentRuns) return runs;
  return TRUST_RANK[entry.trust.tier] < TRUST_RANK[current.trust.tier];
}

export function catalog(registries: readonly Registry[], installed: readonly Package[]): Entry[] {
  const byId = new Map<string, Entry>();
  for (const reg of registries) {
    for (const p of reg.packages ?? []) {
      const entry: Entry = {
        id: p.id,
        title: titleOf(p.id, p.title),
        summary: p.summary ?? "",
        publisher: publisherOf(p.id),
        kinds: kindsOf(p),
        slots: [...(p.slots ?? [])],
        permissions: [...(p.permissions ?? [])],
        categories: [...(p.categories ?? [])],
        trust: registryTrust(reg, p),
        readsPrompt: p.reads_prompt === true,
        offer: offerOf(reg, p),
      };
      const had = byId.get(p.id);
      if (!had || betterOffer(entry, had)) byId.set(p.id, entry);
    }
  }
  for (const p of installed) {
    const listed = byId.get(p.id);
    const own = registries.find((r) => r.name === p.registry && r.packages?.some((x) => x.id === p.id));
    const ownPackage = own?.packages?.find((x) => x.id === p.id);
    const offer = own && ownPackage ? offerOf(own, ownPackage) : listed?.offer;
    byId.set(p.id, {
      id: p.id,
      title: titleOf(p.id, p.title ?? listed?.title),
      summary: p.summary ?? listed?.summary ?? "",
      publisher: publisherOf(p.id),
      kinds: p.kinds && p.kinds.length > 0 ? [...p.kinds] : (listed?.kinds ?? []),
      slots: listed?.slots ?? [],
      permissions: p.permissions?.length ? [...p.permissions] : (listed?.permissions ?? []),
      categories: listed?.categories ?? [],
      trust: installedTrust(p),
      readsPrompt: p.reads_prompt,
      installed: p,
      offer,
    });
  }
  return [...byId.values()];
}

export function trustLabel(trust: Trust): string {
  switch (trust.tier) {
    case "bundled":
      return t("tier.bundled");
    case "verified":
      return trust.signer && !trust.official
        ? t("tier.verifiedBy", { signer: trust.signer })
        : t("tier.verified");
    case "unverified":
      return t("tier.unverified");
    case "revoked":
      return t("tier.revoked");
    default: {
      const _exhaustive: never = trust;
      return _exhaustive;
    }
  }
}

export type TrustNoun = "extension" | "add-on";

export function trustAbout(trust: Trust, noun: TrustNoun = "extension"): string {
  switch (trust.tier) {
    case "bundled":
      return t("about.bundled");
    case "verified":
      return trust.signer && !trust.official
        ? t("about.verified", { signer: trust.signer })
        : t("about.verifiedOfficial");
    case "unverified":
      if (trust.signedBy)
        return `${t("about.unverified", { noun })} ${t("about.unverifiedSignedBy", { signer: trust.signedBy, noun })}`;
      if (trust.keyId)
        return `${t("about.unverified", { noun })} ${t("about.unverifiedKey", { key: trust.keyId })}`;
      return t("about.unverified", { noun });
    case "revoked":
      return t("about.revoked", { reason: trust.reason });
    default: {
      const _exhaustive: never = trust;
      return _exhaustive;
    }
  }
}

export const runsProgram = (kinds: readonly string[]): boolean =>
  kinds.length === 0 || kinds.some((k) => !RUNS_NOTHING.includes(k));

const PERMISSIONS = [
  "accounts.read",
  "quota.read",
  "usage.read",
  "notify",
  "generate",
  "routing.write",
  "config.read",
  "config.write",
] as const;
type Permission = (typeof PERMISSIONS)[number];
const isPermission = (p: string): p is Permission => (PERMISSIONS as readonly string[]).includes(p);

export interface CanInput {
  kinds: readonly string[];
  permissions: readonly string[];
  trust: Trust;
  readsPrompt?: boolean;
  known: boolean;
}

function permissionWords(permissions: readonly string[]): string[] {
  return permissions.map((p) => (isPermission(p) ? t(`can.${p}`) : t("can.other", { permission: p })));
}

export function canDo(input: CanInput): string[] {
  const reads = input.readsPrompt === true ? [t("can.virtual_model")] : [];
  if (!input.known)
    return [
      ...new Set([
        t("can.unknown"),
        t("can.programUnverified"),
        ...reads,
        ...permissionWords(input.permissions),
      ]),
    ];
  const out: string[] = [];
  const unverified = input.trust.tier === "unverified" || input.trust.tier === "revoked";
  if (runsProgram(input.kinds)) out.push(unverified ? t("can.programUnverified") : t("can.program"));
  for (const k of KINDS) {
    if (!input.kinds.includes(k)) continue;
    if (k === "virtual_model")
      out.push(input.readsPrompt === false ? t("can.virtualModelBlind") : t("can.virtual_model"));
    else out.push(t(`can.${k}`));
  }
  out.push(...reads, ...permissionWords(input.permissions));
  return [...new Set(out)];
}

export function entryCan(e: Entry): string[] {
  return canDo({
    kinds: e.kinds,
    permissions: e.permissions,
    trust: e.trust,
    readsPrompt: e.readsPrompt,
    known: e.kinds.length > 0 || e.installed !== undefined,
  });
}

export function gateCan(g: Gate): string[] {
  const kinds = g.kinds ?? [];
  return canDo({
    kinds,
    permissions: g.permissions ?? [],
    trust: gateTrust(g),
    readsPrompt: g.reads_prompt === true,
    known: kinds.length > 0,
  });
}

const BUNDLED_REGISTRY = "bundled";

export function sourceText(s: Source | undefined): string {
  if (!s) return "";
  switch (s.kind) {
    case "registry":
      return s.registry === BUNDLED_REGISTRY
        ? t("source.bundled")
        : t("source.registry", { name: s.registry ?? "" });
    case "url":
      return t("source.url", { url: s.url ?? "" });
    case "github":
      return t("source.github", { repo: s.tag ? `${s.repo ?? ""}@${s.tag}` : (s.repo ?? "") });
    case "git":
      return t("source.git", { url: s.ref ? `${s.url ?? ""}#${s.ref}` : (s.url ?? "") });
    case "folder":
      return t("source.folder", { path: s.path ?? "" });
    case "file":
      return t("source.file");
    default:
      return s.kind;
  }
}

export function nameOfSource(s: Source): string {
  const tail = (path: string) =>
    path
      .replace(/[\\/]+$/, "")
      .split(/[\\/]/)
      .pop()
      ?.replace(/\.git$/, "") ?? "";
  switch (s.kind) {
    case "github":
      return tail(s.repo ?? "");
    case "git":
      return tail(s.url ?? "");
    case "folder":
      return tail(s.path ?? "");
    default:
      return "";
  }
}

const QUOTA_ONLY: ReadonlySet<string> = new Set(["pluxy/ollama-quota", "pluxy/zai-quota"]);

const watchesQuota = (e: Entry) =>
  e.permissions.some((p) => p === "quota.read" || p === "usage.read") ||
  e.categories.includes("quota") ||
  e.slots.some((s) => s.startsWith("account.") || s === "usage.chart");

export function purposeOf(e: Entry): Purpose {
  const has = (k: Kind) => e.kinds.includes(k);
  if (has("client")) return "tools";
  if (has("provider")) return QUOTA_ONLY.has(e.id) ? "quota" : "providers";
  if (has("strategy") || has("virtual_model")) return "choose";
  if (e.permissions.includes("generate")) return "jobs";
  if (has("rules") || has("hook")) return "requests";
  if (has("quota_reader") || watchesQuota(e)) return "quota";
  if (has("listener") || has("command")) return "jobs";
  if (has("theme")) return "look";
  return "other";
}

export interface Filter {
  query: string;
  slot?: string;
  purpose?: Purpose;
}

const searchText = (s: string) => s.normalize("NFC").toLowerCase();

export function matches(e: Entry, f: Filter): boolean {
  if (f.purpose && purposeOf(e) !== f.purpose) return false;
  if (f.slot && !e.slots.includes(f.slot)) return false;
  const want = searchText(f.query).split(/\s+/).filter(Boolean);
  if (want.length === 0) return true;
  const hay = searchText(
    [
      e.title,
      e.summary,
      e.publisher,
      e.id,
      purposeLabel(purposeOf(e)),
      ...e.kinds.map(kindLabel),
      ...e.categories,
    ].join(" "),
  );
  return want.every((w) => hay.includes(w));
}

const byTitle = (a: Entry, b: Entry) => a.title.localeCompare(b.title) || a.id.localeCompare(b.id);
const byTrustThenTitle = (a: Entry, b: Entry) =>
  TRUST_RANK[a.trust.tier] - TRUST_RANK[b.trust.tier] || byTitle(a, b);

export const updatesOf = (entries: readonly Entry[]): Entry[] =>
  entries.filter((e) => e.installed?.update && !e.installed.home && !e.installed.pinned).sort(byTitle);

export interface PurposeGroup {
  purpose: Purpose;
  installed: Entry[];
  available: Entry[];
}

export function purposeGroups(entries: readonly Entry[]): PurposeGroup[] {
  return PURPOSES.flatMap((purpose) => {
    const own = entries.filter((e) => purposeOf(e) === purpose);
    if (own.length === 0) return [];
    return [
      {
        purpose,
        installed: own.filter((e) => e.installed).sort(byTitle),
        available: own.filter((e) => !e.installed).sort(byTrustThenTitle),
      },
    ];
  });
}

export interface Shown {
  how: "on" | "pick" | "works";
  label: string;
  href?: string;
}

const SLOT_PLACE: Partial<Record<SlotKey, { label: SlotKey | "place.order"; href?: string }>> = {
  "slot.home.card": { label: "slot.home.card", href: "#/" },
  "slot.account.detail": { label: "slot.account.glance", href: "#/accounts" },
  "slot.account.glance": { label: "slot.account.glance", href: "#/accounts" },
  "slot.usage.chart": { label: "slot.usage.chart", href: "#/usage" },
  "slot.request.detail": { label: "slot.request.detail", href: "#/requests" },
  "slot.routing.strategy": { label: "place.order", href: "#/routing" },
  "slot.settings.section": { label: "slot.settings.section", href: "#/settings" },
  "slot.tools.connection": { label: "slot.tools.connection", href: "#/tools" },
  "slot.palette": { label: "slot.palette" },
  "slot.nav": { label: "slot.nav" },
  "slot.tray": { label: "slot.tray" },
};

export function shownOn(e: Entry): Shown[] {
  const has = (k: Kind) => e.kinds.includes(k);
  const out: Shown[] = [];
  const add = (how: Shown["how"], label: string, href?: string) => {
    if (!out.some((s) => s.label === label)) out.push({ how, label, href });
  };
  if (has("rules") || has("hook")) add("works", t("place.everyRequest"), "#/requests");
  if (has("strategy")) add("pick", t("place.order"), "#/routing");
  if (has("virtual_model")) add("pick", t("place.models"), "#/models");
  if (has("theme")) add("pick", t("place.appearance"), "#/settings/themes");
  if (has("client")) add("pick", t("slot.tools.connection"), "#/tools");
  if (has("command")) add("works", t("place.palette"));
  for (const slot of e.slots) {
    const key = `slot.${slot}`;
    const place = isSlotKey(key) ? SLOT_PLACE[key] : undefined;
    if (place) add("on", t(place.label), place.href);
  }
  if (has("quota_reader")) add("on", t("slot.account.glance"), "#/accounts");
  if (has("listener") && out.length === 0) add("works", t("place.background"));
  return out;
}
