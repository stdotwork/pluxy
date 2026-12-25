import type { ComponentChildren } from "preact";
import { useEffect, useId, useRef, useState } from "preact/hooks";
import {
  type Api,
  type ImportReport,
  type ImportRow,
  problem,
  type SwitchStep as ReportStep,
  type Setup,
  type SetupImport,
  type SetupSwitched,
  type SwitchReport,
} from "../api";
import { Button } from "../base";
import type { Reply } from "../host";
import { Icon } from "../icons";
import { providerName } from "../parts";
import { type Masker, usePrivacy } from "../privacy";
import { rich, strings } from "../strings";
import { Badge, Notice, useCopy, useKit } from "../ui";
import { cpaFound, joinNames, kindTitle, onComputer, providerPicks, settleApply } from "./setup.helpers";
import {
  type Across,
  across,
  addressWords,
  asWords,
  authDir,
  importCommand,
  localTime,
  needCounts,
  panelAt,
  type Refusal,
  refusalWords,
  rowKind,
  sentence,
  servesPage,
  switchRefusalWords,
} from "./setupImport";
import { type SetupNav, StepScreen, useSetupState } from "./setupStep";

const t = strings("setupSwitch", {
  title: "Switch from CLIProxyAPI?",
  leadHere: {
    one: "CLIProxyAPI is another program that does the same job as pluxy. It is set up on this computer, with {count} account.",
    other:
      "CLIProxyAPI is another program that does the same job as pluxy. It is set up on this computer, with {count} accounts.",
  },
  leadThere: {
    one: "CLIProxyAPI is another program that does the same job as pluxy. It is set up on the computer pluxy runs on, with {count} account.",
    other:
      "CLIProxyAPI is another program that does the same job as pluxy. It is set up on the computer pluxy runs on, with {count} accounts.",
  },
  running: "It is running now, at {address}.",
  runningApp: "{app} is running it now, at {address}.",
  notRunning: "It is not running right now.",
  copiedBefore: "You copied its accounts, keys and settings on {when}.",
  choose: "What should happen?",
  usual: "Usual choice",
  "card.switch": "Switch to pluxy",
  "card.switch.running":
    "pluxy brings across its accounts, keys and settings, stops CLIProxyAPI and answers at {address} instead. Tools set up for CLIProxyAPI keep working with no change. You can switch back.",
  "card.switch.stopped":
    "pluxy brings across its accounts, keys and settings and answers at {address}, where CLIProxyAPI did. Tools set up for CLIProxyAPI keep working with no change. You can switch back.",
  "card.copy": "Only copy its accounts",
  "card.copy.alone": "Copy its accounts",
  "card.copy.running":
    "CLIProxyAPI keeps running as it is. pluxy gets copies of its accounts, keys and settings. Where both use the same sign-in, both renew it, and one signs the other out.",
  "card.copy.stopped":
    "CLIProxyAPI is not running and is not changed. pluxy gets copies of its accounts, keys and settings. If you start it later, where both use the same sign-in, both renew it, and one signs the other out.",
  "asking.switch": "Checking what switching would do…",
  "asking.copy": "Checking what copying would do…",
  "asking.back": "Checking what switching back would do…",
  previewLead: "Nothing changes until you press “{button}”.",
  happens: "What happens",
  across: "What comes across",
  acrossDone: "What came across",
  copyKept: "CLIProxyAPI is not stopped or changed.",
  "signIns.one": { one: "{count} {provider} sign-in", other: "{count} {provider} sign-ins" },
  "signIns.many": "{count} sign-ins ({list})",
  "apiKeys.one": { one: "{count} {provider} API key", other: "{count} {provider} API keys" },
  "apiKeys.many": "{count} API keys ({list})",
  clientKeys: {
    one: "{count} key your tools use to connect to pluxy",
    other: "{count} keys your tools use to connect to pluxy",
  },
  settings: { one: "{count} setting", other: "{count} settings" },
  leftOut: {
    one: "{count} item is left out. The full list says why.",
    other: "{count} items are left out. The full list says why.",
  },
  nothingAcross: "Nothing to bring across.",
  every: "Show every setting ({count})",
  "group.brought": "Brought across ({count})",
  "group.changed": "Set differently in pluxy ({count})",
  "group.left": "Left out ({count})",
  "row.signIn": "Sign-in file {name}",
  "row.apiKey": "API key",
  "row.apiKeyNamed": "API key “{name}”",
  "row.clientKeys": "Keys your tools use",
  keep: "To keep it: {how}",
  copyWarn:
    "CLIProxyAPI is still running. Where it and pluxy use the same sign-in, both renew it, and one signs the other out.",
  "step.import": "Bring across its accounts, keys and settings",
  "step.copy": "Copy its accounts, keys and settings into pluxy",
  "step.install": "Add {name}",
  needWhy: { one: "{what} uses it", other: "{what} use it" },
  "step.stop": "Stop CLIProxyAPI",
  "step.stop.login": "It also no longer starts when you sign in to this computer.",
  "step.answer": "pluxy answers at {address}, where CLIProxyAPI did",
  "step.turnOn": "Turn back on the accounts an earlier switch back turned off",
  "step.back.move": "CLIProxyAPI answers at {old} again; pluxy moves to {to}",
  "step.back.moved": "pluxy answers at {address} again",
  "step.back.off": {
    one: "Turn off {count} account in pluxy that shares a sign-in with CLIProxyAPI",
    other: "Turn off {count} accounts in pluxy that share a sign-in with CLIProxyAPI",
  },
  "step.back.offAny": "Turn off the accounts in pluxy that share a sign-in with CLIProxyAPI",
  "step.back.offWhy": "They stay in pluxy, only switched off, so the two never renew the same sign-in.",
  "step.back.hand": "Give CLIProxyAPI the newest sign-ins pluxy has renewed",
  "step.back.start": "Start CLIProxyAPI again",
  "step.back.login": "Let CLIProxyAPI start when you sign in to this computer again",
  "step.record": "Remember the switch",
  "step.forget": "Forget the switch",
  "status.done": "Done",
  "status.skipped": "Skipped",
  "status.failed": "Failed",
  "status.undone": "Put back",
  "working.switch": "Switching… This can take up to half a minute.",
  "working.copy": "Copying…",
  "working.back": "Switching back… This can take up to half a minute.",
  "button.switch": "Switch now",
  "button.copy": "Copy now",
  "button.back": "Switch back now",
  "title.switched": "pluxy has taken over from CLIProxyAPI",
  switchedLine:
    "Since {when}, pluxy answers at {address} in CLIProxyAPI's place, so tools set up for CLIProxyAPI reach pluxy with no change.",
  switchBack: "Switch back",
  switchBackAbout: "Switching back gives CLIProxyAPI its address and its sign-ins again.",
  "title.back": "Switch back to CLIProxyAPI?",
  backKept: "All other accounts, keys and settings stay in pluxy as they are.",
  "title.done.switch": "Switched to pluxy",
  "title.done.copy": "Copied",
  "title.done.back": "Switched back",
  "title.failed.switch": "The switch did not finish",
  "title.failed.copy": "The copy did not finish",
  "title.failed.back": "Switching back did not finish",
  doneSwitch:
    "pluxy now answers at {address}, where CLIProxyAPI did. Tools set up for CLIProxyAPI reach pluxy with no change.",
  doneSwitchElsewhere: "pluxy now answers at {address}.",
  doneCopy: "pluxy now has copies of CLIProxyAPI's accounts, keys and settings. CLIProxyAPI is as it was.",
  doneBack: "CLIProxyAPI answers at {old} again; pluxy moves to {to}.",
  doneBackNoOld: "pluxy answers at {to}.",
  backStarted: "CLIProxyAPI is running again.",
  backAlreadyRuns: "CLIProxyAPI is already running.",
  backNotStarted: "CLIProxyAPI was not running when pluxy took over, so pluxy did not start it.",
  backOff: {
    one: "{count} account that shares a sign-in with CLIProxyAPI is now off in pluxy, so the two never renew the same sign-in. It is still in pluxy: switching to pluxy again turns it back on.",
    other:
      "{count} accounts that share a sign-in with CLIProxyAPI are now off in pluxy, so the two never renew the same sign-in. They are still in pluxy: switching to pluxy again turns them back on.",
  },
  needLine: { one: "{what} uses {name}.", other: "{what} use {name}." },
  needSignIns: { one: "{count} sign-in", other: "{count} sign-ins" },
  needKeys: { one: "{count} API key", other: "{count} API keys" },
  needAccounts: { one: "{count} account", other: "{count} accounts" },
  notReady:
    "pluxy could not turn on {name}, so its accounts take no requests yet. Turn it on in the next step.",
  notOffered: {
    one: "This pluxy does not offer {names}, so the accounts that need it cannot be used yet.",
    other: "This pluxy does not offer {names}, so the accounts that need them cannot be used yet.",
  },
  openExtensions: "Open Extensions",
  failedStep: "“{step}” failed.",
  startedAgain: "CLIProxyAPI was started again, so tools reach it as before.",
  notStartedAgain: "pluxy could not start CLIProxyAPI again: {detail}. Start it yourself so tools reach it.",
  notStopped: "CLIProxyAPI was not stopped, so tools reach it as before.",
  importKept: "The accounts and settings it brought across stay in pluxy.",
  tryAgain: "Try again",
  checkAgain: "Check again",
  previewAgain: "Preview again",
  refresh: "Refresh",
  cancel: "Cancel",
  details: "More details",
  "details.404": "Run this where pluxy is installed to copy the accounts:",
  "details.409":
    "Run this where pluxy is installed to make a config.json, start pluxy on it, then copy again:",
  copy: "Copy",
  copied: "Copied",
  copyFailed: "Could not copy. Select the text and copy it yourself.",
  "lost.switch": "pluxy did not answer, so it is not known whether the switch ran. Press Refresh to see.",
  "lost.back": "pluxy did not answer, so it is not known whether switching back ran. Press Refresh to see.",
  "lost.copy": "pluxy did not answer, so it is not known whether the copy ran. Press Refresh to see.",
  notRun: "The copy did not run: pluxy has no record of it.",
  "dropped.switch":
    "Something changed on this computer, so the preview was cleared. Preview again before switching.",
  "dropped.copy": "Setup looked again, so the preview was cleared. Preview again before copying.",
  "dropped.back":
    "Something changed on this computer, so the preview was cleared. Preview again before switching back.",
  pageMoves: "This page is open at {old}. Once pluxy leaves it, open pluxy at {link}.",
  pageMovesNoLink: "This page is open at {old}, so it stops working once pluxy leaves it.",
  pageMoved: "This page was open at {old}, where pluxy no longer answers. Open pluxy at {link}.",
  pageLost:
    "pluxy no longer answers at this page's address: switching back gave {old} to CLIProxyAPI. Open pluxy at {link}.",
});

