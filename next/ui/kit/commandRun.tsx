import { useEffect, useLayoutEffect, useRef, useState } from "preact/hooks";
import { problem } from "./api";
import type { Command, CommandRunRequest } from "./api/extensions";
import { Button, Dialog } from "./base";
import { splitArgs } from "./commandArgs";
import { append, emptyOutput, type Output } from "./commandOutput";
import { strings } from "./strings";
import { useKit } from "./ui";

const t = strings("commandRun", {
  arguments: "Arguments",
  run: "Run",
  stop: "Stop",
  output: "Output",
  errorLine: "Error output:",
  running: "Running…",
  runningBuffered: "Running… the output shows when it ends. Closing this does not stop it.",
  finished: "Finished",
  exitCode: "Ended with exit code {code}",
  stopped: "Stopped",
  cutShort: "The connection to pluxy ended before the command did.",
  unclosedQuote:
    "The arguments have an opening {mark} with no closing one. Close it or remove it, then run again.",
  unfinishedEscape:
    "The arguments end with a backslash that has nothing after it. Finish it or remove it, then run again.",
  dropped: "Earlier output was dropped to keep this window quick.",
  keptPart: "The command printed more than pluxy keeps, so some of its output is missing.",
});

type End = { kind: "exit"; code: number } | { kind: "stopped" } | { kind: "failed"; message: string };

type Run = { kind: "idle" } | { kind: "running" } | { kind: "ended"; end: End };

const NEAR_BOTTOM_PX = 24;

function endWords(end: End): string {
  switch (end.kind) {
    case "exit":
      return end.code === 0 ? t("finished") : t("exitCode", { code: end.code });
    case "stopped":
      return t("stopped");
    case "failed":
      return end.message;
    default: {
      const _exhaustive: never = end;
      return _exhaustive;
    }
  }
}

export function CommandRun(props: { command: Command; onClose: () => void }) {
  const { api, unauthorized } = useKit();
  const command = props.command;
  const streamCommand = api.streamCommand;
  const [args, setArgs] = useState("");
  const [problemText, setProblemText] = useState<string>();
  const [run, setRun] = useState<Run>({ kind: "idle" });
  const [output, setOutput] = useState<Output>(emptyOutput);
  const [partial, setPartial] = useState(false);
  const field = useRef<HTMLInputElement>(null);
  const stop = useRef<HTMLButtonElement>(null);
  const log = useRef<HTMLPreElement>(null);
  const control = useRef<AbortController | undefined>(undefined);
  const ticket = useRef(0);
  const stuck = useRef(true);
  const running = run.kind === "running";

  useEffect(
    () => () => {
      ticket.current++;
      control.current?.abort();
    },
    [],
  );

  useLayoutEffect(() => {
    const box = log.current;
    if (box && stuck.current) box.scrollTop = box.scrollHeight;
  }, [output]);

  useEffect(() => {
    if (running) stop.current?.focus();
    else if (run.kind === "ended" && (!document.activeElement || document.activeElement === document.body))
      field.current?.focus();
  }, [running, run.kind]);

  const start = async () => {
    if (running) return;
    const split = splitArgs(args);
    if ("unfinished" in split) {
      setProblemText(
        split.unfinished === "\\" ? t("unfinishedEscape") : t("unclosedQuote", { mark: split.unfinished }),
      );
      return;
    }
    setProblemText(undefined);
    const request: CommandRunRequest = {
      package: command.package,
      command: command.name,
      args: split.args,
      tty: false,
    };
    const mine = ++ticket.current;
    const current = () => ticket.current === mine;
    const stopper = new AbortController();
    control.current = stopper;
    stuck.current = true;
    setOutput(emptyOutput);
    setPartial(false);
    setRun({ kind: "running" });
    const ended = (end: End) => {
      if (current()) setRun({ kind: "ended", end });
    };

    if (!streamCommand) {
      const reply = await api.runCommand(request);
      if (!current()) return;
      if (reply.status === 401) return unauthorized();
      const result = reply.body;
      const failed = problem(reply);
      if (failed !== undefined || !result) return ended({ kind: "failed", message: failed ?? t("cutShort") });
      setOutput(append(append(emptyOutput, "out", result.out), "err", result.err));
      setPartial(result.truncated === true);
      return ended(
        result.failed
          ? { kind: "failed", message: result.failed.message }
          : { kind: "exit", code: result.exit_code },
      );
    }

    const seen: { end?: End } = {};
    const done = await streamCommand(
      request,
      (line) => {
        if (!current()) return;
        if (line.type === "out" || line.type === "err") {
          const stream = line.type;
          setOutput((o) => append(o, stream, line.text ?? ""));
        } else if (line.type === "exit") {
          seen.end = { kind: "exit", code: line.code ?? 0 };
        } else if (line.type === "error") {
          seen.end = { kind: "failed", message: line.error.message };
        }
      },
      stopper.signal,
    );
    if (!current()) return;
    if (seen.end) return ended(seen.end);
    if (stopper.signal.aborted) return ended({ kind: "stopped" });
    if (done.status === 401) {
      setRun({ kind: "idle" });
      return unauthorized();
    }
    ended({ kind: "failed", message: problem(done) ?? t("cutShort") });
  };

  const description = `${command.package_title} · ${command.summary}`;
  const shown = run.kind !== "idle";

  return (
    <Dialog
      open
      onClose={props.onClose}
      title={command.name}
      description={description}
      actions={
        <>
          {running && streamCommand && (
            <Button buttonRef={stop} variant="danger" onClick={() => control.current?.abort()}>
              {t("stop")}
            </Button>
          )}
          <Button variant="primary" disabled={running} onClick={start}>
            {t("run")}
          </Button>
        </>
      }
    >
      <div class="command-run" data-part="command-run">
        <label class="command-run-field">
          <span>{t("arguments")}</span>
          <input
            ref={field}
            data-slot="input"
            type="text"
            class="mono"
            value={args}
            placeholder={command.usage}
            autocomplete="off"
            autocapitalize="off"
            spellcheck={false}
            readOnly={running}
            onInput={(e) => {
              setArgs(e.currentTarget.value);
              setProblemText(undefined);
            }}
            onKeyDown={(e) => {
              if (e.key !== "Enter" || e.isComposing) return;
              e.preventDefault();
              void start();
            }}
          />
        </label>
        {problemText !== undefined && (
          <p class="command-run-problem" role="alert">
            {problemText}
          </p>
        )}
        {shown && (
          <pre
            ref={log}
            class="command-run-output"
            data-part="command-run-output"
            role="log"
            tabindex={0}
            aria-label={t("output")}
            onScroll={(e) => {
              const box = e.currentTarget;
              stuck.current = box.scrollHeight - box.scrollTop - box.clientHeight <= NEAR_BOTTOM_PX;
            }}
          >
            {output.dropped && <span class="command-run-note">{t("dropped")}</span>}
            {output.lines.map((l, i) => (
              <span key={i} class="command-run-line" data-stream={l.stream}>
                {l.stream === "err" && <span class="sr-only">{t("errorLine")} </span>}
                {l.text}
                {"\n"}
              </span>
            ))}
          </pre>
        )}
        {partial && <p class="command-run-note">{t("keptPart")}</p>}
        <p
          class="command-run-state"
          role="status"
          data-state={run.kind === "ended" ? run.end.kind : run.kind}
        >
          {run.kind === "running" ? (streamCommand ? t("running") : t("runningBuffered")) : ""}
          {run.kind === "ended" ? endWords(run.end) : ""}
        </p>
      </div>
    </Dialog>
  );
}
