import { useEffect, useMemo, useRef, useState } from "preact/hooks";
import { type ErrorLogFile, type LogContent, problem } from "../api";
import { Button, Empty as EmptyState, LinkButton } from "../base";
import { requestLogSetting, TRACE_LOG_ADDRESS, traceLogAddress } from "../nav";
import { Phases, requestHref } from "../parts";
import { useKnownNames, usePrivacy } from "../privacy";
import { usePageRefresh } from "../refresh";
import { useSave } from "../save";
import { strings } from "../strings";
import { Detail, List, MasterDetail, Notice, PageHead, Time, useKit, useLoad } from "../ui";
import { CopyButton } from "./copyButton";
import { bodiesOf, failedRequest, fileSize, TRACE_EXAMPLE, TRACE_SHAPE } from "./logs.helpers";
import { t } from "./logsStrings";
import { lastMissingLog } from "./requestsVisit";
import { pageTitle } from "./titles";

const e = strings("logs.failedEmpty", {
  whenOne:
    "By default, pluxy saves logs for recent failures at an account. You can still find a request in All requests without a log.",
  byTrace: "Copy a trace ID from a request on this computer and paste it above.",
  openRequests: "See failed requests",
  openAll: "See all requests",
});

export interface OpenTrace {
  trace: string;
  n: number;
}

interface View {
  title: string;
  fromRequest: boolean;
  trace?: string;
  state: "loading" | "ready" | "missing" | "tooBig" | "failed";
  content?: LogContent;
  error?: string;
}

function LogText(props: { content: string; label: string }) {
  return (
    <section
      class="logs-text"
      data-part="log"
      data-wrap=""
      aria-label={props.label}
      // biome-ignore lint/a11y/noNoninteractiveTabindex: a scrollable region must take focus for the keyboard to scroll it
      tabIndex={0}
    >
      {props.content}
    </section>
  );
}