type Mode = "switch" | "copy" | "back";

interface Target {
  config: string;
  authDir?: string;
}

interface Was {
  address?: string;
  running: boolean;
}

interface Plan {
  done: boolean;
  address?: string;
  import?: ImportReport;
  steps: ReportStep[];
  advice: string[];
}

type Screen =
  | { kind: "asking"; mode: Mode; key: string }
  | {
      kind: "preview" | "running";
      mode: Mode;
      key: string;
      target: Target;
      plan: Plan;
      left?: SetupSwitched;
      was: Was;
      version?: string;
    }
  | { kind: "result"; mode: Mode; plan: Plan; left?: SetupSwitched; was: Was; notReady?: NotReady[] }
  | { kind: "refused"; mode: Mode; key: string; refusal: Refusal }
  | { kind: "lost"; mode: Mode; lastBefore?: string }
  | { kind: "dropped"; mode: Mode };

const fromImport = (r: ImportReport): Plan => ({
  done: !r.dry_run,
  import: r,
  steps: [{ what: "import", status: r.dry_run ? "would" : "done" }],
  advice: [],
});

const fromSwitch = (r: SwitchReport): Plan => ({
  done: r.done,
  address: r.address,
  import: r.import,
  steps: r.steps,
  advice: r.advice,
});

