import { useEffect, useLayoutEffect, useMemo, useRef, useState } from "preact/hooks";
import { problem } from "../api";
import { Button, Select } from "../base";
import { Icon } from "../icons";
import { StatePane, tryAgainWord } from "../parts";
import { useAccountLabels, usePrivacy } from "../privacy";
import { useSave } from "../save";
import type { PageDef } from "../shell";
import { Tabs } from "../tabs";
import { ConfirmButton, Empty, Notice, PageHead, Switch, useKit, usePoll } from "../ui";
import { FailedRequests, type OpenTrace } from "./failedRequests";
import { LOG_CAP, logDay, logLevel } from "./logs.helpers";
import { t } from "./logsStrings";

const LEVEL_TAG = /^ \[(?:info|warn|error)\s*\]/;

export function LogLine({ text, today }: { text: string; today: string }) {
  const stamp = text.match(/^\[(\d{4}-\d\d-\d\d) (\d\d:\d\d:\d\d(?:\.\d+)?)\]/);
  if (!stamp) return <span class="log-msg log-whole">{text}</span>;
  const rest = text.slice(stamp[0].length);
  const level = rest.match(LEVEL_TAG)?.[0] ?? "";
  return (
    <>
      <span class="log-time">
        {stamp[1] === today ? (
          <>
            [
            <time dateTime={`${stamp[1]}T${stamp[2]}`} title={`${stamp[1]} ${stamp[2]}`}>
              {stamp[2]}
            </time>
            ]
          </>
        ) : (
          stamp[0]
        )}
      </span>
      {level && <span class="log-level">{level}</span>}
      <span class="log-msg">{rest.slice(level.length)}</span>
    </>
  );
}

const isOff = (r: { error?: { code: string } }) => r.error?.code === "logging_off";

const AT_END_PX = 32;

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
  const [level, setLevel] = useState("");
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
  const query = find.toLocaleLowerCase();
  const shownAt = lines.flatMap((line, i) =>
    (!level || logLevel(line) === level) && line.toLocaleLowerCase().includes(query) ? [i] : [],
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
      <StatePane kind="loading" title={t("loading")} />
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
  const filtered = find !== "" || level !== "";
  return (
    <div class="logs-pane">
      <div class="logs-controls">
        <label class="field logs-search" data-part="field">
          <span class="label">{t("find")}</span>
          <Icon name="search" size={15} />
          <input
            data-slot="input"
            type="search"
            placeholder={t("find")}
            value={find}
            onInput={(e) => setFind(e.currentTarget.value)}
          />
        </label>
        <div class="field logs-level" data-part="field">
          <Select
            label={t("show")}
            value={level}
            width="100%"
            options={[
              { value: "", label: t("allLines") },
              { value: "warn", label: t("warnings") },
              { value: "error", label: t("errors") },
            ]}
            onChange={setLevel}
          />
        </div>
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
        <div class="actions">
          <Button
            size="small"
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
        onScroll={() => {
          const el = box.current;
          if (el) atEnd.current = el.scrollHeight - el.scrollTop - el.clientHeight < AT_END_PX;
        }}
        // biome-ignore lint/a11y/noNoninteractiveTabindex: a scrollable region must take focus for the keyboard to scroll it
        tabIndex={0}
      >
        {shown.length > 0 ? (
          shownAt.map((i) => (
            <div key={i} data-part="log-line" data-level={logLevel(lines[i] as string)}>
              <LogLine text={masked[i] as string} today={today} />
            </div>
          ))
        ) : filtered ? (
          <Empty
            onClear={() => {
              setFind("");
              setLevel("");
            }}
          >
            {t("noMatch")}
          </Empty>
        ) : (
          <Empty>{t("empty")}</Empty>
        )}
      </section>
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
