import type { Gate, Package, Registry, RegistryPackage, RegistryRelease, Source } from "../api/packages";
import { strings } from "../strings";

const t = strings("extensions.catalog", {
  "kind.provider": "AI service",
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
  "group.services": "AI services",
  "group.routing": "Routing",
  "group.checks": "Request checks",
  "group.cards": "Cards",
  "group.background": "Background",
  "group.commands": "Commands",
  "group.themes": "Themes",
  "group.tools": "Coding tools",
  "group.other": "Other",
  "slot.home.card": "Home",
  "slot.account.detail": "Account pages",
  "slot.account.glance": "Accounts",
  "slot.usage.chart": "Usage",
  "slot.request.detail": "Requests",
  "slot.routing.strategy": "Routing settings",
  "slot.settings.section": "Settings",
  "slot.tools.connection": "Tools",
  "slot.extension.detail": "Its own page",
  "slot.palette": "Command palette",
  "slot.nav": "Sidebar",
  "slot.tray": "Tray menu",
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
    "Connects pluxy to an AI service. It gets its own accounts' sign-ins and the requests sent to them.",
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

export const KIND_GROUPS = [
  "services",
  "routing",
  "checks",
  "cards",
  "background",
  "commands",
  "themes",
  "tools",
] as const;
export type KindGroup = (typeof KIND_GROUPS)[number];

export const isKindGroup = (g: string): g is KindGroup => (KIND_GROUPS as readonly string[]).includes(g);

const GROUP_OF: Record<Kind, KindGroup> = {
  provider: "services",
  quota_reader: "services",
  strategy: "routing",
  virtual_model: "routing",
  rules: "checks",
  hook: "checks",
  piece: "cards",
  listener: "background",
  command: "commands",
  theme: "themes",
  client: "tools",
};

const RUNS_NOTHING: readonly string[] = ["theme", "rules"];

export const kindLabel = (k: string): string => (isKind(k) ? t(`kind.${k}`) : k.replace(/[_-]+/g, " "));
export const groupLabel = (g: KindGroup): string => t(`group.${g}`);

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
      const better =
        !had ||
        (had.offer?.newest === undefined && entry.offer?.newest !== undefined) ||
        TRUST_RANK[entry.trust.tier] < TRUST_RANK[had.trust.tier];
      if (better) byId.set(p.id, entry);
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

export const groupsOf = (kinds: readonly string[]): KindGroup[] => [
  ...new Set(kinds.filter(isKind).map((k) => GROUP_OF[k])),
];

export interface Filter {
  query: string;
  group?: KindGroup;
  slot?: string;
}

const searchText = (s: string) => s.normalize("NFC").toLowerCase();

export function matches(e: Entry, f: Filter): boolean {
  if (f.group && !groupsOf(e.kinds).includes(f.group)) return false;
  if (f.slot && !e.slots.includes(f.slot)) return false;
  const want = searchText(f.query).split(/\s+/).filter(Boolean);
  if (want.length === 0) return true;
  const hay = searchText(
    [e.title, e.summary, e.publisher, e.id, ...e.kinds.map(kindLabel), ...e.categories].join(" "),
  );
  return want.every((w) => hay.includes(w));
}

export interface Sections {
  updates: Entry[];
  installed: Entry[];
  available: Entry[];
}

const byTitle = (a: Entry, b: Entry) => a.title.localeCompare(b.title) || a.id.localeCompare(b.id);
const byTrustThenTitle = (a: Entry, b: Entry) =>
  TRUST_RANK[a.trust.tier] - TRUST_RANK[b.trust.tier] || byTitle(a, b);

export function sections(entries: readonly Entry[]): Sections {
  const installed = entries.filter((e) => e.installed);
  return {
    updates: installed.filter((e) => e.installed?.update && !e.installed.home).sort(byTitle),
    installed: installed.sort(byTitle),
    available: entries.filter((e) => !e.installed).sort(byTrustThenTitle),
  };
}

export type ShelfId = KindGroup | "other";

export interface Shelf {
  id: ShelfId;
  entries: Entry[];
}

export const shelfLabel = (id: ShelfId): string => (id === "other" ? t("group.other") : groupLabel(id));

export function shelves(entries: readonly Entry[]): Shelf[] {
  const byShelf = new Map<ShelfId, Entry[]>();
  for (const e of entries) {
    const id: ShelfId = groupsOf(e.kinds)[0] ?? "other";
    byShelf.set(id, [...(byShelf.get(id) ?? []), e]);
  }
  const order: ShelfId[] = [...KIND_GROUPS, "other"];
  return order.flatMap((id) => {
    const found = byShelf.get(id);
    return found ? [{ id, entries: found }] : [];
  });
}

export function presentGroups(entries: readonly Entry[]): KindGroup[] {
  const seen = new Set(entries.flatMap((e) => groupsOf(e.kinds)));
  return KIND_GROUPS.filter((g) => seen.has(g));
}

export function presentSlots(entries: readonly Entry[]): string[] {
  return [...new Set(entries.flatMap((e) => e.slots))].sort((a, b) =>
    slotLabel(a).localeCompare(slotLabel(b)),
  );
}

export function primaryKinds(kinds: readonly string[], most = 2): string[] {
  const known = KINDS.filter((k) => kinds.includes(k));
  const other = kinds.filter((k) => !isKind(k));
  return [...known, ...other].slice(0, most);
}
