import { useEffect, useLayoutEffect, useMemo, useRef, useState } from "preact/hooks";
import { problem } from "../api";
import type { ConfigDocument } from "../api/config";
import { Button as BaseButton, Search } from "../base";
import { lineDiff } from "../diff";
import { Icon } from "../icons";
import { RefreshButton } from "../parts";
import { usePrivacy } from "../privacy";
import { Button, Notice, useKit } from "../ui";
import { ConfigDialog } from "./configDialog";
import {
  type CodeMark,
  type CodePiece,
  codeLines,
  codeSpans,
  findAccount,
  hideSecrets,
} from "./configSource.helpers";
import { fileError, configText as t } from "./configStrings";

export interface ConfigSourceProps {
  busy: boolean;
  setBusy: (busy: boolean) => void;
  base: ConfigDocument;
  reformatted?: boolean;
  account?: string;
  text: string;
  setText: (text: string) => void;
  saved: (doc: ConfigDocument) => void;
  reload: () => void;
  refused: () => void;
}

function showRange(editor: HTMLTextAreaElement, start: number, end: number) {
  editor.setSelectionRange(start, end);
  const before = editor.value.slice(0, start);
  const row = before.split("\n").length - 1;
  const column = start - (before.lastIndexOf("\n") + 1);
  const style = getComputedStyle(editor);
  editor.scrollTop = row * Number.parseFloat(style.lineHeight) - editor.clientHeight / 2;
  const ctx = document.createElement("canvas").getContext("2d");
  if (ctx) {
    ctx.font = style.font;
    editor.scrollLeft = column * ctx.measureText("0").width - editor.clientWidth / 2;
  }
}

function reviewLines(before: string, after: string, format: ConfigDocument["format"]) {
  const hidden = hideSecrets(after, format);
  let at = 0;
  return lineDiff(before, after).map((line) => {
    if (line.change === "remove") return line;
    const text = line.change === "add" ? (hidden[at] ?? line.text) : line.text;
    at++;
    return { ...line, text };
  });
}

function refusal(status: number, why: string) {
  return status === 400 || status === 422
    ? why
      ? t("mistake", { error: fileError(why) })
      : t("mistakeEmpty")
    : why;
}

function CodeLine(props: { pieces: CodePiece[] }) {
  return (
    <>
      {props.pieces.map((piece, i) => (
        <span key={i} data-code={piece.kind} data-mark={piece.mark}>
          {piece.text}
        </span>
      ))}
      {"\n"}
    </>
  );
}

function CodeEditor(props: {
  editor: { current: HTMLTextAreaElement | null };
  text: string;
  format: ConfigDocument["format"];
  marks: CodeMark[];
  disabled: boolean;
  onInput: (text: string) => void;
}) {
  const layer = useRef<HTMLElement>(null);
  const gutter = useRef<HTMLDivElement>(null);
  const spans = useMemo(() => codeSpans(props.text, props.format), [props.text, props.format]);
  const lines = useMemo(() => codeLines(props.text, spans, props.marks), [props.text, spans, props.marks]);
  const sync = () => {
    const field = props.editor.current;
    if (!field) return;
    if (layer.current)
      layer.current.style.transform = `translate(${-field.scrollLeft}px, ${-field.scrollTop}px)`;
    if (gutter.current) gutter.current.style.transform = `translateY(${-field.scrollTop}px)`;
  };
  useLayoutEffect(sync);
  return (
    <div
      class="config-code"
      data-part="code-editor"
      data-disabled={props.disabled ? "" : undefined}
      style={{ "--config-gutter": `${String(lines.length).length}ch` }}
    >
      <div class="config-gutter" aria-hidden="true">
        <div ref={gutter} class="config-gutter-lines">
          {lines.map((_, i) => `${i + 1}\n`).join("")}
        </div>
      </div>
      <div class="config-code-body">
        <pre class="config-code-layer" aria-hidden="true">
          <code ref={layer}>
            {lines.map((pieces, i) => (
              <CodeLine key={i} pieces={pieces} />
            ))}
          </code>
        </pre>
        <textarea
          ref={props.editor}
          data-part="code"
          class="config-editor"
          aria-label={t("editor")}
          spellcheck={false}
          autocapitalize="off"
          autocomplete="off"
          wrap="off"
          disabled={props.disabled}
          value={props.text}
          onScroll={sync}
          onInput={(e) => {
            props.onInput(e.currentTarget.value);
            sync();
          }}
        />
      </div>
    </div>
  );
}