interface NotReady {
  id: string;
  why: string;
}

async function getReady(api: Pick<Api, "applySetup">, ids: string[]): Promise<NotReady[]> {
  const reply = await api.applySetup(ids);
  return ids.flatMap((id) => {
    const settled = settleApply(reply, id);
    if (settled.kind === "done") return [];
    return [{ id, why: settled.kind === "failed" ? (problem(settled.reply) ?? "") : "" }];
  });
}

interface Settled {
  status: number;
  plan?: Plan;
  message: string;
}

function settle<T>(reply: Reply<T>, plan: (body: T) => Plan): Settled {
  return {
    status: reply.status,
    plan: reply.body !== undefined && reply.status < 300 ? plan(reply.body) : undefined,
    message: reply.error?.message ?? problem(reply) ?? "",
  };
}

async function call(
  api: Pick<Api, "importSetup" | "switchSetup" | "switchBack">,
  mode: Mode,
  target: Target,
  dry: boolean,
  version?: string,
): Promise<Settled> {
  if (mode === "copy") {
    return settle(await api.importSetup(target.config, target.authDir, dry, version), fromImport);
  }
  const reply =
    mode === "switch"
      ? await api.switchSetup(target.config, target.authDir, dry, version)
      : await api.switchBack(dry);
  return settle(reply, fromSwitch);
}

