import type { Account } from "./api/accounts";
import type { Command as ExtensionCommand } from "./api/extensions";
import type { IconName } from "./icons";
import { GO_KEY_OF, type Nav, settingsLabel } from "./nav";
import { settingName, settingPlace } from "./pages/settingFields";
import { accountCondition, accountHref, accountName, conditionWord, providerName } from "./parts/account";
import { offChoices } from "./parts/turnOff";
import { PLACE_WORDS, SECTION_WORDS, SETTING_ROWS, type SettingWords, VIEW_WORDS } from "./searchWords";
import { strings } from "./strings";

const t = strings("commands", {
  goTo: "Go to {place}",
  openMenu: "Search pluxy and run actions",
  showShortcuts: "Show keyboard shortcuts",
  refreshPage: "Refresh this page",
});

export type CommandKind = "page" | "account" | "action" | "setting" | "extension";

export type Outcome = { done: string } | { failed: string } | { stay: true } | undefined;

export interface Command {
  id: string;
  kind: CommandKind;
  label: string;
  hint?: string;
  keywords?: string[];
  configKey?: string;
  icon: IconName;
  suggested?: boolean;
  shortcut?: string[];
  href?: string;
  target?: string;
  extension?: ExtensionCommand;
  run?: () => Promise<Outcome> | Outcome;
  onlyFor?: readonly string[];
}

export type GroupId = "recent" | "actions" | "pages" | "accounts" | "settings" | "extensions";
const GROUP_OF: Record<CommandKind, GroupId> = {
  page: "pages",
  account: "accounts",
  action: "actions",
  setting: "settings",
  extension: "extensions",
};
const TIE_ORDER: GroupId[] = ["pages", "accounts", "actions", "settings", "extensions"];

export interface Group {
  id: GroupId;
  items: Command[];
  more: number;
}

export const MAX_PER_GROUP = 8;
export const MAX_RECENTS = 5;

function rowAt(row: SettingWords): { title: string; section?: string; page?: string; view?: string } {
  if (row.key === undefined) return { ...row, title: row.title ?? "" };
  const place = settingPlace(row.key);
  const section = place.startsWith("settings/") ? place.slice("settings/".length) : undefined;
  return { title: settingName(row.key), section, page: section === undefined ? place : undefined };
}

function rowHome(
  nav: Nav,
  row: ReturnType<typeof rowAt>,
): { path: string[]; icon: IconName; address: string } | undefined {
  if (row.page !== undefined) {
    for (const place of nav.places) {
      const view = place.views.find((v) => v.address === row.page);
      if (view) return { path: [place.label, view.label], icon: place.icon, address: view.address };
    }
    const page = nav.pages.find((p) => p.id === row.page);
    const place = nav.places.find((p) => p.place === page?.under);
    return page && place
      ? { path: [place.label, page.title], icon: place.icon, address: page.id }
      : undefined;
  }
  const section = nav.sections.find((x) => x.id === row.section);
  const view = section?.views.find((x) => x.id === (row.view ?? ""));
  return section && view
    ? { path: [settingsLabel(), section.label], icon: section.icon, address: view.address }
    : undefined;
}

export function pageCommands(nav: Nav): Command[] {
  const out: Command[] = [];
  for (const p of nav.places) {
    out.push({
      id: `place:${p.place}`,
      kind: "page",
      label: p.label,
      keywords: PLACE_WORDS[p.place],
      icon: p.icon,
      suggested: true,
      shortcut: ["G", GO_KEY_OF[p.place]],
      href: `#/${p.address}`,
    });
    for (const v of p.views) {
      if (v.address === p.address) continue;
      out.push({
        id: `view:${v.address}`,
        kind: "page",
        label: v.label,
        hint: p.label,
        keywords: [...(v.page.title !== v.label ? [v.page.title] : []), ...(VIEW_WORDS[v.address] ?? [])],
        icon: p.icon,
        href: `#/${v.address}`,
      });
    }
  }
  for (const page of nav.pages) {
    const under = nav.places.find((p) => p.place === page.under);
    if (!under || !VIEW_WORDS[page.id]) continue;
    out.push({
      id: `under:${page.id}`,
      kind: "page",
      label: page.title,
      hint: under.label,
      keywords: VIEW_WORDS[page.id],
      icon: under.icon,
      href: `#/${page.id}`,
    });
  }
  for (const entry of nav.extensions)
    out.push({
      id: `extension:${entry.page.id}`,
      kind: "page",
      label: entry.label,
      hint: entry.from,
      icon: "extensions",
      href: `#/${entry.address}`,
    });
  const settings = settingsLabel();
  if (nav.sections.length > 0)
    out.push({
      id: "settings",
      kind: "page",
      label: settings,
      keywords: ["preferences", "options"],
      icon: "settings",
      suggested: true,
      shortcut: ["G", GO_KEY_OF.settings],
      href: `#/${nav.sections[0]?.address}`,
    });
  for (const s of nav.sections) {
    out.push({
      id: `section:${s.id}`,
      kind: "setting",
      label: s.label,
      hint: settings,
      keywords: SECTION_WORDS[s.id],
      icon: s.icon,
      href: `#/${s.address}`,
    });
    for (const v of s.views) {
      if (v.id === "") continue;
      out.push({
        id: `section:${s.id}/${v.id}`,
        kind: "setting",
        label: v.label,
        hint: s.label,
        icon: s.icon,
        href: `#/${v.address}`,
      });
    }
  }
  for (const words of SETTING_ROWS) {
    const row = rowAt(words);
    const home = rowHome(nav, row);
    if (!home) continue;
    out.push({
      id: `row:${row.section ?? row.page}:${row.title}`,
      kind: "setting",
      label: row.title,
      hint: home.path.join(" › "),
      keywords: words.keywords,
      configKey: words.key,
      icon: home.icon,
      href: `#/${home.address}`,
      target: row.title,
    });
  }
  return out;
}

