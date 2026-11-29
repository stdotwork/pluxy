export const configTabIds = ["settings", "source"] as const;
export type ConfigTab = (typeof configTabIds)[number];

export type ConfigSection = "network" | "logging" | "keys";

export interface ConfigAddress {
  tab: ConfigTab;
  section?: ConfigSection;
  account?: string;
}

const OLD_TABS: Record<string, ConfigSection> = {
  common: "network",
  network: "network",
  logging: "logging",
  connectivity: "keys",
  advanced: "keys",
};

export function parseConfigAddress(hash: string): ConfigAddress | undefined {
  const m = /^#\/config(?:\/([^?]*))?(?:\?(.*))?$/.exec(hash);
  if (!m) return undefined;
  const named = (m[1] ?? "").split("/")[0] ?? "";
  const tab: ConfigTab = named === "source" ? "source" : "settings";
  const section = tab === "settings" ? OLD_TABS[named] : undefined;
  let account: string | undefined;
  for (const part of (m[2] ?? "").split("&")) {
    if (!part.startsWith("account=")) continue;
    account = part.slice("account=".length);
    try {
      account = decodeURIComponent(account);
    } catch {}
    break;
  }
  return { tab, ...(section ? { section } : {}), ...(account ? { account } : {}) };
}

export function configAddress(tab: ConfigTab, account?: string): string {
  const path = tab === "source" ? "#/config/source" : "#/config";
  return account ? `${path}?account=${encodeURIComponent(account)}` : path;
}

function inComment(content: string, at: number): boolean {
  const from = content.lastIndexOf("\n", at - 1) + 1;
  let quote = "";
  for (let i = from; i < at; i++) {
    const c = content[i];
    if (quote) {
      if (c === quote) quote = "";
      else if (c === "\\" && quote === '"') i++;
    } else if (c === '"' || c === "'") quote = c;
    else if (c === "#" && (i === from || /\s/.test(content[i - 1] ?? ""))) return true;
  }
  return false;
}

export function findAccount(content: string, id: string): { start: number; end: number } | undefined {
  const escaped = id.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
  const key = new RegExp(
    `(^|[\\s{,])["']?id["']?\\s*:\\s*(["']?)${escaped}\\2(?=\\s*(?:[,}\\]]|$)|\\s+#)`,
    "gm",
  );
  const found: { start: number; end: number }[] = [];
  for (const m of content.matchAll(key)) {
    if (inComment(content, m.index + (m[1] ?? "").length)) continue;
    const end = m.index + m[0].length - (m[2] ?? "").length;
    found.push({ start: end - id.length, end });
  }
  return found.length === 1 ? found[0] : undefined;
}

export const HIDDEN = "••••••••";

const SECRET_NAMES = new Set(["apikeys", "managementkey", "clientkeys"]);
const SECRET_ENDINGS = [
  "token",
  "secret",
  "secrets",
  "password",
  "passwords",
  "apikey",
  "secretkey",
  "privatekey",
  "secretaccesskey",
  "passphrase",
];
const SPELLING_WORDS = [
  "value",
  "pem",
  "der",
  "data",
  "raw",
  "b64",
  "base64",
  "hex",
  "str",
  "string",
  "text",
  "bytes",
];
const PROVIDER_SECTIONS = new Set([
  "api-keys",
  "codex-api-key",
  "claude-api-key",
  "gemini-api-key",
  "vertex-api-key",
  "xai-api-key",
  "openai-compatibility",
  "meta-api-key",
  "interactions-api-key",
]);
const PLACEHOLDER = /^pluxy-redacted-[0-9a-f]{24}$/;

export function secretKeyName(key: string): boolean {
  const words = key
    .replace(/([a-z0-9])([A-Z])/g, "$1 $2")
    .toLowerCase()
    .split(/[\s_.-]+/)
    .filter(Boolean);
  while (words.length > 1) {
    const last = words[words.length - 1] ?? "";
    if (!SPELLING_WORDS.includes(last) && last.replace(/[0-9]/g, "") !== "") break;
    words.pop();
  }
  if (words.length) words[words.length - 1] = (words[words.length - 1] ?? "").replace(/[0-9]+$/, "");
  const name = words.join("");
  return SECRET_NAMES.has(name) || SECRET_ENDINGS.some((end) => name.endsWith(end));
}

const QUOTED = /"(?:[^"\\]|\\.)*"|'(?:[^']|'')*'/g;

const hideQuoted = (s: string) => (PLACEHOLDER.test(s.slice(1, -1)) ? s : `${s[0]}${HIDDEN}${s[0]}`);

