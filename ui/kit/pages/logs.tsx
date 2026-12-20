import { useEffect, useLayoutEffect, useMemo, useRef, useState } from "preact/hooks";
import { problem } from "../api";
import { Button, Empty, Search, SegmentedControl, SkeletonRows } from "../base";
import { StatePane, tryAgainWord } from "../parts";
import { useAccountLabels, usePrivacy } from "../privacy";
import { useSave } from "../save";
import type { PageDef } from "../shell";
import { Tabs } from "../tabs";
import { dateText } from "../time";
import { ConfirmButton, Notice, PageHead, Switch, useKit, usePoll } from "../ui";
import { FailedRequests, type OpenTrace } from "./failedRequests";
import { LOG_CAP, type LogLevel, logDay, logLevel, logParts } from "./logs.helpers";
import { t } from "./logsStrings";

const LEVEL_WORD: Record<LogLevel, (() => string) | undefined> = {
  info: undefined,
  warn: () => t("levelWarn"),
  error: () => t("levelError"),
};

const dayLabel = (day: string) => dateText(new Date(`${day}T00:00:00`), Date.now());

export function LogLine({ text, today }: { text: string; today: string }) {
  const parts = logParts(text);
  if (parts.kind === "plain") return <span class="log-msg log-whole">{text}</span>;
  const word = parts.level && LEVEL_WORD[parts.level]?.();
  return (
    <>
      <time class="log-time" dateTime={`${parts.day}T${parts.clock}`} title={`${parts.day} ${parts.clock}`}>
        {parts.day !== today && <span class="log-day">{dayLabel(parts.day)} </span>}
        {parts.clock}
      </time>{" "}
      <span class="log-level">{word && <span class="log-chip">{word}</span>}</span>
      {word && " "}
      <span class="log-msg">{parts.message}</span>
    </>
  );
}

const isOff = (r: { error?: { code: string } }) => r.error?.code === "logging_off";

const AT_END_PX = 32;

type Show = "all" | "warn" | "error";

const number = (n: number) => n.toLocaleString();

const fromOtherDay = (line: string, today: string) => {
  const parts = logParts(line);
  return parts.kind === "stamped" && parts.day !== today;
};

