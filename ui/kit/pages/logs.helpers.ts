export const LOG_CAP = 10000;

export const TRACE_SHAPE = /^[0-9]{14}-[0-9a-f]{16}$/;

export const TRACE_EXAMPLE = "20261125220609-f1787f10d870f9e7";

export function logLevel(line: string): string {
  return line.match(/^\[[^\]]+\] \[(info|warn|error)\s*\]/)?.[1] ?? "";
}

export type LogLevel = "info" | "warn" | "error";

export type LogParts =
  | { kind: "stamped"; day: string; clock: string; level?: LogLevel; message: string }
  | { kind: "plain"; text: string };

const STAMP = /^\[(\d{4}-\d\d-\d\d) (\d\d:\d\d:\d\d(?:\.\d+)?)\]/;
const LEVEL_TAG = /^ \[(info|warn|error)\s*\] ?/;

const isLevel = (word: string | undefined): word is LogLevel =>
  word === "info" || word === "warn" || word === "error";

export function logParts(text: string): LogParts {
  const stamp = text.match(STAMP);
  if (!stamp) return { kind: "plain", text };
  const [whole, day = "", clock = ""] = stamp;
  const rest = text.slice(whole.length);
  const tag = rest.match(LEVEL_TAG);
  const level = tag?.[1];
  if (tag && isLevel(level))
    return { kind: "stamped", day, clock, level, message: rest.slice(tag[0].length) };
  return { kind: "stamped", day, clock, message: rest.replace(/^ /, "") };
}

export const logDay = (d: Date) =>
  [d.getFullYear(), d.getMonth() + 1, d.getDate()].map((n) => String(n).padStart(2, "0")).join("-");

export function failedRequest(name: string): { request: string; trace?: string } {
  const m = name.match(/^error-(.*)-\d{4}-\d{2}-\d{2}T\d{6}-([0-9]{14}-[0-9a-f]{16})\.log$/);
  return m ? { request: m[1] || "/", trace: m[2] } : { request: name };
}

export function fileSize(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`;
  const unit = bytes < 1024 * 1024 ? { size: 1024, name: "KB" } : { size: 1024 * 1024, name: "MB" };
  const n = bytes / unit.size;
  return `${n >= 10 ? Math.round(n) : Math.round(n * 10) / 10} ${unit.name}`;
}

const SECTION = /^=== [A-Z][A-Z ]* ===$/;

function section(lines: string[], title: string): string[] | undefined {
  const at = lines.indexOf(`=== ${title} ===`);
  if (at < 0) return undefined;
  const rest = lines.slice(at + 1);
  const end = rest.findIndex((line) => SECTION.test(line));
  return end < 0 ? rest : rest.slice(0, end);
}

const trimmed = (lines: string[]): string | undefined => {
  const text = lines.join("\n").replace(/^\n+|\s+$/g, "");
  return text === "" ? undefined : text;
};

export function bodiesOf(log: string): { request?: string; response?: string } {
  const lines = log.split("\n");
  const request = section(lines, "REQUEST BODY");
  const reply = section(lines, "RESPONSE") ?? section(lines, "WEBSOCKET MESSAGES");
  const blank = reply?.indexOf("");
  return {
    request: request && trimmed(request),
    response: reply && blank !== undefined && blank >= 0 ? trimmed(reply.slice(blank + 1)) : undefined,
  };
}
