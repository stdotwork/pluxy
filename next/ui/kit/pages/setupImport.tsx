import type { ComponentChildren } from "preact";
import { useEffect, useRef, useState } from "preact/hooks";
import {
  type ImportReport,
  type ImportRow,
  problem,
  type Setup,
  type SetupImport,
  type SetupSwitched,
  type SwitchReport,
  type SwitchStep,
} from "../api";
import type { Reply } from "../host";
import { Icon } from "../icons";
import { providerName } from "../parts";
import { type Masker, usePrivacy } from "../privacy";
import { rich, strings } from "../strings";
import { Badge, Button, Notice, Time, useCopy, useKit } from "../ui";
import { joinNames, kindTitle, providerPicks } from "./setup.helpers";

const t = strings("setupImport", {
  found: {
    one: "Found a CLIProxyAPI setup with {count} account file. pluxy can bring its accounts and settings across; nothing changes until you confirm.",
    other:
      "Found a CLIProxyAPI setup with {count} account files. pluxy can bring its accounts and settings across; nothing changes until you confirm.",
  },
  imported: "Imported a CLIProxyAPI setup {when}.",
  preview: "Preview import",
  importAgain: "Import again",
  would: "Importing would bring across {a}, set {b} differently in pluxy and leave out {c}.",
  willImport: "Will import ({count})",
  setDifferently: "Set differently in pluxy ({count})",
  leftOut: "Left out ({count})",
  importedList: "Imported ({count})",
  importNow: "Import now",
  cancel: "Cancel",
  done: "Imported.",
  needs: "The imported accounts need {names}. They are ticked in step 1.",
  notOffered: {
    one: "This pluxy does not offer {names}, so the accounts that need it cannot be used yet.",
    other: "This pluxy does not offer {names}, so the accounts that need them cannot be used yet.",
  },
  openExtensions: "Open Extensions",
  previewDropped: "Setup looked again, so the preview was cleared. Preview again before importing.",
  notRun: "The import did not run: pluxy has no record of it.",
  close: "Close",
  keep: "To keep it: {how}",
  "refused.400":
    "Could not read the CLIProxyAPI setup: {message}. Fix the file, then try again. Nothing changed.",
  "refused.422": "This setup cannot be imported: {message}. Nothing changed.",
  "refused.409": "This pluxy keeps its settings in config.yaml, which import cannot change. Nothing changed.",
  "refused.404": "This pluxy is too old to import from here.",
  "refused.0.preview": "pluxy did not answer, so nothing was read or changed.",
  "refused.0.import":
    "pluxy did not answer, so it is not known whether the import ran. Press Refresh to see.",
  refusedOther: "pluxy could not import the setup: {message}.",
  tryAgain: "Try again",
  refresh: "Refresh",
  details: "More details",
  "details.404": "Run this where pluxy is installed to import the setup:",
  "details.409":
    "Run this where pluxy is installed to make a config.json, start pluxy on it, then import again:",
  copy: "Copy",
  copied: "Copied",
  copyFailed: "Could not copy. Select the text and copy it yourself.",
  running: {
    one: "CLIProxyAPI is running on this computer at {address}, with {count} account file.",
    other: "CLIProxyAPI is running on this computer at {address}, with {count} account files.",
  },
  runningApp: {
    one: "{app} is running CLIProxyAPI on this computer at {address}, with {count} account file.",
    other: "{app} is running CLIProxyAPI on this computer at {address}, with {count} account files.",
  },
  stopped: {
    one: "Found a CLIProxyAPI setup on this computer, with {count} account file. It is not running.",
    other: "Found a CLIProxyAPI setup on this computer, with {count} account files. It is not running.",
  },
  stillRunning: "CLIProxyAPI still runs at {address}.",
  explainRunning:
    "Switching brings its accounts, keys and settings into pluxy, stops CLIProxyAPI and has pluxy answer at {address} instead, so tools set up for CLIProxyAPI keep working with no change. You see each step before anything changes.",
  explainStopped:
    "Switching brings its accounts, keys and settings into pluxy and has pluxy answer at {address}, where CLIProxyAPI did, so tools set up for CLIProxyAPI keep working with no change. You see each step before anything changes.",
  previewSwitch: "Preview switch",
  onlyImport: "Only import",
  onlyImportWarning:
    "Only importing leaves CLIProxyAPI running. Where both use the same sign-in, both renew it, and one signs the other out.",
  everyAddress: "port {port} on every network address",
  anyPort: "the address it used before",
  "asking.switch": "Checking what switching would do…",
  "asking.back": "Checking what switching back would do…",
  "plan.switch": "Switching to pluxy would do this. Nothing has changed yet.",
  "plan.back": "Switching back would do this. Nothing has changed yet.",
  "running.switch": "Switching… This can take up to half a minute.",
  "running.back": "Switching back…",
  switchNow: "Switch to pluxy",
  switchBack: "Switch back",
  switchBackNow: "Switch back now",
  switched:
    "Switched. pluxy answers at {address}, so tools set up for CLIProxyAPI now reach pluxy with no change.",
  "stopped.switch": "The switch did not finish: “{step}” failed.",
  "stopped.back": "Switching back did not finish: “{step}” failed.",
  startedAgain: "CLIProxyAPI was started again, so tools reach it as before.",
  notStartedAgain: "pluxy could not start CLIProxyAPI again: {detail}. Start it yourself so tools reach it.",
  notStopped: "CLIProxyAPI was not stopped, so tools reach it as before.",
  importKept: "The accounts and settings it brought across stay in pluxy.",
  switchedLine: "pluxy answers at {address} in CLIProxyAPI's place, since {when}.",
  switchedMore:
    "Tools set up for CLIProxyAPI reach pluxy there. Switching back gives the address and the sign-ins back to CLIProxyAPI.",
  switchedBack: "Switched back. pluxy answers at {address}, and {old} is CLIProxyAPI's again.",
  pageMoves: "This page is open at {old}. Once pluxy leaves it, open pluxy at {link}.",
  pageMovesNoLink: "This page is open at {old}, so it stops working once pluxy leaves it.",
  pageMoved: "This page was open at {old}, where pluxy no longer answers. Open pluxy at {link}.",
  pageLost:
    "pluxy no longer answers at this page's address: switching back gave {old} to CLIProxyAPI. Open pluxy at {link}.",
  "lost.switch": "pluxy did not answer, so it is not known whether the switch ran. Press Refresh to see.",
  "lost.back": "pluxy did not answer, so it is not known whether switching back ran. Press Refresh to see.",
  "lost.preview": "pluxy did not answer, so nothing changed.",
  switchDropped:
    "Something changed on this computer, so the preview was cleared. Preview again before switching.",
  "refused.old": "This pluxy is too old to switch from here. Only import still works.",
  nothingChanged: "Nothing changed.",
  checkAgain: "Check again",
  "step.import": "Bring across CLIProxyAPI's accounts, keys and settings",
  "step.install": "Add {name}",
  "status.done": "Done",
  "status.skipped": "Skipped",
  "status.failed": "Failed",
  "status.undone": "Put back",
  broughtDone: "Brought across {a}, set {b} differently in pluxy and left out {c}.",
});