function PluxyLog(props: { save: (name: string, content: string) => void }) {
  const { api, unauthorized } = useKit();
  const privacy = usePrivacy();
  const [lines, setLines] = useState<string[]>([]);
  const labels = useAccountLabels(lines);
  const mask = useMemo(() => privacy.masker(labels), [privacy, labels]);
  const [phase, setPhase] = useState<"loading" | "ready" | "off">("loading");
  const [readError, setReadError] = useState<string>();
  const [follow, setFollow] = useState(true);
  const [wrap, setWrap] = useState(true);
  const [find, setFind] = useState("");
  const [level, setLevel] = useState<Show>("all");
  const [capped, setCapped] = useState(false);
  const [clearError, setClearError] = useState<string>();
  const [turnOnError, setTurnOnError] = useState<string>();
  const mounted = useRef(true);
  const inFlight = useRef(false);
  const latest = useRef<number | undefined>(undefined);
  const epoch = useRef(0);
  const box = useRef<HTMLElement>(null);
  const atEnd = useRef(true);

  const read = async (append: boolean) => {
    if (inFlight.current || !mounted.current) return;
    inFlight.current = true;
    const before = epoch.current;
    const r = await api.logs(append ? latest.current : undefined);
    inFlight.current = false;
    if (!mounted.current || before !== epoch.current) return;
    if (r.status === 401) return unauthorized();
    if (isOff(r)) {
      setPhase("off");
      setReadError(undefined);
      setLines([]);
      latest.current = undefined;
      return;
    }
    const failure = problem(r);
    if (failure !== undefined) return setReadError(failure);
    if (!r.body) return;
    setReadError(undefined);
    setPhase("ready");
    latest.current = r.body["latest-timestamp"];
    const incoming = r.body.lines;
    setLines((old) => {
      if (append && incoming.length === 0) return old;
      const next = append ? [...old, ...incoming] : incoming;
      if (next.length > LOG_CAP) setCapped(true);
      else if (!append) setCapped(false);
      return next.slice(-LOG_CAP);
    });
  };
  useEffect(() => {
    mounted.current = true;
    void read(false);
    return () => {
      mounted.current = false;
    };
  }, []);
  usePoll(() => read(true), 2000, follow && phase !== "off");

  const turnOn = async () => {
    setTurnOnError(undefined);
    const r = await api.changeCoreSettings({ logs: { to_file: true } });
    if (!mounted.current) return;
    if (r.status === 401) return unauthorized();
    const failure = problem(r);
    if (failure !== undefined) return setTurnOnError(t("turnOnFailed", { error: mask(failure) }));
    setPhase("loading");
    await read(false);
  };
  const clear = async () => {
    setClearError(undefined);
    const r = await api.clearLogs();
    if (!mounted.current) return;
    if (r.status === 401) return unauthorized();
    const failure = problem(r);
    if (failure !== undefined) return setClearError(t("clearFailed", { error: mask(failure) }));
    epoch.current++;
    setLines([]);
    setCapped(false);
    latest.current = undefined;
  };

  const today = logDay(new Date());
  const masked = useMemo(() => lines.map(mask), [lines, mask]);
  const levels = useMemo(() => lines.map(logLevel), [lines]);
  const query = find.toLocaleLowerCase();
  const shownAt = lines.flatMap((line, i) =>
    (level === "all" || levels[i] === level) && line.toLocaleLowerCase().includes(query) ? [i] : [],
  );
  const shown = shownAt.map((i) => lines[i] as string);
  useLayoutEffect(() => {
    const el = box.current;
    if (el && follow && atEnd.current) el.scrollTop = el.scrollHeight;
  }, [shown.length, follow, wrap]);

  if (phase === "off") {
    return (
      <>
        <StatePane
          kind="empty"
          title={t("offTitle")}
          primary={{ label: t("turnOn"), onClick: turnOn }}
          secondary={{ label: t("settings"), href: "#/settings/logging" }}
        >
          {t("offText")}
        </StatePane>
        {turnOnError && <Notice tone="danger">{turnOnError}</Notice>}
      </>
    );
  }
  if (phase === "loading") {
    return readError === undefined ? (
      <div class="logs-pane" data-state="loading">
        <div class="logs-loading">
          <SkeletonRows rows={8} height="14px" label={t("loading")} />
        </div>
      </div>
    ) : (
      <>
        <Notice tone="danger">{t("readFailed", { error: mask(readError) })}</Notice>
        <div class="actions">
          <Button size="small" onClick={() => read(false)}>
            {tryAgainWord()}
          </Button>
        </div>
      </>
    );
  }
  const filtered = find !== "" || level !== "all";
  const warnings = levels.filter((l) => l === "warn").length;
  const errors = levels.filter((l) => l === "error").length;
  const clearFilters = () => {
    setFind("");
    setLevel("all");
  };
  return (
    <div class="logs-pane">
      <div class="logs-controls">
        <div class="logs-filters">
          <Search label={t("find")} value={find} onInput={setFind} />
          <SegmentedControl<Show>
            label={t("show")}
            value={level}
            choices={[
              { value: "all", label: t("all") },
              { value: "warn", label: t("warnings") },
              { value: "error", label: t("errors") },
            ]}
            onChange={setLevel}
          />
        </div>
        <div class="actions">
          <Button
            variant="ghost"
            disabled={shown.length === 0}
            onClick={() => props.save("pluxy-log.txt", shown.join("\n"))}
            icon="download"
          >
            {t("download")}
          </Button>
          <ConfirmButton question={t("clearQuestion")} confirmLabel={t("confirmClear")} onConfirm={clear}>
            {t("clear")}
          </ConfirmButton>
        </div>
      </div>
      {clearError && <Notice tone="danger">{clearError}</Notice>}
      {readError !== undefined && follow && (
        <Notice tone="warn">{t("readNewFailed", { error: mask(readError) })}</Notice>
      )}
      {capped && <Notice tone="muted">{t("capped")}</Notice>}
      <section
        ref={box}
        aria-label={t("log")}
        data-part="log"
        class="logs-text logs-core"
        data-wrap={wrap ? "" : undefined}
        data-empty={shown.length === 0 ? "" : undefined}
        data-older={shownAt.some((i) => fromOtherDay(lines[i] ?? "", today)) ? "" : undefined}
        onScroll={() => {
          const el = box.current;
          if (el) atEnd.current = el.scrollHeight - el.scrollTop - el.clientHeight < AT_END_PX;
        }}
        // biome-ignore lint/a11y/noNoninteractiveTabindex: a scrollable region must take focus for the keyboard to scroll it
        tabIndex={0}
      >
        {shown.length > 0 ? (
          shownAt.map((i) => (
            <div key={i} data-part="log-line" data-level={levels[i]}>
              <LogLine text={masked[i] as string} today={today} />
            </div>
          ))
        ) : filtered ? (
          <Empty
            variant="filter"
            icon="filter"
            question={t("noMatch")}
            sentence={t("noMatchLine")}
            actions={
              <Button size="small" onClick={clearFilters}>
                {t("clearFilters")}
              </Button>
            }
          />
        ) : (
          <Empty icon="log" question={t("empty")} sentence={t("emptyLine")} />
        )}
      </section>
      <div class="logs-foot">
        {lines.length > 0 && (
          <p class="logs-counts">
            <span>
              {filtered
                ? t("shownCount", {
                    count: lines.length,
                    n: number(lines.length),
                    shown: number(shown.length),
                  })
                : t("lineCount", { count: lines.length, n: number(lines.length) })}
            </span>
            {warnings > 0 && (
              <span data-tone="warn">{t("warnCount", { count: warnings, n: number(warnings) })}</span>
            )}
            {errors > 0 && (
              <span data-tone="bad">{t("errorCount", { count: errors, n: number(errors) })}</span>
            )}
          </p>
        )}
        <div class="logs-toggles">
          <Switch
            label={t("follow")}
            checked={follow}
            onChange={(on) => {
              atEnd.current = true;
              setFollow(on);
            }}
          />
          <Switch label={t("wrap")} checked={wrap} onChange={setWrap} />
        </div>
      </div>
    </div>
  );
}