function flowKey(mode: Mode, setup: Setup, found: SetupImport): string {
  if (mode === "back") return JSON.stringify([found.config, found.switched?.at ?? ""]);
  if (mode === "copy") {
    return JSON.stringify([
      found.config,
      authDir(found) ?? "",
      found.accounts,
      found.last_import?.at ?? "",
      setup.scanned_at ?? "",
    ]);
  }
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

function reconcile(screen: Screen | undefined, setup: Setup): Screen | undefined {
  if (!screen) return screen;
  switch (screen.kind) {
    case "asking":
    case "running":
    case "result":
    case "lost":
      return screen;
    case "preview":
    case "refused":
    case "dropped": {
      const found = cpaFound(setup);
      if (!found || (screen.mode === "back") !== (found.switched !== undefined)) return undefined;
      if (screen.kind === "dropped" || flowKey(screen.mode, setup, found) === screen.key) return screen;
      return screen.kind === "preview" ? { kind: "dropped", mode: screen.mode } : undefined;
    }
    default: {
      const exhaustive: never = screen;
      return exhaustive;
    }
  }
}

const failedStep = (plan: Plan): ReportStep | undefined => plan.steps.find((s) => s.status === "failed");

function accountIds(detail: string | undefined): string[] {
  return (
    (detail ?? "")
      .split(":", 1)[0]
      ?.split(",")
      .map((id) => id.trim())
      .filter(Boolean) ?? []
  );
}

function identitiesOf(plan: Plan): string[] {
  const listed = plan.steps
    .filter((s) => s.what.includes("account") && s.status !== "failed")
    .flatMap((s) => accountIds(s.detail));
  const rows = plan.import
    ? [...plan.import.brought, ...plan.import.changed, ...plan.import.not_brought]
    : [];
  const names = rows.flatMap((row) => (row.name ? [row.name, row.name.replace(/\.[A-Za-z0-9]+$/, "")] : []));
  return [...new Set([...names, ...listed])];
}

interface Words {
  mode: Mode;
  left?: SetupSwitched;
  report?: ImportReport;
  pickName: (id: string) => string;
}

function needText(counts: { signIns: number; apiKeys: number; total: number }): string {
  if (counts.total === 0 || counts.signIns + counts.apiKeys !== counts.total) {
    return t("needAccounts", { count: counts.total });
  }
  return [
    counts.signIns > 0 ? t("needSignIns", { count: counts.signIns }) : "",
    counts.apiKeys > 0 ? t("needKeys", { count: counts.apiKeys }) : "",
  ]
    .filter(Boolean)
    .join(" and ");
}

function stepWords(step: ReportStep, w: Words): { title: string; note?: string } {
  const { what } = step;
  const noteFor = step.status === "failed" || step.status === "skipped" ? step.detail : undefined;
  if (what === "import") return { title: t(w.mode === "copy" ? "step.copy" : "step.import") };
  const install = /^install (\S+)$/.exec(what);
  if (install?.[1]) {
    const need = w.report?.needs.find((n) => n.pick === install[1]);
    const counts = w.report && need ? needCounts(w.report, need) : undefined;
    return {
      title: t("step.install", { name: w.pickName(install[1]) }),
      note: counts ? t("needWhy", { count: counts.total, what: needText(counts) }) : noteFor,
    };
  }
  if (what === "stop CLIProxyAPI") {
    return {
      title: t("step.stop"),
      note: /at login/.test(step.detail ?? "") && step.status !== "failed" ? t("step.stop.login") : noteFor,
    };
  }
  if (what === "turn the shared accounts on again") return { title: t("step.turnOn"), note: noteFor };
  if (what === "turn off the accounts that share a sign-in with CLIProxyAPI") {
    const ids = step.status === "failed" ? [] : accountIds(step.detail);
    return {
      title: ids.length > 0 ? t("step.back.off", { count: ids.length }) : t("step.back.offAny"),
      note: step.status === "failed" ? noteFor : t("step.back.offWhy"),
    };
  }
  if (what === "hand the sign-ins back to CLIProxyAPI") return { title: t("step.back.hand"), note: noteFor };
  if (what === "start CLIProxyAPI" || what === "start CLIProxyAPI again") {
    return { title: t("step.back.start"), note: noteFor };
  }
  if (/^start the user service .* at login again$/.test(what)) {
    return { title: t("step.back.login"), note: noteFor };
  }
  if (what === "record the switch") return { title: t("step.record"), note: noteFor };
  if (what === "forget the switch") return { title: t("step.forget"), note: noteFor };
  const answer = /^answer on (.+?)( again)?$/.exec(what);
  if (answer?.[1]) {
    const address = addressWords(answer[1]);
    if (w.mode === "back" && step.status === "undone") {
      return { title: t("step.back.moved", { address }), note: step.detail };
    }
    if (w.mode === "back") {
      return {
        title: w.left
          ? t("step.back.move", { old: addressWords(w.left.address), to: address })
          : t("step.back.moved", { address }),
        note: noteFor,
      };
    }
    return { title: t("step.answer", { address }), note: noteFor };
  }
  return { title: what.charAt(0).toUpperCase() + what.slice(1), note: step.detail };
}

const STATUS_WORD = {
  skipped: ["status.skipped", "muted"],
  failed: ["status.failed", "danger"],
  undone: ["status.undone", "info"],
} as const;

function Steps(props: { plan: Plan; words: Words; all?: boolean }) {
  const p = usePrivacy();
  const mask = p.masker(identitiesOf(props.plan));
  const shown = props.all ? props.plan.steps : props.plan.steps.filter((s) => s.status !== "skipped");
  return (
    <ol class="setup-switch-steps" data-part="setup-switch-steps">
      {shown.map((step, i) => {
        const { title, note } = stepWords(step, props.words);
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
                {mask(title)}
                {step.status === "done" && <span class="sr-only"> ({t("status.done")})</span>}
                {word && <Badge tone={word[1]}>{t(word[0])}</Badge>}
              </span>
              {note && <span class="muted">{mask(note)}</span>}
            </div>
          </li>
        );
      })}
    </ol>
  );
}

function tallyLine(kind: "signIns" | "apiKeys", rows: Across["signIns"]): string | undefined {
  const only = rows[0];
  if (!only) return undefined;
  const total = rows.reduce((sum, [, n]) => sum + n, 0);
  if (rows.length === 1) return t(`${kind}.one`, { count: total, provider: providerName(only[0]) });
  const list = rows.map(([provider, n]) => `${n} ${providerName(provider)}`).join(", ");
  return t(`${kind}.many`, { count: total, list });
}

function AcrossList(props: { report: ImportReport }) {
  const a = across(props.report);
  const lines = [
    tallyLine("signIns", a.signIns),
    tallyLine("apiKeys", a.apiKeys),
    a.clientKeys > 0 ? t("clientKeys", { count: a.clientKeys }) : undefined,
    a.settings > 0 ? t("settings", { count: a.settings }) : undefined,
  ].filter((line): line is string => line !== undefined);
  return (
    <div class="setup-switch-across" data-part="setup-switch-across">
      {lines.length === 0 ? (
        <p class="muted">{t("nothingAcross")}</p>
      ) : (
        <ul>
          {lines.map((line) => (
            <li key={line}>{line}</li>
          ))}
        </ul>
      )}
      {a.leftOut > 0 && <p class="muted">{t("leftOut", { count: a.leftOut })}</p>}
    </div>
  );
}

function RowView(props: { row: ImportRow; mask: Masker }) {
  const p = usePrivacy();
  const { row, mask } = props;
  const kind = rowKind(row);
  const title =
    kind === "sign-in"
      ? t("row.signIn", { name: p.id(row.name ?? "") })
      : kind === "api-key"
        ? row.name
          ? t("row.apiKeyNamed", { name: mask(row.name) })
          : t("row.apiKey")
        : kind === "client-keys"
          ? t("row.clientKeys")
          : undefined;
  return (
    <li>
      {title ? (
        <span>{title}</span>
      ) : (
        <span class="mono">{[mask(row.what), p.id(row.name)].filter(Boolean).join(" ")}</span>
      )}
      {row.as && <span class="muted">→ {mask(asWords(row.as))}</span>}
      {row.why && <span class="muted">{mask(row.why)}</span>}
      {row.keep_with && <span class="muted">{t("keep", { how: mask(row.keep_with) })}</span>}
    </li>
  );
}

