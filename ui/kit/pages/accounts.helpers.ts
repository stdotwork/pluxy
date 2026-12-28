import type { Account, Chain, Package } from "../api";
import type { PlanLook } from "../base/tiers";
import { providerName, rowWindows } from "../parts/account";
import type { LineWindow, Turn, WindowsState } from "../parts/accountLine";
import { type QuotaMiss, quotaMiss, type Windows } from "../parts/hooks";
import { quotaPace } from "../parts/pace";
import { type AccountStatus, accountStatus } from "../parts/status";
import { strings } from "../strings";
import type { TagChange } from "./accountTags";
import { type Access, glanceOf, type ProviderGlance, providersOf } from "./home.helpers";
import { groupTiers, servingKind } from "./routing.helpers";
import { nextOf, placesOf, type Turns } from "./turns";

const t = strings("accounts.words", {
  signInWith: "a sign-in with {provider}",
  apiKey: "an API key",
  inSettingsFile: "{kind}, set in pluxy's settings file",
  fromHome: "{kind}, from your home",
  first: "First among {provider} accounts",
  backup: "Backup {count}",
  tooLong: "Use at most 64 characters.",
  needYou: "Needs you",
  serving: "Ready",
  waiting: "Waiting",
  notChecked: "Not checked",
  aside: "Kept aside",
  quotaOnly: "Quota only",
  turnedOff: "Turned off",
});

export const NAME_MAX = 64;

export function nameProblem(name: string): string | undefined {
  return [...name.trim()].length > NAME_MAX ? t("tooLong") : undefined;
}

export type BatchAction = "turnOn" | "turnOff" | "clearCooldown" | "remove" | TagChange;

export function batchTargets(selected: Account[], action: BatchAction): Account[] {
  if (action !== "remove") return selected;
  return selected.filter((a) => a.source === "login");
}

export function orderWord(a: Account, all: Account[]): string {
  const provider = providerName(a.extension);
  const tiers = groupTiers(all.filter((x) => x.extension === a.extension));
  const at = tiers.findIndex((tier) => tier.accounts.some((x) => x.id === a.id));
  return at <= 0 ? t("first", { provider }) : t("backup", { count: at });
}

export function signsInWith(a: Account): string {
  const kind =
    a.kind === "oauth"
      ? t("signInWith", { provider: providerName(a.extension) })
      : a.kind === "api_key"
        ? t("apiKey")
        : (a.kind ?? "");
  if (a.source === "config") return t("inSettingsFile", { kind });
  if (a.source === "home") return t("fromHome", { kind });
  return kind;
}

export interface Line {
  account: Account;
  name: string;
  status: AccountStatus;
  plan?: PlanLook;
  windows: LineWindow[];
  windowsState: WindowsState;
  miss?: QuotaMiss;
  quotaAt?: number;
  turn?: Turn;
}

export type PoolKey = "main" | "aside" | "quota";

export interface PoolGroup {
  key: PoolKey;
  access: Access;
  lines: Line[];
}

export interface Section {
  extension: string;
  name: string;
  servingKind?: string | null;
  glance: ProviderGlance;
  model?: string;
  groups: PoolGroup[];
}

export interface SectionInput {
  accounts: Account[];
  windows: ReadonlyMap<string, Windows>;
  running?: ReadonlySet<string>;
  statusFailed: boolean;
  safeMode?: boolean;
  chains?: readonly Chain[];
  packages?: readonly Pick<Package, "id" | "enabled" | "kinds">[];
  now: number;
  mask: (name: string, a: Account) => string;
  turns?: ReadonlyMap<string, Turns>;
  inUse?: (a: Account) => boolean;
}

const STANDING: Record<AccountStatus["group"], number> = {
  serving: 0,
  aside: 0,
  unchecked: 0,
  waiting: 1,
  needs: 2,
  off: 3,
};

const byTurn = (places: ReadonlyMap<string, number>) => {
  const last = Number.MAX_SAFE_INTEGER;
  const place = (l: Line) => (l.status.group === "serving" ? (places.get(l.account.id) ?? last) : last);
  const until = (l: Line) => (l.status.group === "waiting" ? (l.status.until ?? last) : last);
  return (x: Line, y: Line) =>
    STANDING[x.status.group] - STANDING[y.status.group] ||
    place(x) - place(y) ||
    until(x) - until(y) ||
    (y.account.priority ?? 0) - (x.account.priority ?? 0);
};

function windowsState(w: Windows | undefined): WindowsState {
  if (!w || w.state === "reading") return "reading";
  return w.state;
}