export function FailedRequests(props: { save: (name: string, content: string) => void; open?: OpenTrace }) {
  const { api, host, unauthorized } = useKit();
  const privacy = usePrivacy();
  const files = useLoad("failedFiles", api.errorLogs);
  const settings = useLoad("settings", api.coreSettings);
  const everyRequest = settings.data?.logs.request_log === true;
  const [field, setField] = useState(props.open?.trace ?? "");
  const [refused, setRefused] = useState(false);
  const [view, setView] = useState<View>();
  const labels = useKnownNames(view?.content);
  const mask = useMemo(() => privacy.masker(labels), [privacy, labels]);
  const mounted = useRef(true);
  const asked = useRef(0);
  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
    };
  }, []);

  const show = async (target: string | ErrorLogFile, fromRequest = false) => {
    const ask = ++asked.current;
    const title = typeof target === "string" ? target : target.name;
    const trace = typeof target === "string" ? target : failedRequest(target.name).trace;
    const start: View = { title: trace ?? title, trace, fromRequest, state: "loading" };
    setRefused(false);
    setView(start);
    const r = typeof target === "string" ? await api.requestLog(target) : await api.errorLog(target.name);
    if (!mounted.current || ask !== asked.current) return;
    if (r.status === 401) return unauthorized();
    if (typeof target === "string" && r.status === 404) lastMissingLog.set(host, target);
    else if (trace && lastMissingLog.get(host) === trace && (r.status === 200 || r.status === 413))
      lastMissingLog.delete(host);
    const failure = problem(r);
    if (failure === undefined && r.body) return setView({ ...start, state: "ready", content: r.body });
    setView({
      ...start,
      state: r.status === 404 ? "missing" : r.status === 413 ? "tooBig" : "failed",
      error: failure,
    });
  };
  const openTrace = (raw: string, fromRequest = false) => {
    const trace = raw.trim();
    if (!TRACE_SHAPE.test(trace)) {
      asked.current++;
      setView(undefined);
      return setRefused(true);
    }
    return show(trace, fromRequest);
  };
  useEffect(() => {
    if (!props.open) return;
    setField(props.open.trace);
    void openTrace(props.open.trace, history.state?.requestLog === traceLogAddress(props.open.trace));
  }, [props.open?.n]);

  const close = () => {
    asked.current++;
    if (view?.fromRequest) return history.back();
    setView(undefined);
  };
  const selected = view?.trace
    ? files.data?.files.find((f) => failedRequest(f.name).trace === view.trace)?.name
    : undefined;
  const text = view?.content ? mask(view.content.content) : "";
  const bodies = bodiesOf(text);
  return (
    <>
      <div class="logs-failed-head">
        <div class="logs-failed-intro">
          <p class="muted">{t("local")}</p>
          {everyRequest && <p class="muted">{t("everyRequest")}</p>}
        </div>
        <form
          class="logs-trace-form"
          onSubmit={(e) => {
            e.preventDefault();
            void openTrace(field);
          }}
        >
          <label class="field" data-part="field">
            <span class="label">{t("traceId")}</span>
            <input
              data-slot="input"
              type="text"
              class="mono"
              value={field}
              aria-invalid={refused ? "true" : undefined}
              onInput={(e) => {
                setField(e.currentTarget.value);
                setRefused(false);
              }}
            />
          </label>
          <Button size="small" type="submit" disabled={field.trim() === ""}>
            {t("open")}
          </Button>
        </form>
      </div>
      {refused && <Notice tone="danger">{t("badTrace", { example: TRACE_EXAMPLE })}</Notice>}
      <MasterDetail
        list={
          <Phases
            load={files}
            loading={t("loadingFailed")}
            failed={{ title: t("listFailed") }}
            isEmpty={(d) => d.files.length === 0}
            empty={
              <EmptyState
                icon="checkCircle"
                question={t(everyRequest ? "findRequest" : "none")}
                sentence={e(everyRequest ? "byTrace" : "whenOne")}
                actions={
                  <>
                    <LinkButton size="small" href={everyRequest ? "#/requests" : "#/requests?failed=1"}>
                      {e(everyRequest ? "openAll" : "openRequests")}
                    </LinkButton>
                    {everyRequest && (
                      <LinkButton size="small" href={requestLogSetting}>
                        {t("settings")}
                      </LinkButton>
                    )}
                  </>
                }
              />
            }
          >
            {(d) => (
              <List<ErrorLogFile>
                label={pageTitle("failedRequests")}
                items={d.files}
                id={(f) => f.name}
                selected={selected}
                onSelect={(name) => {
                  const file = d.files.find((f) => f.name === name);
                  if (file) void show(file);
                }}
                columns={[
                  { label: t("colRequest"), value: (f) => failedRequest(f.name).request, mono: true },
                  {
                    label: t("colTime"),
                    value: (f) => (
                      <span class="logs-time">
                        <Time value={f.modified} mode="exact" />
                      </span>
                    ),
                  },
                  {
                    label: t("colTrace"),
                    value: (f) => {
                      const { trace } = failedRequest(f.name);
                      return trace ? (
                        <span class="logs-trace" title={trace}>
                          {trace}
                        </span>
                      ) : null;
                    },
                    mono: true,
                  },
                  { label: t("colSize"), value: (f) => fileSize(f.size), numeric: true },
                ]}
              />
            )}
          </Phases>
        }
        detail={
          view && (
            <Detail title={view.title} onClose={close}>
              {view.state === "loading" && <Notice tone="muted">{t("opening")}</Notice>}
              {view.state === "failed" && (
                <Notice tone="danger">{t("openFailed", { error: mask(view.error ?? "") })}</Notice>
              )}
              {view.state === "missing" && (
                <>
                  <Notice tone="warn">
                    {t("missing")} <a href={requestLogSetting}>{t("settings")}</a>
                  </Notice>
                  {view.trace && (
                    <div class="actions">
                      {view.fromRequest ? (
                        <Button size="small" icon="arrowLeft" onClick={close}>
                          {t("backRequest")}
                        </Button>
                      ) : (
                        <LinkButton size="small" href={requestHref(view.trace)}>
                          {t("findRequest")}
                        </LinkButton>
                      )}
                      <CopyButton value={view.trace} label={t("copyTrace")} />
                    </div>
                  )}
                </>
              )}
              {view.state === "tooBig" && <Notice tone="warn">{t("tooBig")}</Notice>}
              {view.content && (
                <>
                  <div class="actions">
                    <Button
                      size="small"
                      onClick={() => view.content && props.save(view.content.name, view.content.content)}
                    >
                      {t("download")}
                    </Button>
                    {view.trace && <CopyButton value={view.trace} label={t("copyTrace")} />}
                    {bodies.request !== undefined && (
                      <CopyButton value={bodies.request} label={t("copyRequest")} />
                    )}
                    {bodies.response !== undefined && (
                      <CopyButton value={bodies.response} label={t("copyResponse")} />
                    )}
                  </div>
                  <LogText content={text} label={t("logOf", { trace: view.title })} />
                </>
              )}
            </Detail>
          )
        }
      />
    </>
  );
}

function traceInAddress(): string | undefined {
  const raw = location.hash.startsWith(TRACE_LOG_ADDRESS)
    ? location.hash.slice(TRACE_LOG_ADDRESS.length)
    : "";
  if (!raw) return undefined;
  try {
    return decodeURIComponent(raw);
  } catch {
    return raw;
  }
}

export function FailedRequestsPage() {
  usePageRefresh();
  const privacy = usePrivacy();
  const saved = useSave();
  const save = (name: string, content: string) => saved.save(name, content, "text/plain;charset=utf-8");
  const [open, setOpen] = useState<OpenTrace | undefined>(() => {
    const trace = traceInAddress();
    return trace === undefined ? undefined : { trace, n: 0 };
  });
  useEffect(() => {
    const fromAddress = () => {
      const trace = traceInAddress();
      if (trace !== undefined) setOpen((old) => ({ trace, n: (old?.n ?? 0) + 1 }));
    };
    window.addEventListener("hashchange", fromAddress);
    return () => window.removeEventListener("hashchange", fromAddress);
  }, []);
  return (
    <>
      <PageHead title={pageTitle("failedRequests")} />
      {saved.notice}
      {privacy.on && <Notice tone="muted">{t("hidden")}</Notice>}
      <FailedRequests save={save} open={open} />
    </>
  );
}