export function importCommand(found: SetupImport): string {
  return `pluxy import cpa ${found.config}${authDir(found) ? ` --auth-dir ${authDir(found)}` : ""}`;
}

function authDir(found: SetupImport): string | undefined {
  return found.accounts > 0 ? found.auth_dir : undefined;
}

export interface Refusal {
  status: number;
  message: string;
  preview: boolean;
}

export function refusalWords(r: Refusal): string {
  const message = r.message.replace(/\.$/, "");
  switch (r.status) {
    case 0:
      return t(r.preview ? "refused.0.preview" : "refused.0.import");
    case 400:
      return t("refused.400", { message });
    case 404:
      return t("refused.404");
    case 409:
      return t("refused.409");
    case 422:
      return t("refused.422", { message });
    default:
      return t("refusedOther", { message });
  }
}

export function importTarget(setup: Setup): SetupImport | undefined {
  const found = setup.found.imports;
  return found.find((i) => i.switched) ?? found.find((i) => i.running) ?? found[0];
}

function scanKey(setup: Setup, found: SetupImport): string {
  return JSON.stringify([
    found.config,
    authDir(found) ?? "",
    found.accounts,
    found.last_import?.at ?? "",
    setup.scanned_at ?? "",
  ]);
}

interface ImportState {
  key: string;
  config: string;
  authDir?: string;
  busy?: "preview" | "import";
  report?: ImportReport;
  done?: boolean;
  refusal?: Refusal;
  lastBefore?: string;
  notRun?: boolean;
  dropped?: boolean;
}

function hasNewerImport(lastBefore: string | undefined, found: SetupImport): boolean {
  return found.last_import !== undefined && found.last_import.at !== lastBefore;
}

function reconcile(state: ImportState | undefined, setup: Setup | undefined): ImportState | undefined {
  if (!state || !setup) return undefined;
  const found = importTarget(setup);
  if (!found || state.config !== found.config || found.switched) return undefined;
  if (state.busy || state.done) return state;
  if (hasNewerImport(state.lastBefore, found)) return undefined;
  if (state.report) {
    const key = scanKey(setup, found);
    if (state.key === key) return state;
    return { key, config: found.config, dropped: true, lastBefore: found.last_import?.at };
  }
  return state;
}

