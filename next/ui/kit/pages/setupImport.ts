import type { ImportReport, ImportRow, SetupImport } from "../api";
import { providerName } from "../parts";
import { strings } from "../strings";

const t = strings("setupImport", {
  everyAddress: "port {port} on every network address",
  anyPort: "the address it used before",
  "refused.400":
    "Could not read the CLIProxyAPI setup: {message}. Fix the file, then try again. Nothing changed.",
  "refused.422": "This setup cannot be copied: {message}. Nothing changed.",
  "refused.409":
    "This pluxy keeps its settings in a file called config.yaml, which copying cannot change. Nothing changed.",
  "refused.404": "This pluxy is too old to copy from here.",
  "refused.0.preview": "pluxy did not answer, so nothing was read or changed.",
  "refused.0.run": "pluxy did not answer, so it is not known whether the copy ran. Press Refresh to see.",
  refusedOther: "pluxy could not copy the setup: {message}.",
  "lost.preview": "pluxy did not answer, so nothing changed.",
  "refused.old": "This pluxy is too old to switch from here. Only copying still works.",
  nothingChanged: "Nothing changed.",
});

export function importCommand(found: SetupImport): string {
  return `pluxy import cpa ${found.config}${authDir(found) ? ` --auth-dir ${authDir(found)}` : ""}`;
}

export function authDir(found: SetupImport): string | undefined {
  return found.accounts > 0 ? found.auth_dir : undefined;
}

export interface Refusal {
  status: number;
  message: string;
  preview: boolean;
}

export function refusalWords(r: Refusal): string {
  const message = r.message.replace(/\.$/, "");
  switch (r.status) {
    case 0:
      return t(r.preview ? "refused.0.preview" : "refused.0.run");
    case 400:
      return t("refused.400", { message });
    case 404:
      return t("refused.404");
    case 409:
      return t("refused.409");
    case 422:
      return t("refused.422", { message });
    default:
      return t("refusedOther", { message });
  }
}

export function sentence(message: string): string {
  const m = message.trim().replace(/\.$/, "");
  return `${/^pluxy\b/.test(m) ? m : m.charAt(0).toUpperCase() + m.slice(1)}.`;
}

export function switchRefusalWords(r: Refusal): string {
  if (r.status === 0) return t("lost.preview");
  if (r.status === 404) return t("refused.old");
  if (r.status >= 400 && r.status < 500) return `${sentence(r.message)} ${t("nothingChanged")}`;
  return sentence(r.message);
}

const EVERY_HOST = new Set(["", "0.0.0.0", "::"]);

function splitAddress(address: string): { host: string; port: string } | undefined {
  const m = /^(?:\[([^\]]*)\]|([^:]*)):(\d+)$/.exec(address.trim());
  if (!m?.[3]) return undefined;
  return { host: m[1] ?? m[2] ?? "", port: m[3] };
}

export function addressWords(address: string): string {
  const parts = splitAddress(address);
  if (parts?.port === "0") return t("anyPort");
  return parts && EVERY_HOST.has(parts.host) ? t("everyAddress", { port: parts.port }) : address;
}

const isLoopback = (host: string) => host === "localhost" || host === "::1" || /^127\./.test(host);

function pageUrl(origin: string | undefined): URL | undefined {
  if (!origin) return undefined;
  try {
    return new URL(origin);
  } catch {
    return undefined;
  }
}

export function servesPage(origin: string | undefined, address: string): boolean {
  const url = pageUrl(origin);
  const parts = splitAddress(address);
  if (!url || !parts) return false;
  const port = url.port || (url.protocol === "https:" ? "443" : "80");
  if (port !== parts.port) return false;
  const host = url.hostname.replace(/^\[|\]$/g, "").toLowerCase();
  const want = parts.host.toLowerCase();
  return EVERY_HOST.has(want) || host === want || (isLoopback(host) && isLoopback(want));
}

export function panelAt(origin: string | undefined, address: string): string | undefined {
  const url = pageUrl(origin);
  const parts = splitAddress(address);
  if (!url || !parts || parts.port === "0") return undefined;
  const host = EVERY_HOST.has(parts.host)
    ? url.hostname
    : parts.host.includes(":")
      ? `[${parts.host}]`
      : parts.host;
  return `${url.protocol}//${host}:${parts.port}/panel/`;
}

const WHEN = {
  year: "numeric",
  month: "short",
  day: "numeric",
  hour: "numeric",
  minute: "2-digit",
  timeZoneName: "short",
} as const satisfies Intl.DateTimeFormatOptions;

export function localTime(iso: string): string {
  const at = new Date(iso);
  if (Number.isNaN(at.getTime())) return iso;
  return new Intl.DateTimeFormat(undefined, WHEN).format(at);
}

const MADE_AS = /^(\S+) (accounts?) (.+)$/;
const CLIENT_KEYS_AS = /^(\d+) client keys?$/;
const API_KEY_ENTRY = /^(?:api-keys\.[\w-]+|[\w-]+-api-key|openai-compatibility)\[\d+\]/;

export type RowKind = "sign-in" | "api-key" | "client-keys" | "setting";

export function rowKind(row: ImportRow): RowKind {
  if (row.what === "auth file") return "sign-in";
  if (CLIENT_KEYS_AS.test(row.as ?? "")) return "client-keys";
  if (MADE_AS.test(row.as ?? "") || API_KEY_ENTRY.test(row.what)) return "api-key";
  return "setting";
}

export function madeAs(row: ImportRow): { provider: string; count: number } | undefined {
  const m = MADE_AS.exec(row.as ?? "");
  if (!m?.[1] || !m[3]) return undefined;
  return { provider: m[1], count: m[3].split(", ").length };
}

export function asWords(as: string): string {
  const m = MADE_AS.exec(as);
  return m?.[1] && m[2] && m[3] ? `${providerName(m[1])} ${m[2]} ${m[3]}` : as;
}

export type Tally = [provider: string, count: number][];

export interface Across {
  signIns: Tally;
  apiKeys: Tally;
  clientKeys: number;
  settings: number;
  leftOut: number;
  total: number;
}

function tally(into: Tally, provider: string, count: number) {
  const have = into.find(([p]) => p === provider);
  if (have) have[1] += count;
  else into.push([provider, count]);
}

export function across(report: ImportReport): Across {
  const out: Across = {
    signIns: [],
    apiKeys: [],
    clientKeys: 0,
    settings: 0,
    leftOut: report.not_brought.length,
    total: report.brought.length + report.changed.length + report.not_brought.length,
  };
  for (const row of [...report.brought, ...report.changed]) {
    const kind = rowKind(row);
    const made = madeAs(row);
    if (kind === "sign-in" && made) tally(out.signIns, made.provider, made.count);
    else if (kind === "api-key" && made) tally(out.apiKeys, made.provider, made.count);
    else if (kind === "client-keys") out.clientKeys += Number(CLIENT_KEYS_AS.exec(row.as ?? "")?.[1] ?? 0);
    else out.settings++;
  }
  return out;
}

export interface NeedCounts {
  signIns: number;
  apiKeys: number;
  total: number;
}

export function needCounts(report: ImportReport, need: { pick: string; why: string }): NeedCounts {
  let signIns = 0;
  let apiKeys = 0;
  for (const row of [...report.brought, ...report.changed]) {
    const made = madeAs(row);
    if (made?.provider !== need.pick) continue;
    if (rowKind(row) === "sign-in") signIns += made.count;
    else apiKeys += made.count;
  }
  const said = Number.parseInt(need.why, 10);
  return { signIns, apiKeys, total: Number.isNaN(said) ? signIns + apiKeys : said };
}
