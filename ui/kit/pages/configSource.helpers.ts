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

const escapePattern = (text: string) => text.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");

export function findMatches(text: string, query: string): number[] {
  if (!query) return [];
  // Lowercasing the file can expand characters such as İ and shift every later offset.
  const pattern = new RegExp(escapePattern(query), "giu");
  return Array.from(text.matchAll(pattern), (match) => match.index);
}

export function findAccount(content: string, id: string): { start: number; end: number } | undefined {
  const escaped = escapePattern(id);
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

const SECRET_NAMES = new Set(["apikeys", "managementkey", "clientkeys", "quotakeys", "agentkeys"]);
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

const isSpace = (c: string | undefined) => c === " " || c === "\t" || c === "\n" || c === "\r";
const LITERAL_CHAR = /[-+.0-9A-Za-z]/;

export function prettyJson(text: string): string | undefined {
  let out = "";
  let depth = 0;
  let afterLiteral = false;
  let spaced = false;
  const pad = () => `\n${"  ".repeat(depth)}`;
  for (let i = 0; i < text.length; i++) {
    const c = text[i] ?? "";
    if (isSpace(c)) {
      spaced = true;
      continue;
    }
    const literal = LITERAL_CHAR.test(c);
    if (literal && afterLiteral && spaced) return undefined;
    afterLiteral = literal;
    spaced = false;
    if (literal) {
      out += c;
    } else if (c === '"') {
      let j = i + 1;
      for (; j < text.length && text[j] !== '"'; j++) {
        if (text[j] === "\n") return undefined;
        if (text[j] === "\\") j++;
      }
      if (j >= text.length) return undefined;
      out += text.slice(i, j + 1);
      i = j;
    } else if (c === "{" || c === "[") {
      let next = i + 1;
      while (isSpace(text[next])) next++;
      if (text[next] === (c === "{" ? "}" : "]")) {
        out += c + text[next];
        i = next;
        continue;
      }
      depth++;
      out += c + pad();
    } else if (c === "}" || c === "]") {
      if (depth === 0) return undefined;
      depth--;
      out += pad() + c;
    } else if (c === ",") out += `,${pad()}`;
    else if (c === ":") out += ": ";
    else return undefined;
  }
  return depth === 0 && out ? `${out}\n` : undefined;
}

export function shownContent(content: string, format: "json" | "yaml"): string | undefined {
  const body = content.trim();
  if (format !== "json" || !body || body.includes("\n")) return undefined;
  const pretty = prettyJson(content);
  return pretty === content ? undefined : pretty;
}

export type CodeKind = "key" | "string" | "number" | "literal" | "punctuation" | "comment" | "secret";
export interface CodeSpan {
  start: number;
  end: number;
  kind: CodeKind;
}

const JSON_NUMBER = /-?\d+(?:\.\d+)?(?:[eE][+-]?\d+)?/y;
const JSON_WORD = /[A-Za-z_]+/y;

function jsonSpans(text: string): CodeSpan[] {
  const spans: CodeSpan[] = [];
  for (let i = 0; i < text.length; ) {
    const c = text[i] ?? "";
    if (c === '"') {
      let j = i + 1;
      for (; j < text.length && text[j] !== '"' && text[j] !== "\n"; j++) if (text[j] === "\\") j++;
      const end = Math.min(text.length, text[j] === '"' ? j + 1 : j);
      let after = end;
      while (text[after] === " " || text[after] === "\t") after++;
      const kind: CodeKind =
        text[after] === ":" ? "key" : PLACEHOLDER.test(text.slice(i + 1, end - 1)) ? "secret" : "string";
      spans.push({ start: i, end, kind });
      i = end;
      continue;
    }
    if ("{}[],:".includes(c)) {
      spans.push({ start: i, end: i + 1, kind: "punctuation" });
      i++;
      continue;
    }
    JSON_NUMBER.lastIndex = i;
    const number = /[-0-9]/.test(c) ? JSON_NUMBER.exec(text) : null;
    if (number) {
      spans.push({ start: i, end: i + number[0].length, kind: "number" });
      i += number[0].length;
      continue;
    }
    JSON_WORD.lastIndex = i;
    const word = /[A-Za-z_]/.test(c) ? JSON_WORD.exec(text) : null;
    if (word) {
      if (/^(true|false|null)$/.test(word[0]))
        spans.push({ start: i, end: i + word[0].length, kind: "literal" });
      i += word[0].length;
      continue;
    }
    i++;
  }
  return spans;
}

const YAML_NUMBER =
  /^[-+]?(?:\d[\d_]*(?:\.\d*)?(?:[eE][-+]?\d+)?|\.\d+|0x[0-9a-fA-F]+|0o[0-7]+|\.inf|\.nan)$/i;
const YAML_LITERAL = /^(?:true|false|null|~|[&*!]\S*)$/i;

function scalarKind(value: string): CodeKind {
  if (PLACEHOLDER.test(value)) return "secret";
  if (YAML_LITERAL.test(value)) return "literal";
  if (YAML_NUMBER.test(value)) return "number";
  return "string";
}

function yamlValueSpans(line: string, from: number, base: number, spans: CodeSpan[]) {
  let i = from;
  while (i < line.length) {
    const c = line[i] ?? "";
    if (c === " " || c === "\t") {
      i++;
      continue;
    }
    if (c === "#" && (i === 0 || line[i - 1] === " " || line[i - 1] === "\t")) {
      spans.push({ start: base + i, end: base + line.length, kind: "comment" });
      return;
    }
    if ("[]{},".includes(c) || ((c === "-" || c === "?") && /^\s|^$/.test(line.slice(i + 1, i + 2)))) {
      spans.push({ start: base + i, end: base + i + 1, kind: "punctuation" });
      i++;
      continue;
    }
    if (c === ":" && /^\s|^$/.test(line.slice(i + 1, i + 2))) {
      spans.push({ start: base + i, end: base + i + 1, kind: "punctuation" });
      i++;
      continue;
    }
    let end = i;
    if (c === '"' || c === "'") {
      end++;
      while (end < line.length && line[end] !== c) end += c === '"' && line[end] === "\\" ? 2 : 1;
      end = Math.min(line.length, end + 1);
    } else {
      while (
        end < line.length &&
        !(line[end] === ":" && /^\s|^$/.test(line.slice(end + 1, end + 2))) &&
        !(line[end] === "#" && /\s/.test(line[end - 1] ?? "")) &&
        !(/[,\]}]/.test(line[end] ?? "") && /[[{]/.test(line.slice(from, i)))
      )
        end++;
      while (end > i && /\s/.test(line[end - 1] ?? "")) end--;
    }
    let after = end;
    while (line[after] === " " || line[after] === "\t") after++;
    const keyed = line[after] === ":" && /^\s|^$/.test(line.slice(after + 1, after + 2));
    const raw = line.slice(i, end);
    const inner = c === '"' || c === "'" ? raw.slice(1, -1) : raw;
    const kind: CodeKind = keyed
      ? "key"
      : c === '"' || c === "'"
        ? PLACEHOLDER.test(inner)
          ? "secret"
          : "string"
        : /^[|>][-+0-9]*$/.test(raw)
          ? "punctuation"
          : scalarKind(raw);
    spans.push({ start: base + i, end: base + end, kind });
    i = Math.max(end, i + 1);
  }
}

function yamlSpans(text: string): CodeSpan[] {
  const spans: CodeSpan[] = [];
  let block: number | undefined;
  let base = 0;
  for (const line of text.split("\n")) {
    const indent = line.length - line.trimStart().length;
    const body = line.trim();
    if (block !== undefined && (body === "" || indent > block)) {
      if (body) spans.push({ start: base + indent, end: base + line.length, kind: "string" });
    } else {
      block = undefined;
      if (body === "---" || body === "...")
        spans.push({ start: base + indent, end: base + line.length, kind: "punctuation" });
      else if (body.startsWith("#"))
        spans.push({ start: base + indent, end: base + line.length, kind: "comment" });
      else {
        const before = spans.length;
        yamlValueSpans(line, indent, base, spans);
        const last = spans
          .slice(before)
          .filter((s) => s.kind !== "comment")
          .at(-1);
        if (last?.kind === "punctuation" && /^[|>]/.test(text.slice(last.start, last.end))) block = indent;
      }
    }
    base += line.length + 1;
  }
  return spans;
}

export function codeSpans(text: string, format: "json" | "yaml"): CodeSpan[] {
  return format === "json" ? jsonSpans(text) : yamlSpans(text);
}

export type MarkKind = "match" | "current";
export interface CodeMark {
  start: number;
  end: number;
  kind: MarkKind;
}
export interface CodePiece {
  text: string;
  kind?: CodeKind;
  mark?: MarkKind;
}

export function codeLines(text: string, spans: CodeSpan[], marks: CodeMark[] = []): CodePiece[][] {
  const lines: CodePiece[][] = [[]];
  let span = 0;
  let mark = 0;
  let piece: CodePiece | undefined;
  for (let i = 0; i < text.length; i++) {
    const c = text[i] ?? "";
    if (c === "\n") {
      piece = undefined;
      lines.push([]);
      continue;
    }
    while (span < spans.length && (spans[span]?.end ?? 0) <= i) span++;
    while (mark < marks.length && (marks[mark]?.end ?? 0) <= i) mark++;
    const s = spans[span];
    const m = marks[mark];
    const kind = s && s.start <= i ? s.kind : undefined;
    const on = m && m.start <= i ? m.kind : undefined;
    if (piece && piece.kind === kind && piece.mark === on) piece.text += c;
    else {
      piece = { text: c, ...(kind && { kind }), ...(on && { mark: on }) };
      lines[lines.length - 1]?.push(piece);
    }
  }
  return lines;
}
