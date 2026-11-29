import type { ComponentChildren } from "preact";

export type RawKind = "code" | "log" | "message";

export interface Piece {
  text: string;
  match?: number;
}

export function findPieces(text: string, find: string | undefined): Piece[] {
  if (!find) return [{ text }];
  const pieces: Piece[] = [];
  const lower = text.toLowerCase();
  const needle = find.toLowerCase();
  let from = 0;
  let match = 0;
  for (let at = lower.indexOf(needle); at >= 0; at = lower.indexOf(needle, at + needle.length)) {
    if (at > from) pieces.push({ text: text.slice(from, at) });
    pieces.push({ text: text.slice(at, at + needle.length), match: match++ });
    from = at + needle.length;
  }
  if (from < text.length) pieces.push({ text: text.slice(from) });
  return pieces;
}

export function RawPane(props: {
  kind: RawKind;
  label: string;
  text: string;
  find?: string;
  active?: number;
}) {
  const body: ComponentChildren = findPieces(props.text, props.find).map((p, i) =>
    p.match === undefined ? (
      p.text
    ) : (
      <mark key={i} class="b-match" data-active={p.match === props.active ? "" : undefined}>
        {p.text}
      </mark>
    ),
  );
  return (
    <section class="b-raw" data-part="raw-pane" data-kind={props.kind} aria-label={props.label}>
      {props.kind === "message" ? <p class="b-raw-text">{body}</p> : <pre class="b-raw-text">{body}</pre>}
    </section>
  );
}