function RowGroup(props: { title: string; rows: ImportRow[]; mask: Masker }) {
  if (props.rows.length === 0) return null;
  return (
    <section class="setup-switch-group">
      <h4>{props.title}</h4>
      <ul class="setup-report-rows">
        {props.rows.map((row, i) => (
          <RowView key={`${i}/${row.what}/${row.name ?? ""}`} row={row} mask={props.mask} />
        ))}
      </ul>
    </section>
  );
}

function Every(props: { report: ImportReport; plan: Plan }) {
  const p = usePrivacy();
  const mask = p.masker(identitiesOf(props.plan));
  const { report } = props;
  const total = report.brought.length + report.changed.length + report.not_brought.length;
  if (total === 0) return null;
  return (
    <details class="setup-report-list" data-part="setup-switch-every">
      <summary>{t("every", { count: total })}</summary>
      <RowGroup
        title={t("group.brought", { count: report.brought.length })}
        rows={report.brought}
        mask={mask}
      />
      <RowGroup
        title={t("group.changed", { count: report.changed.length })}
        rows={report.changed}
        mask={mask}
      />
      <RowGroup
        title={t("group.left", { count: report.not_brought.length })}
        rows={report.not_brought}
        mask={mask}
      />
    </details>
  );
}

function Comes(props: { plan: Plan; done: boolean }) {
  if (!props.plan.import) return null;
  return (
    <section class="setup-switch-section">
      <h3>{t(props.done ? "acrossDone" : "across")}</h3>
      <AcrossList report={props.plan.import} />
      <Every report={props.plan.import} plan={props.plan} />
    </section>
  );
}

function Code(props: { value: string }) {
  const { state, copy } = useCopy(props.value);
  return (
    <div class="setup-code">
      {/* biome-ignore lint/a11y/noNoninteractiveTabindex: a long line scrolls sideways, and keys must reach it */}
      <pre tabIndex={0}>{props.value}</pre>
      <div class="actions">
        <Button size="small" onClick={copy}>
          {state === "copied" ? t("copied") : t("copy")}
        </Button>
      </div>
      {state === "failed" && <Notice tone="danger">{t("copyFailed")}</Notice>}
    </div>
  );
}

function Cards(props: {
  mode?: Mode;
  compact: boolean;
  disabled: boolean;
  canSwitch: boolean;
  running: boolean;
  address: string;
  onPick: (mode: "switch" | "copy") => void;
}) {
  const name = useId();
  const modes: ("switch" | "copy")[] = props.canSwitch ? ["switch", "copy"] : ["copy"];
  return (
    <div
      class="setup-switch-cards"
      role="radiogroup"
      aria-label={t("choose")}
      data-compact={props.compact ? "" : undefined}
    >
      {modes.map((mode) => {
        const checked = props.mode === mode;
        const title =
          mode === "switch" ? t("card.switch") : t(props.canSwitch ? "card.copy" : "card.copy.alone");
        const text =
          mode === "switch"
            ? t(props.running ? "card.switch.running" : "card.switch.stopped", { address: props.address })
            : t(props.running ? "card.copy.running" : "card.copy.stopped");
        return (
          <label
            key={mode}
            class="setup-switch-card"
            data-part="setup-switch-card"
            data-mode={mode}
            data-checked={checked ? "" : undefined}
          >
            <input
              type="radio"
              name={name}
              value={mode}
              checked={checked}
              disabled={props.disabled}
              onChange={() => props.onPick(mode)}
            />
            <span class="setup-switch-card-text">
              <span class="setup-switch-card-title">
                {title}
                {mode === "switch" && props.running && <span class="setup-switch-usual">{t("usual")}</span>}
              </span>
              {!props.compact && <span class="setup-switch-card-body">{text}</span>}
            </span>
          </label>
        );
      })}
    </div>
  );
}

function Working(props: { text: string }) {
  return (
    <p class="setup-switch-working" role="status" aria-busy="true">
      <span class="setup-switch-spinner" aria-hidden="true" />
      {props.text}
    </p>
  );
}

function Advice(props: { lines: string[]; remote: boolean; mask: Masker }) {
  return (
    <>
      {props.lines.map((line) => (
        <Notice key={line} tone="info">
          {props.mask(onComputer(line, props.remote))}
        </Notice>
      ))}
    </>
  );
}

function SwitchBack(props: { onAsk: () => unknown }) {
  return (
    <div class="setup-switch-back">
      <Button size="small" onClick={props.onAsk}>
        {t("switchBack")}
      </Button>
      <p class="muted">{t("switchBackAbout")}</p>
    </div>
  );
}

function retryWord(copying: boolean, refusal: Refusal): "tryAgain" | "checkAgain" | undefined {
  if (copying) {
    if (refusal.status === 400) return "tryAgain";
    if (refusal.status === 0) return "tryAgain";
    return refusal.status === 412 ? "checkAgain" : undefined;
  }
  if (refusal.status === 404) return undefined;
  return refusal.status === 0 ? "tryAgain" : "checkAgain";
}