const RANK: Record<PoolKey, number> = { main: 0, aside: 1, quota: 2 };

export function sectionsOf(input: SectionInput): Section[] {
  const { now } = input;
  const providers = providersOf({
    accounts: input.accounts,
    windows: input.windows,
    running: input.running,
    now,
    statusFailed: input.statusFailed,
    mask: input.mask,
  });
  return providers.map((p) => {
    const list = input.accounts.filter((a) => (a.extension ?? "") === p.extension);
    const kind = servingKind(list);
    const glance = glanceOf(p);
    const turns = input.turns?.get(p.extension);
    const using = new Set(list.filter((a) => input.inUse?.(a)).map((a) => a.id));
    const next = nextOf(turns, (id) => using.has(id));
    const turnOf = (a: Account, status: AccountStatus): Turn | undefined => {
      if (glance.counted <= 1 || (status.kind !== "serving" && status.kind !== "kept_aside"))
        return undefined;
      if (using.has(a.id)) return "now";
      return next === a.id && status.kind === "serving" ? "next" : undefined;
    };
    const order = byTurn(placesOf(turns));
    const groups = p.pools
      .map((pool): PoolGroup => {
        const lines = pool.members.map((m): Line => {
          const limits = m.windows?.state === "read" ? m.windows.limits : undefined;
          const status = accountStatus(
            m.account,
            {
              now,
              running: input.running,
              unchecked: input.statusFailed,
              safeMode: input.safeMode,
              servingKind: kind,
              chains: input.chains,
              packages: input.packages,
            },
            limits,
          );
          const turn = turnOf(m.account, status);
          const shown = limits && !m.windows?.missed ? rowWindows(limits) : [];
          return {
            account: m.account,
            name: m.name,
            status,
            plan: m.plan,
            windows: pool.windows.map((w) => {
              const member = w.members.find((x) => x.id === m.account.id);
              const limit = shown.find((l) => l.window_seconds === w.seconds);
              const pace =
                limit && member?.usedPercent !== undefined ? quotaPace(m.account, limit, now) : undefined;
              return {
                seconds: w.seconds,
                label: w.label,
                member,
                warning: pace?.short ? pace.estimate : undefined,
              };
            }),
            windowsState: windowsState(m.windows),
            miss: quotaMiss(m.windows),
            quotaAt: limits ? m.windows?.fetchedAt : undefined,
            ...(turn && { turn }),
          };
        });
        return {
          key: pool.quotaOnly ? "quota" : pool.serves ? "main" : "aside",
          access: pool.access,
          lines: lines.sort(order),
        };
      })
      .sort((x, y) => RANK[x.key] - RANK[y.key]);
    return {
      extension: p.extension,
      name: p.name,
      servingKind: kind,
      glance,
      model: turns?.model,
      groups,
    };
  });
}

export const SHOWS = ["needs", "serving", "waiting", "unchecked", "aside", "quota", "off"] as const;

export type Show = (typeof SHOWS)[number];

export const isShow = (value: unknown): value is Show => (SHOWS as readonly unknown[]).includes(value);

export function showOf(line: Line): Show {
  const { group, kind } = line.status;
  if (group !== "aside") return group;
  return kind === "quota_only" ? "quota" : "aside";
}

export interface Fact {
  text: string;
  count: number;
  show: Show;
}

export function factsLine(input: {
  lines: readonly Line[];
  showing?: Show;
  available?: readonly Line[];
}): Fact[] {
  const n: Record<Show, number> = {
    needs: 0,
    serving: 0,
    waiting: 0,
    unchecked: 0,
    aside: 0,
    quota: 0,
    off: 0,
  };
  for (const l of input.lines) n[showOf(l)]++;
  const words: Record<Show, string> = {
    needs: t("needYou"),
    serving: t("serving"),
    waiting: t("waiting"),
    unchecked: t("notChecked"),
    aside: t("aside"),
    quota: t("quotaOnly"),
    off: t("turnedOff"),
  };
  const kinds = new Set((input.available ?? input.lines).map(showOf));
  return SHOWS.filter((show) => kinds.has(show) || show === input.showing).map((show) => ({
    text: words[show],
    count: n[show],
    show,
  }));
}

export const SORTS = ["order", "name", "needs", "oldest", "least"] as const;

export type Sort = (typeof SORTS)[number];

export const isSort = (value: unknown): value is Sort => (SORTS as readonly unknown[]).includes(value);

const NEED_RANK: Record<Show, number> = {
  needs: 0,
  waiting: 1,
  unchecked: 2,
  serving: 3,
  aside: 4,
  quota: 5,
  off: 6,
};