function Code(props: { value: string }) {
  const { state, copy } = useCopy(props.value);
  return (
    <div class="setup-code">
      {/* biome-ignore lint/a11y/noNoninteractiveTabindex: a long line scrolls sideways, and keys must reach it */}
      <pre tabIndex={0}>{props.value}</pre>
      <div class="actions">
        <Button onClick={copy}>{state === "copied" ? t("copied") : t("copy")}</Button>
      </div>
      {state === "failed" && <Notice tone="danger">{t("copyFailed")}</Notice>}
    </div>
  );
}

function ReportList(props: { title: string; rows: ImportRow[]; mask: Masker }) {
  const p = usePrivacy();
  const { mask } = props;
  if (props.rows.length === 0) return null;
  return (
    <details class="setup-report-list">
      <summary>{props.title}</summary>
      <ul class="setup-report-rows">
        {props.rows.map((row) => (
          <li key={`${row.what}/${row.name ?? ""}`}>
            <span class="mono">{[mask(row.what), p.id(row.name)].filter(Boolean).join(" ")}</span>
            {row.why && <span class="muted">{mask(row.why)}</span>}
            {row.keep_with && <span class="muted">{t("keep", { how: mask(row.keep_with) })}</span>}
          </li>
        ))}
      </ul>
    </details>
  );
}

function reportIdentities(report: ImportReport): string[] {
  const names = [...report.brought, ...report.changed, ...report.not_brought].flatMap((row) =>
    row.name ? [row.name, row.name.replace(/\.[A-Za-z0-9]+$/, "")] : [],
  );
  return [...new Set(names)];
}

function Report(props: { report: ImportReport; done?: boolean }) {
  const { report } = props;
  const p = usePrivacy();
  const mask = p.masker(reportIdentities(report));
  return (
    <div class="setup-report" data-part="setup-report" data-state={props.done ? "done" : "preview"}>
      <p role="status">
        {props.done
          ? t("done")
          : t("would", { a: report.brought.length, b: report.changed.length, c: report.not_brought.length })}
      </p>
      <ReportList
        title={t(props.done ? "importedList" : "willImport", { count: report.brought.length })}
        rows={report.brought}
        mask={mask}
      />
      <ReportList
        title={t("setDifferently", { count: report.changed.length })}
        rows={report.changed}
        mask={mask}
      />
      <ReportList
        title={t("leftOut", { count: report.not_brought.length })}
        rows={report.not_brought}
        mask={mask}
      />
    </div>
  );
}

const EVERY_HOST = new Set(["", "0.0.0.0", "::"]);

function splitAddress(address: string): { host: string; port: string } | undefined {
  const m = /^(?:\[([^\]]*)\]|([^:]*)):(\d+)$/.exec(address.trim());
  if (!m?.[3]) return undefined;
  return { host: m[1] ?? m[2] ?? "", port: m[3] };
}

export function addressWords(address: string): string {
  const parts = splitAddress(address);
  if (parts?.port === "0") return t("anyPort");
  return parts && EVERY_HOST.has(parts.host) ? t("everyAddress", { port: parts.port }) : address;
}

const isLoopback = (host: string) => host === "localhost" || host === "::1" || /^127\./.test(host);

function pageUrl(origin: string | undefined): URL | undefined {
  if (!origin) return undefined;
  try {
    return new URL(origin);
  } catch {
    return undefined;
  }
}

export function servesPage(origin: string | undefined, address: string): boolean {
  const url = pageUrl(origin);
  const parts = splitAddress(address);
  if (!url || !parts) return false;
  const port = url.port || (url.protocol === "https:" ? "443" : "80");
  if (port !== parts.port) return false;
  const host = url.hostname.replace(/^\[|\]$/g, "").toLowerCase();
  const want = parts.host.toLowerCase();
  return EVERY_HOST.has(want) || host === want || (isLoopback(host) && isLoopback(want));
}

export function panelAt(origin: string | undefined, address: string): string | undefined {
  const url = pageUrl(origin);
  const parts = splitAddress(address);
  if (!url || !parts || parts.port === "0") return undefined;
  const host = EVERY_HOST.has(parts.host)
    ? url.hostname
    : parts.host.includes(":")
      ? `[${parts.host}]`
      : parts.host;
  return `${url.protocol}//${host}:${parts.port}/panel/`;
}

function sentence(message: string): string {
  const m = message.trim().replace(/\.$/, "");
  return `${/^pluxy\b/.test(m) ? m : m.charAt(0).toUpperCase() + m.slice(1)}.`;
}