const stateName = (mode: Mode, kind: string) => (mode === "back" ? `back-${kind}` : kind);

export function SwitchStep(props: { nav: SetupNav }) {
  const s = useSetupState();
  const kit = useKit();
  const { api, host, unauthorized } = kit;
  const p = usePrivacy();
  const { nav } = props;
  const [screen, setScreen] = useState<Screen>();
  const [notRun, setNotRun] = useState(false);
  const [rescanning, setRescanning] = useState(false);
  const latest = useRef(s.setup);
  latest.current = s.setup;
  const busy = useRef(false);

  const shown = reconcile(screen, s.setup);
  useEffect(() => {
    if (shown !== screen) setScreen((cur) => (cur === screen ? shown : reconcile(cur, s.setup)));
  }, [shown, s.setup, screen]);

  const asking = shown?.kind === "asking" || shown?.kind === "running";
  const { setSwitchBusy } = s;
  useEffect(() => {
    setSwitchBusy(asking);
    return () => setSwitchBusy(false);
  }, [asking]);

  const found = cpaFound(s.setup);
  const offered = new Set(providerPicks(s.setup).map((pick) => pick.id));
  const pickName = (id: string) => {
    const pick = s.setup.picks.find((x) => x.id === id);
    return pick ? kindTitle(pick) : providerName(id);
  };

  const ask = async (mode: Mode, from: Setup = latest.current) => {
    const target = cpaFound(from);
    if (busy.current || !target) return;
    const key = flowKey(mode, from, target);
    const sent: Target = { config: target.config, authDir: authDir(target) };
    const left = target.switched;
    const was: Was = { address: target.address, running: target.running !== undefined };
    const lastBefore = target.last_import?.at;
    busy.current = true;
    setNotRun(false);
    setScreen({ kind: "asking", mode, key });
    const version = mode === "back" ? undefined : await api.configVersion();
    const out = await call(api, mode, sent, true);
    busy.current = false;
    if (out.status === 401) return unauthorized();
    if (!out.plan) {
      return setScreen({
        kind: "refused",
        mode,
        key,
        refusal: { status: out.status, message: out.message },
      });
    }
    const now = cpaFound(latest.current);
    if (mode === "copy" && (!now || now.config !== sent.config || now.last_import?.at !== lastBefore)) {
      return setScreen(undefined);
    }
    if (!now || flowKey(mode, latest.current, now) !== key) return setScreen({ kind: "dropped", mode });
    setScreen({ kind: "preview", mode, key, target: sent, plan: out.plan, left, was, version });
  };

  const commit = async () => {
    if (busy.current || shown?.kind !== "preview") return;
    const plan = shown;
    busy.current = true;
    setScreen({ ...plan, kind: "running" });
    const out = await call(api, plan.mode, plan.target, false, plan.version);
    if (out.status === 401) {
      busy.current = false;
      return unauthorized();
    }
    if (out.status === 0) {
      setScreen({ kind: "lost", mode: plan.mode, lastBefore: cpaFound(latest.current)?.last_import?.at });
    } else if (!out.plan) {
      setScreen({
        kind: "refused",
        mode: plan.mode,
        key: plan.key,
        refusal: { status: out.status, message: out.message },
      });
    } else {
      const needs = (out.plan.import?.needs ?? []).map((need) => need.pick).filter((id) => offered.has(id));
      const notReady = plan.mode === "copy" && needs.length > 0 ? await getReady(api, needs) : [];
      setScreen({
        kind: "result",
        mode: plan.mode,
        plan: out.plan,
        left: plan.left,
        was: plan.was,
        notReady,
      });
    }
    busy.current = false;
    s.reload();
    kit.extensionsChanged();
  };

  const checkAgain = async (mode: Mode) => {
    setRescanning(true);
    const fresh = await s.tools.rescan();
    setRescanning(false);
    if (!fresh) return;
    const target = cpaFound(fresh);
    if (!target || (mode === "back") !== (target.switched !== undefined)) return setScreen(undefined);
    await ask(mode, fresh);
  };

  const lookAgain = async (mode: Mode, lastBefore: string | undefined) => {
    setRescanning(true);
    const fresh = await s.tools.rescan();
    setRescanning(false);
    if (!fresh) return;
    const target = cpaFound(fresh);
    setNotRun(mode === "copy" && !(target && target.last_import?.at !== lastBefore));
    setScreen(undefined);
  };

  const origin = host.address;
  const canSwitch = found?.address !== undefined;
  const runningNow = found?.running !== undefined;
  const address = addressWords(found?.address ?? "");
  const cards = (compact: boolean, mode?: Mode, disabled = false) => (
    <Cards
      mode={mode}
      compact={compact}
      disabled={disabled}
      canSwitch={canSwitch}
      running={runningNow}
      address={address}
      onPick={(picked) => {
        if (shown?.mode !== picked) void ask(picked);
      }}
    />
  );
  const cancel = (
    <Button size="small" onClick={() => setScreen(undefined)}>
      {t("cancel")}
    </Button>
  );
  const root = (state: string, mode: Mode | undefined, body: ComponentChildren) => (
    <div class="setup-switch" data-part="setup-switch" data-state={state} data-mode={mode}>
      {body}
    </div>
  );

  if (!shown) {
    if (!found) return null;
    if (found.switched) {
      const left = found.switched;
      return root(
        "switched",
        "back",
        <StepScreen
          step="switch"
          title={t("title.switched")}
          lead={t("switchedLine", { when: localTime(left.at), address: addressWords(left.address) })}
          nav={nav}
        >
          <SwitchBack onAsk={() => ask("back")} />
        </StepScreen>,
      );
    }
    const last = found.last_import;
    const fact = runningNow
      ? found.running?.app
        ? t("runningApp", { app: found.running.app, address })
        : t("running", { address })
      : t("notRunning");
    const intro = t(s.remote ? "leadThere" : "leadHere", { count: found.accounts });
    return root(
      "offer",
      undefined,
      <StepScreen
        step="switch"
        title={t("title")}
        lead={canSwitch ? `${intro} ${fact}` : intro}
        nav={nav}
        skip
        primary={last ? undefined : null}
      >
        {last && <p class="muted">{t("copiedBefore", { when: localTime(last.at) })}</p>}
        {notRun && <Notice tone="warn">{t("notRun")}</Notice>}
        {cards(false)}
      </StepScreen>,
    );
  }

  const mode = shown.mode;
  const back = mode === "back";
  const title = back ? t("title.back") : t("title");
  const choosing = back ? undefined : cards;
  const wordsFor = (plan: Plan, left?: SetupSwitched): Words => ({
    mode,
    left,
    report: plan.import,
    pickName,
  });
  const quiet: SetupNav = { ...nav, back: undefined, skip: async () => {} };

  switch (shown.kind) {
    case "asking":
      return root(
        stateName(mode, "asking"),
        mode,
        <StepScreen step="switch" title={title} nav={quiet} primary={null}>
          {choosing?.(true, mode)}
          <Working text={t(`asking.${mode}`)} />
        </StepScreen>,
      );
    case "preview":
    case "running": {
      const running = shown.kind === "running";
      const { left, plan, was } = shown;
      const link = left && panelAt(origin, left.before);
      return root(
        stateName(mode, shown.kind),
        mode,
        <StepScreen
          step="switch"
          title={title}
          lead={running ? undefined : t("previewLead", { button: t(`button.${mode}`) })}
          nav={running ? quiet : nav}
          skip={!running}
          extra={back && !running ? cancel : undefined}
          primary={
            <Button size="small" variant="primary" busy={running} disabled={running} onClick={commit}>
              {t(`button.${mode}`)}
            </Button>
          }
        >
          {choosing?.(true, mode, running)}
          {running && <Working text={t(`working.${mode}`)} />}
          <section class="setup-switch-section">
            <h3>{t("happens")}</h3>
            <Steps plan={plan} words={wordsFor(plan, left)} />
            {mode === "copy" && <p class="muted">{t("copyKept")}</p>}
            {back && <p class="muted">{t("backKept")}</p>}
          </section>
          {!back && <Comes plan={plan} done={false} />}
          {mode === "copy" && was.running && <Notice tone="warn">{t("copyWarn")}</Notice>}
          {back && left && servesPage(origin, left.address) && (
            <Notice tone="warn">
              {link
                ? rich(t("pageMoves"), { old: addressWords(left.address), link: <a href={link}>{link}</a> })
                : t("pageMovesNoLink", { old: addressWords(left.address) })}
            </Notice>
          )}
        </StepScreen>,
      );
    }
    case "result": {
      const { plan, left, was } = shown;
      const mask = p.masker(identitiesOf(plan));
      const words = wordsFor(plan, left);
      const step = failedStep(plan);
      if (step && !plan.done) {
        const again = plan.steps.find((x) => x.what === "start CLIProxyAPI again");
        const stopped = plan.steps.some((x) => x.what === "stop CLIProxyAPI" && x.status === "done");
        const imported = plan.steps.some((x) => x.what === "import" && x.status === "done");
        return root(
          stateName(mode, "failed"),
          mode,
          <StepScreen
            step="switch"
            title={t(`title.failed.${mode}`)}
            nav={nav}
            skip
            extra={cancel}
            primary={
              <Button size="small" variant="primary" onClick={() => ask(mode)}>
                {t("tryAgain")}
              </Button>
            }
          >
            <Notice tone="danger">{t("failedStep", { step: mask(stepWords(step, words).title) })}</Notice>
            {again?.status === "undone" && <p>{t("startedAgain")}</p>}
            {again?.status === "failed" && (
              <Notice tone="danger">
                {t("notStartedAgain", { detail: mask((again.detail ?? "").replace(/\.$/, "")) })}
              </Notice>
            )}
            {again?.status === "skipped" && again.detail && (
              <Notice tone="warn">{sentence(again.detail)}</Notice>
            )}
            {mode === "switch" && !again && !stopped && was.running && <p>{t("notStopped")}</p>}
            {mode === "switch" && imported && <p class="muted">{t("importKept")}</p>}
            <Steps plan={plan} words={words} all />
            <Advice lines={plan.advice} remote={s.remote} mask={mask} />
          </StepScreen>,
        );
      }
      const needs = plan.import?.needs ?? [];
      const ready = needs.filter((need) => offered.has(need.pick));
      const missing = needs.filter((need) => !offered.has(need.pick));
      const link = panelAt(origin, plan.address ?? "");
      const start = plan.steps.find((x) => x.what === "start CLIProxyAPI");
      const off = plan.steps.find(
        (x) =>
          x.what === "turn off the accounts that share a sign-in with CLIProxyAPI" && x.status === "done",
      );
      const offCount = accountIds(off?.detail).length;
      const to = addressWords(plan.address ?? "");
      return root(
        stateName(mode, "done"),
        mode,
        <StepScreen step="switch" title={t(`title.done.${mode}`)} nav={nav}>
          {mode === "switch" && (
            <Notice tone="ok">
              {t(
                was.address !== undefined && plan.address === was.address
                  ? "doneSwitch"
                  : "doneSwitchElsewhere",
                {
                  address: to,
                },
              )}
            </Notice>
          )}
          {mode === "copy" && <Notice tone="ok">{t("doneCopy")}</Notice>}
          {mode === "copy" && was.running && <Notice tone="warn">{t("copyWarn")}</Notice>}
          {back && (
            <>
              <Notice tone="ok">
                {left ? t("doneBack", { old: addressWords(left.address), to }) : t("doneBackNoOld", { to })}
              </Notice>
              {start?.status === "done" && <p>{t("backStarted")}</p>}
              {start?.status === "skipped" && (
                <p>{/already runs/.test(start.detail ?? "") ? t("backAlreadyRuns") : t("backNotStarted")}</p>
              )}
              {offCount > 0 && <p>{t("backOff", { count: offCount })}</p>}
              <p class="muted">{t("backKept")}</p>
              {left && link && servesPage(origin, left.address) && (
                <Notice tone="warn">
                  {rich(t("pageMoved"), { old: addressWords(left.address), link: <a href={link}>{link}</a> })}
                </Notice>
              )}
            </>
          )}
          {ready.length > 0 && (
            <section class="setup-switch-section">
              {plan.import &&
                ready.map((need) => {
                  const counts = plan.import ? needCounts(plan.import, need) : undefined;
                  return counts ? (
                    <p class="muted" key={need.pick}>
                      {t("needLine", {
                        count: counts.total,
                        what: needText(counts),
                        name: pickName(need.pick),
                      })}
                    </p>
                  ) : null;
                })}
            </section>
          )}
          {shown.notReady?.map(({ id, why }) => (
            <Notice key={id} tone="warn">
              {t("notReady", { name: pickName(id) })}
              {why && ` ${why}`}
            </Notice>
          ))}
          {missing.length > 0 && (
            <p>
              {t("notOffered", {
                count: missing.length,
                names: joinNames(missing.map((need) => providerName(need.pick))),
              })}{" "}
              <a href="#/extensions">{t("openExtensions")}</a>
            </p>
          )}
          {!back && <Comes plan={plan} done />}
          <Advice lines={plan.advice} remote={s.remote} mask={mask} />
          {mode === "switch" && found?.switched && <SwitchBack onAsk={() => ask("back")} />}
        </StepScreen>,
      );
    }
    case "refused": {
      const { refusal } = shown;
      const copying = mode === "copy";
      const retry = retryWord(copying, refusal);
      return root(
        stateName(mode, "refused"),
        mode,
        <StepScreen
          step="switch"
          title={title}
          nav={nav}
          skip
          extra={cancel}
          primary={
            retry ? (
              <Button
                size="small"
                variant="primary"
                busy={rescanning}
                disabled={rescanning}
                onClick={() => checkAgain(mode)}
              >
                {t(retry)}
              </Button>
            ) : null
          }
        >
          {choosing?.(true, mode)}
          <Notice tone="danger">{copying ? refusalWords(refusal) : switchRefusalWords(refusal)}</Notice>
          {copying && (refusal.status === 404 || refusal.status === 409) && found && (
            <details class="setup-switch-details">
              <summary>{t("details")}</summary>
              <p class="muted">{t(refusal.status === 404 ? "details.404" : "details.409")}</p>
              <Code value={refusal.status === 404 ? importCommand(found) : "pluxy init"} />
            </details>
          )}
        </StepScreen>,
      );
    }
    case "lost": {
      const left = back ? found?.switched : undefined;
      const link = left && panelAt(origin, left.before);
      const moved = left && link && servesPage(origin, left.address);
      return root(
        stateName(mode, "lost"),
        mode,
        <StepScreen
          step="switch"
          title={title}
          nav={nav}
          primary={
            moved ? null : (
              <Button
                size="small"
                variant="primary"
                busy={rescanning}
                disabled={rescanning}
                onClick={() => lookAgain(mode, shown.lastBefore)}
              >
                {t("refresh")}
              </Button>
            )
          }
        >
          {moved ? (
            <Notice tone="warn">
              {rich(t("pageLost"), { old: addressWords(left.address), link: <a href={link}>{link}</a> })}
            </Notice>
          ) : (
            <Notice tone="danger">{t(`lost.${mode}`)}</Notice>
          )}
        </StepScreen>,
      );
    }
    case "dropped":
      return root(
        stateName(mode, "dropped"),
        mode,
        <StepScreen
          step="switch"
          title={title}
          nav={nav}
          skip
          extra={back ? cancel : undefined}
          primary={
            <Button size="small" variant="primary" onClick={() => ask(mode)}>
              {t("previewAgain")}
            </Button>
          }
        >
          {choosing?.(true, mode)}
          <Notice tone="warn">{t(`dropped.${mode}`)}</Notice>
        </StepScreen>,
      );
    default: {
      const exhaustive: never = shown;
      return exhaustive;
    }
  }
}