export function accountCommands(
  accounts: Account[],
  show: (a: Account) => string,
  now = Date.now(),
): Command[] {
  return accounts.map((a) => ({
    id: `account:${a.id}`,
    kind: "account" as const,
    label: show(a),
    hint: `${providerName(a.extension)} · ${conditionWord(accountCondition(a, undefined, now))}`,
    keywords: [accountName(a)],
    icon: "accounts" as const,
    href: accountHref(a.id),
  }));
}

const cmd = strings("command.accounts", {
  tomorrow: "Turn off {name} until tomorrow",
  reset: "Turn off {name} until its limit resets",
  mine: "Turn off {name}",
  on: "Turn on {name}",
  turnedOff: "Turned off",
  turnedOn: "Turned on",
});

const SWITCH_WORDS = [
  "turn",
  "off",
  "on",
  "until",
  "tomorrow",
  "pause",
  "stop",
  "disable",
  "enable",
  "resets",
];

export function accountSwitches(
  accounts: Account[],
  show: (a: Account) => string,
  turn: (a: Account, off: boolean, until?: Date) => Promise<string | undefined>,
  now = Date.now(),
): Command[] {
  const command = (a: Account, key: string, label: string, off: boolean, until?: Date): Command => ({
    id: `account-switch:${key}:${a.id}`,
    kind: "action",
    label,
    hint: providerName(a.extension),
    keywords: off ? ["pause", "stop", "disable"] : ["enable", "resume"],
    icon: off ? "circlePause" : "serving",
    onlyFor: SWITCH_WORDS,
    run: async () => {
      const failed = await turn(a, off, until);
      return failed === undefined ? { done: cmd(off ? "turnedOff" : "turnedOn") } : { failed };
    },
  });
  return accounts.flatMap((a) => {
    const name = show(a);
    if (a.disabled) return [command(a, "on", cmd("on", { name }), false)];
    return offChoices(a, now).map((c) => command(a, c.kind, cmd(c.kind, { name }), true, c.until));
  });
}

export function extensionCommands(list: ExtensionCommand[]): Command[] {
  return list.map((c) => ({
    id: `extension-command:${c.package}/${c.name}`,
    kind: "extension" as const,
    label: c.name,
    hint: `${c.package_title} · ${c.summary}`,
    keywords: [c.package, c.package_title],
    icon: "log" as const,
    extension: c,
  }));
}

export function fold(text: string): string {
  return text.normalize("NFD").replace(/\p{M}/gu, "").toLowerCase();
}

const FILLER = new Set(["a", "an", "the", "my", "to", "of", "for", "how", "do", "i", "is", "can", "with"]);

const typesConfigKey = (word: string) => /[._]/.test(word);

function words(text: string): string[] {
  const all = fold(text).split(/\s+/).filter(Boolean);
  const kept = all.filter((w) => !FILLER.has(w));
  return kept.length > 0 ? kept : all;
}

export function rank(query: string, c: Command): number | undefined {
  const label = fold(c.label);
  const labelWords = label.split(/[\s\-_/.·]+/).filter(Boolean);
  const other = [c.hint ?? "", ...(c.keywords ?? [])].map(fold);
  if (c.onlyFor && !words(query).some((w) => w.length > 1 && c.onlyFor?.some((o) => o.startsWith(w))))
    return undefined;
  let worst = 0;
  for (const word of words(query)) {
    let best: number | undefined;
    if (label.startsWith(word)) best = 0;
    else if (labelWords.some((w) => w.startsWith(word))) best = 1;
    else if (label.includes(word)) best = 2;
    else if (other.some((o) => o.includes(word))) best = 3;
    else if (typesConfigKey(word) && c.configKey?.includes(word)) best = 3;
    if (best === undefined) return undefined;
    worst = Math.max(worst, best);
  }
  return worst;
}

export function aliasOf(query: string, c: Command): string | undefined {
  const asked = words(query);
  if (asked.length === 0 || c.kind === "account") return undefined;
  const label = fold(c.label);
  if (asked.every((w) => label.includes(w))) return undefined;
  const names = asked.some(typesConfigKey) && c.configKey ? [c.configKey] : [];
  return [...(c.keywords ?? []), ...names].find((k) => {
    const folded = fold(k);
    return asked.every((w) => folded.includes(w) || label.includes(w));
  });
}