export function switchRefusalWords(r: Refusal): string {
  if (r.status === 0) return t("lost.preview");
  if (r.status === 404) return t("refused.old");
  if (r.status >= 400 && r.status < 500) return `${sentence(r.message)} ${t("nothingChanged")}`;
  return sentence(r.message);
}

export function stepTitle(step: SwitchStep): string {
  if (step.what === "import") return t("step.import");
  const install = /^install (\S+)$/.exec(step.what);
  if (install?.[1]) return t("step.install", { name: providerName(install[1]) });
  return step.what.charAt(0).toUpperCase() + step.what.slice(1);
}

const STATUS_WORD = {
  skipped: ["status.skipped", "muted"],
  failed: ["status.failed", "danger"],
  undone: ["status.undone", "info"],
} as const;

function stepDetail(step: SwitchStep, report: SwitchReport): string | undefined {
  const imp = report.import;
  if (step.what !== "import" || !imp) return step.detail;
  const counts = { a: imp.brought.length, b: imp.changed.length, c: imp.not_brought.length };
  return report.dry_run ? t("would", counts) : t("broughtDone", counts);
}

function switchIdentities(report: SwitchReport): string[] {
  const listed = report.steps
    .filter((s) => s.what.includes("account") && s.detail)
    .flatMap((s) => (s.detail ?? "").split(":")[0]?.split(",") ?? [])
    .map((id) => id.trim())
    .filter(Boolean);
  return [...new Set([...(report.import ? reportIdentities(report.import) : []), ...listed])];
}

function ImportLists(props: { report: ImportReport; done: boolean; mask: Masker }) {
  const { report, done, mask } = props;
  return (
    <>
      <ReportList
        title={t(done ? "importedList" : "willImport", { count: report.brought.length })}
        rows={report.brought}
        mask={mask}
      />
      <ReportList
        title={t("setDifferently", { count: report.changed.length })}
        rows={report.changed}
        mask={mask}
      />
      <ReportList
        title={t("leftOut", { count: report.not_brought.length })}
        rows={report.not_brought}
        mask={mask}
      />
    </>
  );
}

function Steps(props: { report: SwitchReport }) {
  const { report } = props;
  const p = usePrivacy();
  const mask = p.masker(switchIdentities(report));
  return (
    <ol class="setup-switch-steps">
      {report.steps.map((step, i) => {
        const detail = stepDetail(step, report);
        const word = step.status === "would" || step.status === "done" ? undefined : STATUS_WORD[step.status];
        return (
          <li key={`${i}/${step.what}`} data-status={step.status}>
            <span class="setup-switch-mark" aria-hidden="true">
              {step.status === "done" || step.status === "undone" ? (
                <Icon name="check" size={12} />
              ) : step.status === "failed" ? (
                <Icon name="close" size={12} />
              ) : null}
            </span>
            <div class="setup-switch-step">
              <span class="setup-switch-what">
                {mask(stepTitle(step))}
                {step.status === "done" && <span class="sr-only"> ({t("status.done")})</span>}
                {word && <Badge tone={word[1]}>{t(word[0])}</Badge>}
              </span>
              {detail && <span class="muted">{mask(detail)}</span>}
              {step.what === "import" && report.import && (
                <ImportLists report={report.import} done={!report.dry_run} mask={mask} />
              )}
            </div>
          </li>
        );
      })}
    </ol>
  );
}

function Advice(props: { lines: string[] }) {
  return (
    <>
      {props.lines.map((line) => (
        <Notice key={line} tone="info">
          {line}
        </Notice>
      ))}
    </>
  );
}

type Side = "switch" | "back";

interface Target {
  config: string;
  authDir?: string;
}

type Flow =
  | { kind: "asking"; side: Side; key: string }
  | {
      kind: "plan" | "running";
      side: Side;
      key: string;
      target: Target;
      report: SwitchReport;
      left?: SetupSwitched;
    }
  | { kind: "result"; side: Side; report: SwitchReport; left?: SetupSwitched }
  | { kind: "refused"; side: Side; key: string; refusal: Refusal }
  | { kind: "lost"; side: Side; left?: SetupSwitched }
  | { kind: "dropped"; side: Side };

function flowKey(side: Side, found: SetupImport): string {
  if (side === "back") return JSON.stringify([found.config, found.switched?.at ?? ""]);
  return JSON.stringify([
    found.config,
    authDir(found) ?? "",
    found.accounts,
    found.address ?? "",
    found.running?.pid ?? 0,
    found.switched?.at ?? "",
    found.last_import?.at ?? "",
  ]);
}