const TRACE_ADDRESS = "#/settings/logging/log/";

function traceInAddress(): string | undefined {
  const raw = location.hash.startsWith(TRACE_ADDRESS) ? location.hash.slice(TRACE_ADDRESS.length) : "";
  if (!raw) return undefined;
  try {
    return decodeURIComponent(raw);
  } catch {
    return raw;
  }
}

export function LogsPage() {
  const privacy = usePrivacy();
  const saved = useSave();
  const save = (name: string, content: string) => saved.save(name, content, "text/plain;charset=utf-8");
  const [open, setOpen] = useState<OpenTrace | undefined>(() => {
    const trace = traceInAddress();
    return trace === undefined ? undefined : { trace, n: 0 };
  });
  const [tab, setTab] = useState<"log" | "failed">(open ? "failed" : "log");
  useEffect(() => {
    const fromAddress = () => {
      const trace = traceInAddress();
      if (trace === undefined) return;
      setOpen((old) => ({ trace, n: (old?.n ?? 0) + 1 }));
      setTab("failed");
    };
    window.addEventListener("hashchange", fromAddress);
    return () => window.removeEventListener("hashchange", fromAddress);
  }, []);
  return (
    <>
      <PageHead title={t("title")} />
      {saved.notice}
      {privacy.on && <Notice tone="muted">{t("hidden")}</Notice>}
      <Tabs
        label={t("tabs")}
        tabs={[
          { id: "log", label: t("tabLog") },
          { id: "failed", label: t("tabFailed") },
        ]}
        active={tab}
        onChange={(id) => setTab(id === "failed" ? "failed" : "log")}
      >
        {tab === "log" ? <PluxyLog save={save} /> : <FailedRequests save={save} open={open} />}
      </Tabs>
    </>
  );
}

export const logsPage = (): PageDef => ({
  id: "logs",
  title: t("title"),
  render: () => <LogsPage />,
});