export function marks(text: string, query: string): [number, number][] {
  const folded = fold(text);
  if (folded.length !== text.length) return [];
  const found: [number, number][] = [];
  for (const word of words(query)) {
    const at = folded.indexOf(word);
    if (at >= 0) found.push([at, at + word.length]);
  }
  found.sort((a, b) => a[0] - b[0]);
  const merged: [number, number][] = [];
  for (const [start, end] of found) {
    const last = merged[merged.length - 1];
    if (last && start <= last[1]) last[1] = Math.max(last[1], end);
    else merged.push([start, end]);
  }
  return merged;
}

export function arrange(query: string, commands: Command[], recents: string[]): Group[] {
  if (fold(query).trim() === "") {
    const byId = new Map(commands.map((c) => [c.id, c]));
    const recent = recents.flatMap((id) => byId.get(id) ?? []).slice(0, MAX_RECENTS);
    const kept = new Set(recent.map((c) => c.id));
    const groups: Group[] = [{ id: "recent", items: recent, more: 0 }];
    for (const id of ["pages", "actions"] as const) {
      groups.push({
        id,
        items: commands.filter((c) => c.suggested && GROUP_OF[c.kind] === id && !kept.has(c.id)),
        more: 0,
      });
    }
    return groups.filter((g) => g.items.length > 0);
  }
  const best = new Map<GroupId, number>();
  const found = new Map<GroupId, { c: Command; r: number; at: number }[]>();
  commands.forEach((c, at) => {
    const r = rank(query, c);
    if (r === undefined) return;
    const id = GROUP_OF[c.kind];
    const list = found.get(id) ?? [];
    list.push({ c, r, at });
    found.set(id, list);
    best.set(id, Math.min(best.get(id) ?? r, r));
  });
  return [...found.keys()]
    .sort((a, b) => (best.get(a) ?? 0) - (best.get(b) ?? 0) || TIE_ORDER.indexOf(a) - TIE_ORDER.indexOf(b))
    .map((id) => {
      const list = (found.get(id) ?? []).sort((a, b) => a.r - b.r || a.at - b.at);
      return {
        id,
        items: list.slice(0, MAX_PER_GROUP).map((x) => x.c),
        more: Math.max(0, list.length - MAX_PER_GROUP),
      };
    });
}

export function step(index: number, by: 1 | -1, count: number): number {
  if (count <= 0) return 0;
  return (index + by + count) % count;
}

export const RECENTS_PREF = "command.recents";

export function readRecents(stored: string | null): string[] {
  if (!stored) return [];
  try {
    const value: unknown = JSON.parse(stored);
    if (!Array.isArray(value)) return [];
    return value.filter((v): v is string => typeof v === "string").slice(0, MAX_RECENTS);
  } catch {
    return [];
  }
}

export function pushRecent(recents: string[], id: string): string[] {
  return [id, ...recents.filter((r) => r !== id)].slice(0, MAX_RECENTS);
}

export function isApple(nav: { platform?: string; userAgent?: string } = navigator): boolean {
  return /Mac|iPhone|iPad/i.test(nav.platform || nav.userAgent || "");
}

export function openKeys(apple = isApple()): string[] {
  return apple ? ["⌘", "K"] : ["Ctrl", "K"];
}

export function opensMenu(
  e: { key: string; ctrlKey: boolean; metaKey: boolean; altKey: boolean; shiftKey: boolean },
  apple = isApple(),
): boolean {
  if (e.key.toLowerCase() !== "k" || e.altKey || e.shiftKey) return false;
  return apple ? e.metaKey && !e.ctrlKey : e.ctrlKey && !e.metaKey;
}

export const REFRESH_KEY = "R";

export const refreshesPage = (e: {
  key: string;
  ctrlKey: boolean;
  metaKey: boolean;
  altKey: boolean;
  shiftKey: boolean;
}) => e.key.toUpperCase() === REFRESH_KEY && !e.ctrlKey && !e.metaKey && !e.altKey && !e.shiftKey;

export const refreshLabel = (): string => t("refreshPage");

export const SHORTCUTS_KEY = "?";

export const opensShortcuts = (e: { key: string; ctrlKey: boolean; metaKey: boolean; altKey: boolean }) =>
  e.key === SHORTCUTS_KEY && !e.ctrlKey && !e.metaKey && !e.altKey;

export const shortcutsLabel = (): string => t("showShortcuts");

export interface ShortcutRow {
  id: string;
  label: string;
  keys: string[];
  sequence: boolean;
}

export function shortcutRows(commands: Command[], apple = isApple()): ShortcutRow[] {
  return [
    { id: "menu", label: t("openMenu"), keys: openKeys(apple), sequence: false },
    { id: "refresh", label: refreshLabel(), keys: [REFRESH_KEY], sequence: false },
    { id: "shortcuts", label: t("showShortcuts"), keys: [SHORTCUTS_KEY], sequence: false },
    ...commands.flatMap((c) =>
      c.shortcut
        ? [{ id: c.id, label: t("goTo", { place: c.label }), keys: c.shortcut, sequence: true }]
        : [],
    ),
  ];
}