function reconcileFlow(flow: Flow | undefined, setup: Setup | undefined): Flow | undefined {
  if (!flow || !setup) return flow;
  switch (flow.kind) {
    case "asking":
    case "running":
    case "result":
    case "lost":
      return flow;
    case "plan":
    case "refused":
    case "dropped": {
      const found = importTarget(setup);
      if (!found || (flow.side === "switch") === (found.switched !== undefined)) return undefined;
      if (flow.kind === "dropped" || flowKey(flow.side, found) === flow.key) return flow;
      return flow.kind === "plan" ? { kind: "dropped", side: flow.side } : undefined;
    }
    default: {
      const exhaustive: never = flow;
      return exhaustive;
    }
  }
}

function failedStep(report: SwitchReport): SwitchStep | undefined {
  return report.steps.find((s) => s.status === "failed");
}

function SwitchOutcome(props: { report: SwitchReport; found: SetupImport }) {
  const { report, found } = props;
  const failed = failedStep(report);
  if (report.done || !failed) {
    return <Notice tone="ok">{t("switched", { address: addressWords(report.address) })}</Notice>;
  }
  const again = report.steps.find((s) => s.what === "start CLIProxyAPI again");
  const stopped = report.steps.some((s) => s.what === "stop CLIProxyAPI" && s.status === "done");
  const imported = report.steps.some((s) => s.what === "import" && s.status === "done");
  return (
    <>
      <Notice tone="danger">{t("stopped.switch", { step: stepTitle(failed) })}</Notice>
      {again?.status === "undone" && <p>{t("startedAgain")}</p>}
      {again?.status === "failed" && (
        <Notice tone="danger">
          {t("notStartedAgain", { detail: (again.detail ?? "").replace(/\.$/, "") })}
        </Notice>
      )}
      {again?.status === "skipped" && again.detail && <Notice tone="warn">{sentence(again.detail)}</Notice>}
      {!again && !stopped && found.running && <p>{t("notStopped")}</p>}
      {imported && <p class="muted">{t("importKept")}</p>}
    </>
  );
}

function BackOutcome(props: { report: SwitchReport; left?: SetupSwitched; origin?: string }) {
  const { report, left } = props;
  const failed = failedStep(report);
  if (!report.done && failed) {
    return <Notice tone="danger">{t("stopped.back", { step: stepTitle(failed) })}</Notice>;
  }
  const link = panelAt(props.origin, report.address);
  return (
    <>
      <Notice tone="ok">
        {t("switchedBack", {
          address: addressWords(report.address),
          old: left ? addressWords(left.address) : "",
        })}
      </Notice>
      {left && link && servesPage(props.origin, left.address) && (
        <Notice tone="warn">
          {rich(t("pageMoved"), { old: addressWords(left.address), link: <a href={link}>{link}</a> })}
        </Notice>
      )}
    </>
  );
}

