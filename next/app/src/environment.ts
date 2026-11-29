export type Selection = { wsl: { distro: string; user: string } } | null;

export interface EnvRecord {
  distro: string;
  user: string;
  uid: number;
  home: string;
  arch: string;
  wsl?: number | null;
  automount?: string | null;
  drives?: unknown[];
  checked_at: number;
}

export interface Distro {
  name: string;
  default: boolean;
  version: number | null;
}

export interface WslUser {
  name: string;
  uid: number;
  home: string;
  default: boolean;
  root: boolean;
}

export const WSL_PACKAGE = "pluxy/wsl";

export const prefKey = (pkg: string) => `environment.${pkg}`;

export const encodeSelection = (s: Selection): string | null =>
  s ? JSON.stringify({ wsl: { distro: s.wsl.distro, user: s.wsl.user } }) : null;

const named = (v: unknown): v is string => typeof v === "string" && v !== "";

export function parseSelection(raw: string | null): Selection {
  if (!raw) return null;
  try {
    const w = JSON.parse(raw)?.wsl;
    if (w && named(w.distro) && named(w.user)) return { wsl: { distro: w.distro, user: w.user } };
  } catch {}
  return null;
}

export const sameSelection = (a: Selection, b: Selection) =>
  a === null || b === null ? a === b : a.wsl.distro === b.wsl.distro && a.wsl.user === b.wsl.user;

export const recordOf = (records: EnvRecord[] | undefined, s: Selection): EnvRecord | undefined =>
  s ? records?.find((r) => r.distro === s.wsl.distro && r.user === s.wsl.user) : undefined;

export const historyKey = (client: string, s: Selection) =>
  s ? `${client} (WSL ${s.wsl.distro}/${s.wsl.user})` : client;

export const inHome = (home: string, rel: string) => `${home.replace(/\/+$/, "")}/${rel}`;

export const linuxPlatform = (r: EnvRecord) => `linux/${r.arch}`;

export type Checked = { path: string; converted: boolean } | { refused: true };

export function linuxPath(value: string, distro: string): Checked {
  const v = value.trim();
  if (!/^[\\/]{2}/.test(v)) return { path: value, converted: false };
  const [host, share, ...rest] = v.slice(2).split(/[\\/]+/);
  // Windows matches UNC host and share names regardless of case, and wsl.exe takes a distribution's name in
  // any case (its usage text: "not case sensitive").
  const ours =
    (host?.toLowerCase() === "wsl.localhost" || host?.toLowerCase() === "wsl$") &&
    share?.toLowerCase() === distro.toLowerCase();
  if (!ours) return { refused: true };
  return { path: `/${rest.filter(Boolean).join("/")}`, converted: true };
}

export const linuxBuildMissing = (e?: string) =>
  !!e && e.includes("Linux build") && e.includes("is not installed");

export const usersInOrder = (users: WslUser[]) => [
  ...users.filter((u) => !u.root),
  ...users.filter((u) => u.root),
];