function hideValue(value: string): string {
  if (/["']/.test(value)) return value.replace(QUOTED, hideQuoted);
  const m = /^(\s*)(.*?)(\s+#.*)?$/.exec(value) ?? [];
  const [, lead = "", bare = "", comment = ""] = m;
  if (
    bare === "" ||
    /^[|>][+-]?$|^[[{]$/.test(bare) ||
    /^(true|false|null|~)$/i.test(bare) ||
    PLACEHOLDER.test(bare)
  )
    return value;
  if (/^\[.*\]$/.test(bare))
    return `${lead}[${bare
      .slice(1, -1)
      .split(",")
      .map((item) =>
        item.trim() && !PLACEHOLDER.test(item.trim()) ? item.replace(item.trim(), HIDDEN) : item,
      )
      .join(",")}]${comment}`;
  return `${lead}${HIDDEN}${comment}`;
}

function jsonValueEnd(line: string, from: number): number {
  let depth = 0;
  for (let i = from; i < line.length; i++) {
    const c = line[i];
    if (c === '"') {
      for (i++; i < line.length && line[i] !== '"'; i++) if (line[i] === "\\") i++;
      if (depth === 0) return i + 1;
    } else if (c === "[" || c === "{") depth++;
    else if (c === "]" || c === "}") {
      if (depth === 0) return i;
      if (--depth === 0) return i + 1;
    } else if (c === "," && depth === 0) return i;
  }
  return line.length;
}

function hideJsonPairs(line: string): string {
  let out = "";
  let at = 0;
  const pair = /"((?:[^"\\]|\\.)*)"\s*:\s*/g;
  for (let m = pair.exec(line); m; m = pair.exec(line)) {
    if (!secretKeyName(m[1] ?? "")) continue;
    const start = m.index + m[0].length;
    const end = jsonValueEnd(line, start);
    const value = line
      .slice(start, end)
      .replace(/("(?:[^"\\]|\\.)*")(\s*:)?/g, (s, quoted: string, key?: string) =>
        key ? s : hideQuoted(quoted),
      );
    out += line.slice(at, start) + value;
    at = end;
    pair.lastIndex = end;
  }
  return out + line.slice(at);
}

const hideUrls = (line: string) =>
  line
    .replace(/([a-z][a-z0-9+.-]*:\/\/)[^\s/@"'<>]+@/gi, `$1${HIDDEN}@`)
    .replace(/([a-z][a-z0-9+.-]*:\/\/[^\s"'?#]*)\?[^\s"'#,]+/gi, `$1?${HIDDEN}`);

export function hideSecrets(text: string, format: "json" | "yaml"): string[] {
  const lines = text.match(/[^\n]*\n|[^\n]+$/g) ?? [];
  let below: number | undefined;
  return lines.map((line) => {
    const body = line.replace(/\n$/, "");
    const content = body.trim();
    const indent = body.length - body.trimStart().length;
    let out = body;
    const listItem = /^-(\s|$)/.test(content);
    if (content === "" || content.startsWith("#")) return line;
    if (below !== undefined && (indent > below || (format === "yaml" && indent === below && listItem))) {
      const keyed = /^(-\s+)?((?:"(?:[^"\\]|\\.)*"|'[^']*'|[^"'#:\s][^:#]*?)\s*:)(\s.*|$)/.exec(content);
      const item = /^(-\s+)(.*)$/.exec(content);
      const hidden = keyed
        ? `${keyed[1] ?? ""}${keyed[2]}${hideValue(keyed[3] ?? "")}`
        : item
          ? `${item[1]}${hideValue(item[2] ?? "")}`
          : hideValue(content);
      return `${body.slice(0, indent)}${hidden}${line.endsWith("\n") ? "\n" : ""}`;
    }
    below = undefined;
    const keyed =
      format === "json"
        ? /^()"((?:[^"\\]|\\.)*)"\s*:(.*)$/.exec(content)
        : /^(-\s+)?(?:"((?:[^"\\]|\\.)*)"|'([^']*)'|([^"'#:\s][^:#]*?))\s*:(\s.*|$)/.exec(content);
    if (keyed) {
      const dash = keyed[1] ?? "";
      const key = (format === "json" ? keyed[2] : (keyed[2] ?? keyed[3] ?? keyed[4])) ?? "";
      const value = (format === "json" ? keyed[3] : keyed[5]) ?? "";
      const section = format === "yaml" && indent === 0 && PROVIDER_SECTIONS.has(key);
      if (secretKeyName(key) && !section) {
        const v = value.trim();
        if (v === "" || /^[|>][+-]?(\s+#.*)?$/.test(v) || /^[[{],?$/.test(v)) below = indent + dash.length;
        out = body.slice(0, body.length - value.length) + hideValue(value);
      }
    }
    if (format === "json") out = hideJsonPairs(out);
    return `${hideUrls(out)}${line.endsWith("\n") ? "\n" : ""}`;
  });
}