export function useImportLine(props: {
  setup?: Setup;
  onImported: (report: ImportReport) => void;
  onSwitched: () => void;
  onRescan: () => Promise<Setup | undefined>;
}) {
  const { api, host, unauthorized } = useKit();
  const [state, setState] = useState<ImportState>();
  const [flow, setFlow] = useState<Flow>();
  const latest = useRef(props.setup);
  latest.current = props.setup;
  const onImported = useRef(props.onImported);
  onImported.current = props.onImported;
  const onSwitched = useRef(props.onSwitched);
  onSwitched.current = props.onSwitched;
  const busy = useRef(false);
  const [rescanning, setRescanning] = useState(false);

  const mine = reconcile(state, props.setup);
  useEffect(() => {
    if (mine !== state) {
      setState((cur) => (cur === state ? mine : reconcile(cur, props.setup)));
    }
  }, [mine, props.setup, state]);
  const shown = reconcileFlow(flow, props.setup);
  useEffect(() => {
    if (shown !== flow) {
      setFlow((cur) => (cur === flow ? shown : reconcileFlow(cur, props.setup)));
    }
  }, [shown, props.setup, flow]);

  const setup = props.setup;
  const found = setup && importTarget(setup);
  if (!setup || !found) return null;

  const run = async (preview: boolean, from: Setup = setup) => {
    const target = importTarget(from);
    if (busy.current || !target) return;
    const key = scanKey(from, target);
    if (!preview && (!mine?.report || mine.done || mine.key !== key)) return;
    const sent = preview
      ? { key, config: target.config, authDir: authDir(target) }
      : { key: mine?.key ?? "", config: mine?.config ?? "", authDir: mine?.authDir };
    const lastBefore = target.last_import?.at;
    busy.current = true;
    setFlow(undefined);
    setState({
      ...sent,
      report: preview ? undefined : mine?.report,
      busy: preview ? "preview" : "import",
      lastBefore,
    });
    const reply: Reply<ImportReport> = await api.importSetup(sent.config, sent.authDir, preview);
    busy.current = false;
    if (reply.status === 401) return unauthorized();
    const current = latest.current;
    const currentFound = current && importTarget(current);
    if (!reply.body || reply.status >= 300) {
      if (!currentFound || currentFound.config !== sent.config || hasNewerImport(lastBefore, currentFound)) {
        return setState(undefined);
      }
      return setState({
        ...sent,
        refusal: { status: reply.status, message: reply.error?.message ?? problem(reply) ?? "", preview },
        lastBefore,
      });
    }
    if (!preview) {
      onImported.current(reply.body);
      if (!currentFound || currentFound.config !== sent.config) return setState(undefined);
      return setState({ ...sent, report: reply.body, done: true, lastBefore });
    }
    if (
      !current ||
      !currentFound ||
      currentFound.config !== sent.config ||
      hasNewerImport(lastBefore, currentFound)
    ) {
      return setState(undefined);
    }
    const currentKey = scanKey(current, currentFound);
    if (currentKey !== sent.key) {
      return setState({
        key: currentKey,
        config: currentFound.config,
        dropped: true,
        lastBefore: currentFound.last_import?.at,
      });
    }
    setState({ ...sent, report: reply.body, done: false, lastBefore });
  };
  const again = async () => {
    setRescanning(true);
    const fresh = await props.onRescan();
    setRescanning(false);
    if (fresh) await run(true, fresh);
  };
  const refresh = async () => {
    const lastBefore = mine?.lastBefore;
    setRescanning(true);
    const fresh = await props.onRescan();
    setRescanning(false);
    if (!fresh) return;
    const target = importTarget(fresh);
    if (!target || hasNewerImport(lastBefore, target)) {
      return setState(undefined);
    }
    setState({
      key: scanKey(fresh, target),
      config: target.config,
      authDir: authDir(target),
      notRun: true,
      lastBefore: target.last_import?.at,
    });
  };

  const ask = async (side: Side, from: Setup = setup) => {
    const target = importTarget(from);
    if (busy.current || !target) return;
    const key = flowKey(side, target);
    const sent: Target = { config: target.config, authDir: authDir(target) };
    const left = target.switched;
    busy.current = true;
    setState(undefined);
    setFlow({ kind: "asking", side, key });
    const reply =
      side === "switch" ? await api.switchSetup(sent.config, sent.authDir, true) : await api.switchBack(true);
    busy.current = false;
    if (reply.status === 401) return unauthorized();
    if (!reply.body || reply.status >= 300) {
      const message = reply.error?.message ?? problem(reply) ?? "";
      return setFlow({
        kind: "refused",
        side,
        key,
        refusal: { status: reply.status, message, preview: true },
      });
    }
    const now = latest.current && importTarget(latest.current);
    if (!now || flowKey(side, now) !== key) return setFlow({ kind: "dropped", side });
    setFlow({ kind: "plan", side, key, target: sent, report: reply.body, left });
  };
  const commit = async () => {
    if (busy.current || shown?.kind !== "plan") return;
    const plan = shown;
    busy.current = true;
    setFlow({ ...plan, kind: "running" });
    const reply =
      plan.side === "switch"
        ? await api.switchSetup(plan.target.config, plan.target.authDir, false)
        : await api.switchBack(false);
    busy.current = false;
    if (reply.status === 401) return unauthorized();
    if (reply.status === 0) {
      setFlow({ kind: "lost", side: plan.side, left: plan.left });
    } else if (!reply.body || reply.status >= 300) {
      const message = reply.error?.message ?? problem(reply) ?? "";
      setFlow({
        kind: "refused",
        side: plan.side,
        key: plan.key,
        refusal: { status: reply.status, message, preview: false },
      });
    } else {
      setFlow({ kind: "result", side: plan.side, report: reply.body, left: plan.left });
    }
    onSwitched.current();
  };
  const checkAgain = async (side: Side) => {
    setRescanning(true);
    const fresh = await props.onRescan();
    setRescanning(false);
    if (!fresh) return;
    const target = importTarget(fresh);
    if (!target) return setFlow(undefined);
    if ((side === "switch") === (target.switched !== undefined)) return setFlow(undefined);
    await ask(side, fresh);
  };
  const lookAgain = async () => {
    setRescanning(true);
    await props.onRescan();
    setRescanning(false);
    setFlow(undefined);
  };

  const canSwitch = found.address !== undefined;
  const last = !mine || mine.dropped ? found.last_import : undefined;
  const refusal = mine?.refusal;
  const offered = new Set(providerPicks(setup).map((pick) => pick.id));
  const needs = mine?.done ? (mine.report?.needs ?? []) : [];
  const ticked = needs.flatMap((need) => {
    const pick = setup.picks.find((p) => p.id === need.pick && offered.has(p.id));
    return pick ? [kindTitle(pick)] : [];
  });
  const missing = needs.filter((need) => !offered.has(need.pick)).map((need) => providerName(need.pick));
  const path = (
    <span class="setup-import-path mono muted" title={found.config}>
      {found.config}
    </span>
  );

  if (shown) {
    return (
      <section
        class="setup-import"
        data-part="setup-import"
        data-state={`${shown.side}-${shown.kind === "result" && !shown.report.done ? "failed" : shown.kind}`}
      >
        <SwitchFlow
          flow={shown}
          found={found}
          origin={host.address}
          rescanning={rescanning}
          onAsk={ask}
          onCommit={commit}
          onCheckAgain={checkAgain}
          onLookAgain={lookAgain}
          onClose={() => setFlow(undefined)}
        />
      </section>
    );
  }

  if (found.switched && !mine) {
    const switched = found.switched;
    return (
      <section class="setup-import" data-part="setup-import" data-state="switched">
        <div class="setup-import-line">
          <div class="setup-import-text">
            <p class="setup-import-title">
              {rich(t("switchedLine"), {
                address: addressWords(switched.address),
                when: <Time value={switched.at} mode="exact" />,
              })}
            </p>
            <p class="muted">{t("switchedMore")}</p>
          </div>
          <div class="actions">
            <Button onClick={() => ask("back")}>{t("switchBack")}</Button>
          </div>
        </div>
      </section>
    );
  }

  const address = addressWords(found.address ?? "");
  const headline = last ? (
    <>
      {rich(t("imported"), { when: <Time value={last.at} /> })}
      {canSwitch && found.running && <> {t("stillRunning", { address })}</>}
    </>
  ) : !canSwitch ? (
    t("found", { count: found.accounts })
  ) : found.running?.app ? (
    t("runningApp", { app: found.running.app, address, count: found.accounts })
  ) : found.running ? (
    t("running", { address, count: found.accounts })
  ) : (
    t("stopped", { count: found.accounts })
  );
  const idle = !mine?.report && !mine?.done;
  return (
    <section
      class="setup-import"
      data-part="setup-import"
      data-state={mine?.done ? "done" : mine?.report ? "preview" : last ? "imported" : "found"}
    >
      {!mine?.done && (
        <div class="setup-import-line">
          {canSwitch ? (
            <div class="setup-import-text">
              <p class="setup-import-title">{headline}</p>
              {idle && (
                <p class="muted">{t(found.running ? "explainRunning" : "explainStopped", { address })}</p>
              )}
              {path}
            </div>
          ) : (
            <p>
              {headline} {path}
            </p>
          )}
          {idle && (
            <div class="actions">
              {canSwitch && (
                <Button variant="primary" disabled={mine?.busy !== undefined} onClick={() => ask("switch")}>
                  {t("previewSwitch")}
                </Button>
              )}
              <Button
                busy={mine?.busy === "preview"}
                disabled={mine?.busy !== undefined}
                onClick={() => run(true)}
              >
                {last ? t("importAgain") : canSwitch ? t("onlyImport") : t("preview")}
              </Button>
            </div>
          )}
        </div>
      )}
      {mine?.dropped && <Notice tone="warn">{t("previewDropped")}</Notice>}
      {mine?.notRun && <Notice tone="warn">{t("notRun")}</Notice>}
      {refusal && (
        <div class="setup-import-refusal">
          <Notice tone="danger">{refusalWords(refusal)}</Notice>
          {(refusal.status === 400 || (refusal.status === 0 && !refusal.preview)) && (
            <div class="actions">
              <Button
                busy={rescanning}
                disabled={rescanning}
                onClick={refusal.status === 400 ? again : refresh}
              >
                {refusal.status === 400 ? t("tryAgain") : t("refresh")}
              </Button>
            </div>
          )}
          {(refusal.status === 404 || refusal.status === 409) && (
            <details class="setup-import-details">
              <summary>{t("details")}</summary>
              <p class="muted">{t(refusal.status === 404 ? "details.404" : "details.409")}</p>
              <Code value={refusal.status === 404 ? importCommand(found) : "pluxy init"} />
            </details>
          )}
        </div>
      )}
      {mine?.report && canSwitch && found.running && !mine.done && (
        <Notice tone="warn">{t("onlyImportWarning")}</Notice>
      )}
      {mine?.report && <Report report={mine.report} done={mine.done} />}
      {ticked.length > 0 && <p>{t("needs", { names: joinNames(ticked) })}</p>}
      {missing.length > 0 && (
        <p>
          {t("notOffered", { count: missing.length, names: joinNames(missing) })}{" "}
          <a href="#/extensions">{t("openExtensions")}</a>
        </p>
      )}
      {mine?.report && !mine.done && (
        <div class="actions">
          <Button
            variant="primary"
            busy={mine.busy === "import"}
            disabled={mine.busy !== undefined}
            onClick={() => run(false)}
          >
            {t("importNow")}
          </Button>
          <Button variant="quiet" disabled={mine.busy !== undefined} onClick={() => setState(undefined)}>
            {t("cancel")}
          </Button>
        </div>
      )}
      {mine?.done && (
        <div class="actions">
          <Button onClick={() => setState(undefined)}>{t("close")}</Button>
        </div>
      )}
    </section>
  );
}

