export type Stream = "out" | "err";

export interface OutputLine {
  stream: Stream;
  text: string;
  ended: boolean;
}

export interface Output {
  lines: readonly OutputLine[];
  dropped: boolean;
  held: Readonly<Record<Stream, string>>;
}

export const MAX_LINES = 2000;
export const MAX_CHARS = 1 << 20;
const MAX_HELD = 256;

export const emptyOutput: Output = { lines: [], dropped: false, held: { out: "", err: "" } };

const ESC = "\u001b";
const BEL = "\u0007";
const UNFINISHED_ESCAPE = new RegExp(`${ESC}(?:\\[[0-?]*[ -/]*|\\][^${BEL}${ESC}]*${ESC}?|[ -/]*)?$`);
const ESCAPES = new RegExp(
  [
    `${ESC}\\[[0-?]*[ -/]*[@-~]`,
    `${ESC}\\][^${BEL}${ESC}]*(?:${BEL}|${ESC}\\\\)`,
    `${ESC}[ -/]*[0-Z\\\\^-~]`,
  ].join("|"),
  "g",
);
const isControl = (code: number) => code <= 8 || (code >= 0x0b && code <= 0x1f) || code === 0x7f;

export function stripAnsi(text: string): string {
  return [...text.replace(ESCAPES, "")].filter((c) => !isControl(c.charCodeAt(0))).join("");
}

export function append(output: Output, stream: Stream, incoming: string): Output {
  const joined = output.held[stream] + incoming;
  const at = joined.search(UNFINISHED_ESCAPE);
  const keep = at >= 0 && joined.length - at <= MAX_HELD ? at : joined.length;
  const clean = stripAnsi(joined.slice(0, keep));
  const held = { ...output.held, [stream]: joined.slice(keep) };
  if (clean === "") return { ...output, held };
  const lines = [...output.lines];
  const pieces = clean.split("\n");
  pieces.forEach((piece, i) => {
    const last = lines[lines.length - 1];
    const complete = i < pieces.length - 1;
    if (i === 0 && last !== undefined && !last.ended && last.stream === stream) {
      lines[lines.length - 1] = { ...last, text: last.text + piece, ended: complete };
    } else if (piece !== "" || complete) {
      lines.push({ stream, text: piece, ended: complete });
    }
  });
  return bound({ lines, dropped: output.dropped, held });
}

const size = (lines: readonly OutputLine[]) => lines.reduce((sum, l) => sum + l.text.length + 1, 0);

function bound(output: Output): Output {
  const lines = [...output.lines];
  let dropped = output.dropped;
  let total = size(lines);
  while (lines.length > 1 && (lines.length > MAX_LINES || total > MAX_CHARS)) {
    const first = lines.shift();
    total -= (first?.text.length ?? 0) + 1;
    dropped = true;
  }
  const only = lines[0];
  if (lines.length === 1 && only && only.text.length >= MAX_CHARS) {
    lines[0] = { ...only, text: only.text.slice(-(MAX_CHARS - 1)) };
    dropped = true;
  }
  return { lines, dropped, held: output.held };
}