export function ConfigSource(props: ConfigSourceProps) {
  const { api, unauthorized } = useKit();
  const p = usePrivacy();
  const { busy, setBusy } = props;
  const [error, setError] = useState<string>();
  const [message, setMessage] = useState<string>();
  const [review, setReview] = useState(false);
  const [refreshAsk, setRefreshAsk] = useState(false);
  const [query, setQuery] = useState("");
  const [match, setMatch] = useState({ query: "", text: "", index: -1 });
  const editor = useRef<HTMLTextAreaElement>(null);
  const diff = useRef<HTMLPreElement>(null);
  useEffect(() => {
    const first = diff.current?.querySelector<HTMLElement>("[data-change]");
    if (review && first && diff.current)
      diff.current.scrollTop = Math.max(
        0,
        first.offsetTop - diff.current.offsetTop - diff.current.clientHeight / 3,
      );
  }, [review]);
  const dirty = props.text !== props.base.content;
  const matches = useMemo(() => {
    const found: number[] = [];
    if (!query) return found;
    const haystack = props.text.toLowerCase();
    const needle = query.toLowerCase();
    for (let at = haystack.indexOf(needle); at !== -1; at = haystack.indexOf(needle, at + needle.length))
      found.push(at);
    return found;
  }, [query, props.text]);
  const index = matches.length && match.query === query && match.text === props.text ? match.index : -1;
  const selectMatch = (n: number) => {
    if (!matches.length) return;
    const selected = (n + matches.length) % matches.length;
    setMatch({ query, text: props.text, index: selected });
    const start = matches[selected] ?? 0;
    if (editor.current) showRange(editor.current, start, start + query.length);
  };
  const clear = () => {
    setError(undefined);
    setMessage(undefined);
  };
  const shownFor = useRef<string | undefined>(undefined);
  const [missing, setMissing] = useState(false);
  useEffect(() => {
    if (!props.account) {
      shownFor.current = undefined;
      setMissing(false);
      return;
    }
    const field = editor.current;
    if (busy || !field || shownFor.current === props.account) return;
    shownFor.current = props.account;
    const found = findAccount(props.text, props.account);
    setMissing(!found);
    if (!found) return;
    field.focus();
    showRange(field, found.start, found.end);
  }, [props.account, busy]);
  const check = async () => {
    setBusy(true);
    clear();
    const reply = await api.validateConfig(props.text);
    setBusy(false);
    if (reply.status === 401) return unauthorized();
    const why = problem(reply);
    if (why !== undefined) setError(why);
    else if (!reply.body?.valid)
      setError(reply.body?.error ? t("mistake", { error: fileError(reply.body.error) }) : t("mistakeEmpty"));
    else setMessage([t("noMistakes"), ...(reply.body.notices ?? [])].join("\n"));
  };
  const save = async () => {
    setBusy(true);
    clear();
    const reply = await api.saveConfig(props.text, props.base.hash);
    setBusy(false);
    if (reply.status === 401) return unauthorized();
    const why = problem(reply);
    setReview(false);
    if (why !== undefined) {
      setError(reply.status === 409 ? t("conflict") : refusal(reply.status, reply.error?.message ?? ""));
      if (reply.status === 422) props.refused();
    } else if (reply.body) {
      props.saved(reply.body);
      setMessage(t("saved"));
    }
  };
  const marks = useMemo<CodeMark[]>(
    () =>
      matches.map((at, n) => ({
        start: at,
        end: at + query.length,
        kind: n === index ? "current" : "match",
      })),
    [matches, index, query.length],
  );
  const lineCount = props.text.split("\n").length;
  return (
    <div class="stack config-source">
      {missing && <Notice tone="muted">{t("accountNotFound")}</Notice>}
      <div class="setting-group-card config-editor-card" data-part="setting-card">
        <div class="config-find">
          <Search
            label={t("find")}
            value={query}
            onInput={(value) => {
              setQuery(value);
              setMatch({ query: "", text: "", index: -1 });
            }}
            onKeyDown={(e) => {
              if (e.key !== "Enter") return;
              e.preventDefault();
              selectMatch(e.shiftKey ? (index < 0 ? matches.length - 1 : index - 1) : index + 1);
            }}
          />
          <span role="status" class="config-find-count">
            {query &&
              (!matches.length
                ? t("noMatches")
                : index < 0
                  ? t("found", { count: matches.length })
                  : t("matches", { current: index + 1, count: matches.length }))}
          </span>
          <span class="config-find-step">
            <BaseButton
              size="small"
              variant="ghost"
              icon="chevronDown"
              label={t("previous")}
              disabled={!matches.length}
              onClick={() => selectMatch(index < 0 ? matches.length - 1 : index - 1)}
            />
            <BaseButton
              size="small"
              variant="ghost"
              icon="chevronDown"
              label={t("next")}
              disabled={!matches.length}
              onClick={() => selectMatch(index + 1)}
            />
          </span>
        </div>
        <CodeEditor
          editor={editor}
          text={props.text}
          format={props.base.format}
          marks={marks}
          disabled={busy}
          onInput={(text) => {
            props.setText(text);
            clear();
          }}
        />
        <div class="config-status">
          <span class="config-status-format">{props.base.format === "json" ? t("json") : t("yaml")}</span>
          <span class="config-status-lines">{t("lines", { count: lineCount })}</span>
          {dirty && <span class="config-status-edited">{t("edited")}</span>}
          <span class="config-hint">
            <span class="config-secret-sample" aria-hidden="true">
              <Icon name="lock" size={12} />
            </span>
            {t("hint")}
          </span>
        </div>
      </div>
      {error && <Notice tone="danger">{p.text(error)}</Notice>}
      {message && <Notice tone="ok">{p.text(message)}</Notice>}
      <div class="actions config-actions">
        <Button disabled={busy} onClick={check}>
          {t("check")}
        </Button>
        <RefreshButton
          disabled={busy}
          onClick={() => {
            if (dirty) return setRefreshAsk(true);
            clear();
            props.reload();
          }}
        />
        <span class="config-actions-end">
          {dirty && (
            <Button
              disabled={busy}
              onClick={() => {
                props.setText(props.base.content);
                clear();
              }}
            >
              {t("discardEdits")}
            </Button>
          )}
          {dirty && (
            <Button
              variant="primary"
              disabled={busy}
              onClick={() => {
                clear();
                setReview(true);
              }}
            >
              {t("reviewSave")}
            </Button>
          )}
        </span>
      </div>
      {review && (
        <ConfigDialog
          title={t("review")}
          close={() => {
            if (!busy) setReview(false);
          }}
        >
          {props.reformatted && <p class="config-dialog-note">{t("reformatted")}</p>}
          <div class="config-diff-legend">
            <span data-change="remove">− {t("removed")}</span>
            <span data-change="add">+ {t("added")}</span>
          </div>
          <pre data-part="diff" class="config-diff" ref={diff}>
            {reviewLines(props.base.content, props.text, props.base.format).map((line, i) => (
              <span
                key={i}
                data-part="diff-line"
                data-change={line.change === "same" ? undefined : line.change}
              >
                {line.change === "add" ? "+ " : line.change === "remove" ? "− " : "  "}
                {line.text}
                {!line.text.endsWith("\n") && <small>{`\n\\ ${t("noNewline")}\n`}</small>}
              </span>
            ))}
          </pre>
          <div class="actions">
            <Button variant="primary" disabled={busy} onClick={save}>
              {t("save")}
            </Button>
            <Button disabled={busy} onClick={() => setReview(false)}>
              {t("cancel")}
            </Button>
          </div>
        </ConfigDialog>
      )}
      {refreshAsk && (
        <ConfigDialog title={t("refreshQuestion")} close={() => setRefreshAsk(false)}>
          <div class="actions">
            <Button
              variant="danger"
              onClick={() => {
                setRefreshAsk(false);
                clear();
                props.reload();
              }}
            >
              {t("refresh")}
            </Button>
            <Button onClick={() => setRefreshAsk(false)}>{t("cancel")}</Button>
          </div>
        </ConfigDialog>
      )}
    </div>
  );
}