function SwitchFlow(props: {
  flow: Flow;
  found: SetupImport;
  origin?: string;
  rescanning: boolean;
  onAsk: (side: Side) => unknown;
  onCommit: () => unknown;
  onCheckAgain: (side: Side) => unknown;
  onLookAgain: () => unknown;
  onClose: () => void;
}) {
  const { flow, found, origin } = props;
  const back = flow.side === "back";
  const close = <Button onClick={props.onClose}>{t("close")}</Button>;
  const actions = (children: ComponentChildren) => <div class="actions">{children}</div>;
  switch (flow.kind) {
    case "asking":
      return (
        <p class="setup-import-title" role="status" aria-busy="true">
          {t(back ? "asking.back" : "asking.switch")}
        </p>
      );
    case "plan":
    case "running": {
      const running = flow.kind === "running";
      const left = flow.left;
      const link = left && panelAt(origin, left.before);
      return (
        <>
          <p class="setup-import-title" role="status">
            {running ? t(back ? "running.back" : "running.switch") : t(back ? "plan.back" : "plan.switch")}
          </p>
          <Steps report={flow.report} />
          <Advice lines={flow.report.advice} />
          {back && left && servesPage(origin, left.address) && (
            <Notice tone="warn">
              {link
                ? rich(t("pageMoves"), { old: addressWords(left.address), link: <a href={link}>{link}</a> })
                : t("pageMovesNoLink", { old: addressWords(left.address) })}
            </Notice>
          )}
          {actions(
            <>
              <Button variant="primary" busy={running} disabled={running} onClick={props.onCommit}>
                {back ? t("switchBackNow") : t("switchNow")}
              </Button>
              <Button variant="quiet" disabled={running} onClick={props.onClose}>
                {t("cancel")}
              </Button>
            </>,
          )}
        </>
      );
    }
    case "result": {
      const failed = !flow.report.done && failedStep(flow.report) !== undefined;
      return (
        <>
          {back ? (
            <BackOutcome report={flow.report} left={flow.left} origin={origin} />
          ) : (
            <SwitchOutcome report={flow.report} found={found} />
          )}
          <Steps report={flow.report} />
          <Advice lines={flow.report.advice} />
          {actions(
            <>
              {failed && !back && (
                <Button variant="primary" onClick={() => props.onAsk("switch")}>
                  {t("tryAgain")}
                </Button>
              )}
              {close}
            </>,
          )}
        </>
      );
    }
    case "refused":
      return (
        <>
          <Notice tone="danger">{switchRefusalWords(flow.refusal)}</Notice>
          {actions(
            <>
              {flow.refusal.status !== 404 && (
                <Button
                  variant="primary"
                  busy={props.rescanning}
                  disabled={props.rescanning}
                  onClick={() => props.onCheckAgain(flow.side)}
                >
                  {flow.refusal.status === 0 ? t("tryAgain") : t("checkAgain")}
                </Button>
              )}
              <Button variant="quiet" onClick={props.onClose}>
                {t("cancel")}
              </Button>
            </>,
          )}
        </>
      );
    case "lost": {
      const left = flow.left;
      const link = back && left ? panelAt(origin, left.before) : undefined;
      if (left && link && servesPage(origin, left.address)) {
        return (
          <Notice tone="warn">
            {rich(t("pageLost"), { old: addressWords(left.address), link: <a href={link}>{link}</a> })}
          </Notice>
        );
      }
      return (
        <>
          <Notice tone="danger">{t(back ? "lost.back" : "lost.switch")}</Notice>
          {actions(
            <Button busy={props.rescanning} disabled={props.rescanning} onClick={props.onLookAgain}>
              {t("refresh")}
            </Button>,
          )}
        </>
      );
    }
    case "dropped":
      return (
        <>
          <Notice tone="warn">{t("switchDropped")}</Notice>
          {actions(
            <>
              <Button variant="primary" onClick={() => props.onAsk(flow.side)}>
                {back ? t("switchBack") : t("previewSwitch")}
              </Button>
              <Button variant="quiet" onClick={props.onClose}>
                {t("cancel")}
              </Button>
            </>,
          )}
        </>
      );
    default: {
      const exhaustive: never = flow;
      return exhaustive;
    }
  }
}