const byName = (x: Line, y: Line) => x.name.localeCompare(y.name) || x.account.id.localeCompare(y.account.id);

const byNeed = (line: Line) => NEED_RANK[showOf(line)];
const byAge = (line: Line) => (line.miss ? 0 : (line.quotaAt ?? Number.MAX_SAFE_INTEGER));

const byQuota = (line: Line) =>
  Math.min(
    ...line.windows.map(({ member }) =>
      member?.usedPercent === undefined ? Infinity : 100 - member.usedPercent,
    ),
  );

export function arrange(
  sections: readonly Section[],
  pick: { query: string; tag?: string; hideTags?: boolean; show?: Show; sort: Sort },
): Section[] {
  const matches = accountSearch(pick.query, pick.hideTags);
  const kept = (l: Line) =>
    (!pick.tag || l.account.tags?.includes(pick.tag)) &&
    (pick.show === undefined || showOf(l) === pick.show) &&
    matches(l);
  const rank = { order: undefined, name: undefined, needs: byNeed, oldest: byAge, least: byQuota }[pick.sort];
  const order = rank ? (x: Line, y: Line) => rank(x) - rank(y) : pick.sort === "name" ? byName : undefined;
  const shown = sections
    .map((s) => ({
      ...s,
      groups: s.groups
        .map((g) => {
          const lines = g.lines.filter(kept);
          return { ...g, lines: order ? lines.sort(order) : lines };
        })
        .filter((g) => g.lines.length > 0),
    }))
    .filter((s) => s.groups.length > 0);
  if (rank) {
    const groupRank = (g: PoolGroup) => Math.min(...g.lines.map(rank));
    for (const s of shown) s.groups.sort((x, y) => groupRank(x) - groupRank(y));
    const first = (s: Section) => Math.min(...s.groups.map(groupRank));
    return shown.sort((x, y) => first(x) - first(y));
  }
  if (pick.sort === "name") return shown;
  const needy = (s: Section) => s.groups.some((g) => g.lines.some((l) => showOf(l) === "needs"));
  return [...shown.filter(needy), ...shown.filter((s) => !needy(s))];
}

export interface Address {
  show?: Show;
  sort: Sort;
  provider?: string;
  pick?: string;
}

export function accountsAddress(hash: string): Address {
  const at = hash.indexOf("?");
  const q = new URLSearchParams(at < 0 ? "" : hash.slice(at + 1));
  const asked = q.get("show");
  const show = isShow(asked) ? asked : undefined;
  const sort = q.get("sort");
  return {
    show,
    sort: isSort(sort) ? sort : "order",
    provider: show ? undefined : q.get("provider") || undefined,
    pick: q.get("pick") || undefined,
  };
}

export function accountsHash(a: Address): string {
  const q = new URLSearchParams();
  if (a.show) q.set("show", a.show);
  else if (a.provider) q.set("provider", a.provider);
  if (a.sort !== "order") q.set("sort", a.sort);
  if (a.pick) q.set("pick", a.pick);
  const s = q.toString();
  return s ? `#/accounts?${s}` : "#/accounts";
}

export const providerAccountsHash = (extension: string) =>
  accountsHash({ provider: extension, sort: "order" });

export interface ProviderPick {
  extension: string;
  name: string;
  sections: Section[];
}

export function providerPick(sections: readonly Section[], extension?: string): ProviderPick | undefined {
  if (!extension) return undefined;
  const own = sections.filter((s) => s.extension === extension);
  if (own.length > 0 && own.length === sections.length) return undefined;
  return { extension, name: own[0]?.name ?? providerName(extension), sections: own };
}

export function accountSearch(query: string, hideTags = false) {
  const terms = query.toLowerCase().split(/\s+/).filter(Boolean);
  if (!terms.length) return () => true;
  return (line: Line) => {
    const a = line.account;
    const text = [
      line.name,
      a.label,
      a.id,
      a.public_id,
      providerName(a.extension),
      a.extension,
      line.plan?.name,
      line.status.word,
      hideTags ? undefined : a.tags?.join("\n"),
    ]
      .join("\n")
      .toLowerCase();
    return terms.every((term) => text.includes(term));
  };
}

export function linesOf(sections: readonly Section[]): Line[] {
  return sections.flatMap((s) => s.groups.flatMap((g) => g.lines));
}

export function firstNeeding(sections: readonly Section[]): Line | undefined {
  return linesOf(sections).find((l) => l.status.group === "needs" && l.status.fix?.primary);
}
