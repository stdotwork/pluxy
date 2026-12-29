import { useEffect, useId, useRef, useState } from "preact/hooks";
import { Info, StateChip } from "../../ui/kit/base";
import { Button as Control } from "../../ui/kit/base/button";
import { Icon } from "../../ui/kit/icons";
import { usePrivacy } from "../../ui/kit/privacy";
import { rich, strings } from "../../ui/kit/strings";
import { Button, Notice, PageHead, useCopy, useKit } from "../../ui/kit/ui";
import { ConnectForm } from "./connectForm";
import {
  ACTIONS,
  type Act,
  displayAddress,
  leaves,
  needsSeparateProgram,
  noAnswer,
  PANE,
  type Pane,
  paneOf,
  plainError,
  stateHeading,
  WHERE,
  whoRuns,
} from "./connectionCopy";
import {
  type Connection,
  connectionSet,
  coreAdopt,
  coreAskAgain,
  coreInstall,
  coreRepair,
  coreRestart,
  coreRollback,
  coreStart,
  coreVersions,
  keyEntry,
  panelOpen,
  sameCore,
  type Versions,
  viewDevice,
} from "./host";
import { CoreStartRows } from "./startup";
import { AppRows } from "./window";

const t = strings("desktopConnection", {
  details: "Details",
  current: "Current",
  tailscaleOff: "Tailscale unavailable",
  lostHome: "Your home is not answering",
  lost: "pluxy is not answering",
});

const VERSIONS = {
  title: "Versions of pluxy on this computer",
  none: "No version of pluxy is installed yet.",
  noList: "Set a release list below to install one.",
  kind: { bundled: "Came with the app", signed: "Signed release", adopted: "Your own program" },
  running: "Running",
  previous: "Previous",
  switchTo: "Switch to this version",
  goBack: "Go back to pluxy {version}…",
  releaseListAt: "Choose a release list in Where pluxy runs under Advanced.",
  install: "Install {version}",
  installAgain: "Install again",
  useProgram: "Use this program",
  waiting: "Answer the confirmation window pluxy opened.",
  done: "Done",
  cancelled: "Cancelled: nothing changed",
  failed: "Failed: {reason}",
  didNotStart: "pluxy {version} did not start: {reason}",
  process: "Process {pid}",
  releaseList: "Release list",
  releaseListHint: "The full path of a list of signed pluxy releases.",
  ownProgram: "Your own pluxy program",
  ownProgramHint: "The full path of a pluxy program to copy in and run.",
  save: "Save",
  saving: "Saving…",
  key: "Key",
  keyKept: "Kept in this computer's keyring, so the app signs in by itself.",
  keyFile:
    "Kept in {file}, a file only you can read, because this computer has no keyring the app can use. The app signs in by itself.",
  keyFileRefused:
    "Kept in {file}, a file only you can read, because the keyring refused it ({why}). The app signs in by itself.",
  keyFileUnsaved:
    "Kept in {file}, a file only you can read, because the app could not save that file to move the key into this computer's keyring ({why}). The app signs in by itself.",
  keySession: "Kept until the app quits.",
  enterAgain: "Enter it again",
  certificate: "Certificate authority file",
  address: "Address",
  version: "Version",
};

const fill = (text: string, values: Record<string, string | number>) =>
  text.replace(/\{(\w+)\}/g, (m, name: string) => (Object.hasOwn(values, name) ? String(values[name]) : m));

function Address(props: { value: string }) {
  const { state, copy } = useCopy(props.value);
  const privacy = usePrivacy();
  const shown = privacy.on
    ? (displayAddress(props.value, privacy)?.origin ?? privacy.id(props.value))
    : props.value;
  return (
    <span class="where-address">
      <span>{shown}</span>
      <Control
        variant="ghost"
        size="small"
        icon={state === "copied" ? "check" : "copy"}
        label={`${WHERE.copy} ${shown}`}
        onClick={copy}
      >
        {state === "copied" ? WHERE.copied : WHERE.copy}
      </Control>
    </span>
  );
}

type Command = Exclude<Act, "connect" | "where">;

const recovery = {
  "ask-again": coreAskAgain,
  device: viewDevice,
  restart: coreRestart,
  "repair-address": coreRepair,
  "repair-settings": coreRepair,
  start: coreStart,
  "start-now": coreStart,
};

export function useConnectionActions(props: { connection: Connection; onChange: (c: Connection) => void }) {
  const c = props.connection;
  const { host } = useKit();
  const [busy, setBusy] = useState<Command | "sign-out" | "panel">();
  const [problem, setProblem] = useState<string>();
  const [asked, setAsked] = useState(false);
  useEffect(() => setAsked(false), [c]);
  async function run(what: Command | "sign-out" | "panel") {
    setBusy(what);
    setProblem(undefined);
    try {
      if (what === "sign-out") host.signOut();
      else if (what === "panel") await panelOpen();
      else if (what === "adopt") {
        await coreAdopt();
        setAsked(true);
      } else if (what === "key" || what === "reconnect") {
        const result = await keyEntry();
        if (result.status === "signed_in") props.onChange(result.connection);
        else if (
          sameCore(c, result.connection) &&
          !c.other_core &&
          ((what === "key" && result.status === "error" && noAnswer(result.connection.error)) ||
            (what === "reconnect" && result.status === "wrong_key"))
        )
          props.onChange(result.connection);
        else if (result.status === "wrong_key")
          setProblem(plainError("This management key was not accepted."));
        else if (result.status === "error") {
          const reason = plainError(result.connection.error, c.ca_file);
          setProblem(
            what === "reconnect" && reason === plainError(c.error, c.ca_file) ? PANE.stillOffline : reason,
          );
        }
      } else {
        const next = await recovery[what](c);
        if (next.error) setProblem(plainError(next.error, c.ca_file));
        props.onChange(next);
      }
    } catch (e) {
      setProblem(plainError(String(e), c.ca_file));
    } finally {
      setBusy(undefined);
    }
  }
  const label = (what: Command | "sign-out") => {
    if (what === "sign-out") return WHERE.signOut;
    const waiting = what === "adopt" && asked;
    return busy === what || waiting ? (ACTIONS[what].busy ?? ACTIONS[what].label) : ACTIONS[what].label;
  };
  return { busy, asked, problem, run, label };
}

export function paneLines(pane: Pane, className?: string) {
  return pane.lines.map((line) => (
    <p key={line} class={className}>
      {line === PANE.missingWithProgram && pane.mono
        ? rich(line, { path: <code class="mono">{pane.mono}</code> })
        : line}
    </p>
  ));
}

function Now(props: { connection: Connection; onChange: (c: Connection) => void }) {
  const c = props.connection;
  const { host } = useKit();
  const pane = paneOf(c);
  const privacy = usePrivacy();
  const { busy, asked, problem, run, label } = useConnectionActions(props);
  const opensPanel =
    c.mode === "managed" && !pane && c.signed_in && Boolean(c.local_key) && c.core?.state === "running";
  const address = c.target ?? (c.mode === "managed" ? undefined : c.url);
  const version = c.mode === "managed" ? c.core?.version : undefined;
  const who = whoRuns(c);
  const tailscaleOff = c.link === "tailscale_off";
  const tone = pane?.tone ?? (c.unreachable ? "danger" : tailscaleOff ? "warn" : c.mode ? "good" : "neutral");
  const heading = c.unreachable
    ? t(c.home === undefined ? "lost" : "lostHome")
    : !pane && tailscaleOff
      ? t("tailscaleOff")
      : stateHeading(c, privacy);
  const chip = tone === "danger" ? "bad" : tone === "neutral" ? "muted" : tone;

  let act: Command | "sign-out" | undefined;
  if (pane) act = pane.primary === "connect" || pane.primary === "where" ? undefined : pane.primary;
  else if (c.unreachable && c.home !== undefined) act = "device";
  else if (c.mode === "managed") act = "restart";
  else if (host.features.has("signOut")) act = "sign-out";

  const message = problem ?? (pane ? undefined : plainError(c.error, c.ca_file));
  return (
    <section class="where-section" aria-labelledby="where-now">
      <div class="where-card where-now">
        <div class="where-summary">
          <div class="where-identity">
            <h2 id="where-now">{WHERE.now}</h2>
            <p class="where-state" data-tone={tone}>
              <StateChip tone={chip}>{heading}</StateChip>
            </p>
            {who && <p class="where-line">{who}</p>}
          </div>
          {act && (
            <div class="where-action">
              <Control
                icon={act === "restart" ? "refresh" : act === "sign-out" ? "unplug" : undefined}
                variant={act === "restart" ? "secondary" : act === "sign-out" ? "ghost" : "primary"}
                disabled={busy !== undefined || (act === "adopt" && asked)}
                onClick={() => run(act)}
              >
                {label(act)}
              </Control>
              {c.unreachable && act === "device" && host.features.has("signOut") && (
                <Control
                  icon="unplug"
                  variant="ghost"
                  disabled={busy !== undefined}
                  onClick={() => run("sign-out")}
                >
                  {WHERE.signOut}
                </Control>
              )}
              {opensPanel && (
                <Control icon="external" disabled={busy !== undefined} onClick={() => run("panel")}>
                  {busy === "panel" ? WHERE.openingPanel : WHERE.openPanel}
                </Control>
              )}
            </div>
          )}
        </div>
        {!!pane?.lines.length && <div class="where-notes">{paneLines(pane, "where-line")}</div>}
        {pane?.details && (
          <details class="where-details">
            <summary>{t("details")}</summary>
            <pre class="mono">{pane.details}</pre>
          </details>
        )}
        {message && <Notice tone="danger">{message}</Notice>}
        <dl class="where-strip">
          {address && (
            <div>
              <dt>{VERSIONS.address}</dt>
              <dd>
                <Address value={address} />
              </dd>
            </div>
          )}
          {version && (
            <div>
              <dt>{VERSIONS.version}</dt>
              <dd>{version}</dd>
            </div>
          )}
        </dl>
      </div>
    </section>
  );
}

function Where(props: { connection: Connection; onChange: (c: Connection) => void }) {
  const c = props.connection;
  const needsProgram = needsSeparateProgram(c);
  const [choice, setChoice] = useState<"here" | "there">(
    c.mode === "managed" && !needsProgram ? "here" : "there",
  );
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState<string>();
  const name = useId();
  async function switchHere() {
    setBusy(true);
    setProblem(undefined);
    try {
      const next = await connectionSet({ mode: "managed" });
      if (next.error) setProblem(plainError(next.error));
      props.onChange(next);
    } catch (e) {
      setProblem(plainError(String(e)));
    } finally {
      setBusy(false);
    }
  }
  const switching = leaves(c, usePrivacy());
  const currentHere = c.mode === "managed" && !needsProgram;
  const currentThere = c.mode === "local" || c.mode === "remote";
  return (
    <section class="where-section" aria-labelledby="where-where">
      <h2 id="where-where">{WHERE.where}</h2>
      <div class="where-card where-choices" role="radiogroup" aria-labelledby="where-where">
        <div class="where-choice" data-chosen={choice === "here" ? "" : undefined}>
          <label class="where-choice-head">
            <input
              type="radio"
              name={name}
              checked={choice === "here"}
              aria-current={currentHere ? "true" : undefined}
              onChange={() => setChoice("here")}
            />
            <span class="where-choice-text">
              <span class="where-choice-name">
                <b>{WHERE.hereTitle}</b>
                {currentHere && (
                  <span class="where-current" aria-hidden="true">
                    {t("current")}
                  </span>
                )}
              </span>
            </span>
          </label>
          {choice === "here" && c.mode !== "managed" && (
            <div class="where-choice-body">
              {switching && <p class="where-line">{switching}</p>}
              <div class="where-action">
                <Button variant="primary" disabled={busy} onClick={switchHere}>
                  {busy ? WHERE.switching : WHERE.switchHere}
                </Button>
                {problem && <span class="where-message">{problem}</span>}
              </div>
            </div>
          )}
        </div>
        <div class="where-choice" data-chosen={choice === "there" ? "" : undefined}>
          <label class="where-choice-head">
            <input
              type="radio"
              name={name}
              checked={choice === "there"}
              aria-current={currentThere ? "true" : undefined}
              onChange={() => setChoice("there")}
            />
            <span class="where-choice-text">
              <span class="where-choice-name">
                <b>{WHERE.thereTitle}</b>
                {currentThere && (
                  <span class="where-current" aria-hidden="true">
                    {t("current")}
                  </span>
                )}
              </span>
            </span>
          </label>
          {choice === "there" && (
            <div class="where-choice-body">
              {c.mode === "managed" && switching && <p class="where-line">{switching}</p>}
              <ConnectForm connection={c} onChange={props.onChange} submit="Connect" />
            </div>
          )}
        </div>
      </div>
    </section>
  );
}

function StartingPluxy() {
  return (
    <section class="where-section" aria-labelledby="where-app">
      <h2 id="where-app">{WHERE.thisApp}</h2>
      <div class="setting-group-card">
        <CoreStartRows />
      </div>
    </section>
  );
}

function ThisApp(props: { connection: Connection }) {
  return (
    <section class="where-section" aria-labelledby="where-this-app">
      <h2 id="where-this-app">{WHERE.app}</h2>
      <div class="setting-group-card">
        <AppRows connection={props.connection} />
      </div>
    </section>
  );
}

export function VersionList(props: { connection: Connection; updates?: boolean; disabled?: boolean }) {
  const c = props.connection;
  const [v, setV] = useState<Versions>();
  const [loadError, setLoadError] = useState<string>();
  const [refused, setRefused] = useState<string>();
  const [waiting, setWaiting] = useState<number>();
  const latest = useRef(0);
  useEffect(() => {
    const n = ++latest.current;
    coreVersions().then(
      (next) => {
        if (n !== latest.current) return;
        setV(next);
        setLoadError(undefined);
      },
      (e) => n === latest.current && setLoadError(String(e)),
    );
  }, [c]);
  const seq = v?.outcome?.seq ?? 0;
  const asked = waiting !== undefined && seq <= waiting;
  const disabled = asked || props.disabled === true;
  async function ask(run: () => Promise<void>) {
    setRefused(undefined);
    setWaiting(seq);
    try {
      await run();
    } catch (e) {
      setWaiting(undefined);
      setRefused(String(e));
    }
  }
  if (!v) return loadError ? <Notice tone="danger">{loadError}</Notice> : null;
  const running = c.core?.state === "running" ? c.core.version : undefined;
  const installed = new Set(v.installed.map((i) => i.id));
  const available = new Set(v.available.map((a) => a.version));
  const offered = v.available.filter((a) => !installed.has(a.version));
  const outcome = v.outcome;
  return (
    <div class="where-versions">
      {!props.updates && <h3>{VERSIONS.title}</h3>}
      <ul class="where-list">
        {c.core?.adopt && (
          <li>
            <span class="where-list-name">
              <code class="mono">{c.core.adopt}</code>
              <small>{VERSIONS.kind.adopted}</small>
            </span>
            <span class="where-list-actions">
              <Button disabled={disabled} onClick={() => ask(coreAdopt)}>
                {VERSIONS.useProgram}
              </Button>
            </span>
          </li>
        )}
        {v.installed.map((i) => (
          <li key={i.id}>
            <span class="where-list-name">
              <code class="mono">{i.id}</code>
              <small title={i.adopted_from}>{VERSIONS.kind[i.kind]}</small>
              {i.id === running ? (
                <StateChip tone="good">{VERSIONS.running}</StateChip>
              ) : (
                i.id === v.previous && <StateChip tone="muted">{VERSIONS.previous}</StateChip>
              )}
            </span>
            <span class="where-list-actions">
              {i.id !== running && (
                <Button disabled={disabled} onClick={() => ask(() => coreRollback(i.id))}>
                  {props.updates && i.id === v.previous
                    ? fill(VERSIONS.goBack, { version: i.id })
                    : VERSIONS.switchTo}
                </Button>
              )}
              {i.kind === "signed" && available.has(i.id) && (
                <Button disabled={disabled} onClick={() => ask(() => coreInstall(i.id))}>
                  {VERSIONS.installAgain}
                </Button>
              )}
            </span>
          </li>
        ))}
        {offered.map((a) => (
          <li key={a.version}>
            <span class="where-list-name">
              <code class="mono">{a.version}</code>
            </span>
            <span class="where-list-actions">
              <Button disabled={disabled} onClick={() => ask(() => coreInstall(a.version))}>
                {fill(VERSIONS.install, { version: a.version })}
              </Button>
            </span>
          </li>
        ))}
      </ul>
      {v.installed.length === 0 && !c.core?.adopt && (
        <p class="where-line">
          {VERSIONS.none} {!v.source && (props.updates ? VERSIONS.releaseListAt : VERSIONS.noList)}
        </p>
      )}
      {c.core?.pid !== undefined && c.core.state === "running" && (
        <p class="where-line">{fill(VERSIONS.process, { pid: c.core.pid })}</p>
      )}
      {v.bundled?.problem && <Notice tone="danger">{v.bundled.problem}</Notice>}
      {v.failed && (
        <Notice tone="danger">
          {fill(VERSIONS.didNotStart, { version: v.failed.version, reason: v.failed.reason })}
        </Notice>
      )}
      {v.source_error && <Notice tone="danger">{v.source_error}</Notice>}
      {asked && <p class="where-line">{VERSIONS.waiting}</p>}
      {outcome && !asked && (
        <p class="where-line">
          {outcome.result === "done"
            ? VERSIONS.done
            : outcome.result === "cancelled"
              ? VERSIONS.cancelled
              : fill(VERSIONS.failed, { reason: outcome.detail ?? "" })}
        </p>
      )}
      {loadError && <Notice tone="danger">{loadError}</Notice>}
      {refused && <Notice tone="danger">{refused}</Notice>}
    </div>
  );
}

function PathField(props: { label: string; hint: string; value: string; onInput: (v: string) => void }) {
  const id = useId();
  return (
    <div class="field" data-part="field">
      <label class="label" for={id}>
        {props.label}
        <Info label={props.label}>{props.hint}</Info>
      </label>
      <input
        id={id}
        type="text"
        value={props.value}
        autocomplete="off"
        spellcheck={false}
        onInput={(e) => props.onInput(e.currentTarget.value)}
      />
    </div>
  );
}

function OwnSources(props: { connection: Connection; onChange: (c: Connection) => void }) {
  const c = props.connection;
  const [source, setSource] = useState(c.core_source ?? "");
  const [program, setProgram] = useState(c.core_path ?? "");
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState<string>();
  const changed = source !== (c.core_source ?? "") || program !== (c.core_path ?? "");
  async function save() {
    setBusy(true);
    setProblem(undefined);
    try {
      const next = await connectionSet({
        mode: "managed",
        core_source: source || undefined,
        core_path: program || undefined,
      });
      if (next.error) setProblem(plainError(next.error));
      props.onChange(next);
    } catch (e) {
      setProblem(plainError(String(e)));
    } finally {
      setBusy(false);
    }
  }
  return (
    <form
      class="where-owner"
      aria-label={VERSIONS.releaseList}
      onSubmit={(e) => {
        e.preventDefault();
        void save();
      }}
    >
      <PathField
        label={VERSIONS.releaseList}
        hint={VERSIONS.releaseListHint}
        value={source}
        onInput={setSource}
      />
      <PathField
        label={VERSIONS.ownProgram}
        hint={VERSIONS.ownProgramHint}
        value={program}
        onInput={setProgram}
      />
      {problem && <Notice tone="danger">{problem}</Notice>}
      <Button type="submit" disabled={busy || !changed}>
        {busy ? VERSIONS.saving : VERSIONS.save}
      </Button>
    </form>
  );
}

function Advanced(props: { connection: Connection; onChange: (c: Connection) => void }) {
  const c = props.connection;
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState<string>();
  async function again() {
    setBusy(true);
    setProblem(undefined);
    try {
      const result = await keyEntry();
      if (result.status === "signed_in") props.onChange(result.connection);
      else if (result.status === "wrong_key") setProblem(plainError("This management key was not accepted."));
      else if (result.status === "error") setProblem(plainError(result.connection.error, c.ca_file));
    } catch (e) {
      setProblem(plainError(String(e), c.ca_file));
    } finally {
      setBusy(false);
    }
  }
  return (
    <details class="where-card where-advanced">
      <summary>
        {WHERE.advanced}
        <Icon name="chevron" />
      </summary>
      <div class="where-advanced-body">
        {c.mode === "managed" && (
          <>
            <VersionList connection={c} />
            <OwnSources connection={c} onChange={props.onChange} />
          </>
        )}
        {(c.mode === "local" || c.mode === "remote") && (
          <dl class="where-facts">
            <dt>{VERSIONS.key}</dt>
            <dd class="where-inline">
              {c.remembered
                ? c.key_file
                  ? c.key_save_failed
                    ? fill(VERSIONS.keyFileUnsaved, { file: c.key_file, why: c.key_save_failed })
                    : c.key_refused
                      ? fill(VERSIONS.keyFileRefused, { file: c.key_file, why: c.key_refused })
                      : fill(VERSIONS.keyFile, { file: c.key_file })
                  : VERSIONS.keyKept
                : VERSIONS.keySession}
              {c.signed_in && (
                <Button disabled={busy} onClick={again}>
                  {busy ? ACTIONS.key.busy : VERSIONS.enterAgain}
                </Button>
              )}
              {problem && <span class="where-message">{problem}</span>}
            </dd>
            {c.ca_file && (
              <>
                <dt>{VERSIONS.certificate}</dt>
                <dd>
                  <code class="mono">{c.ca_file}</code>
                </dd>
              </>
            )}
          </dl>
        )}
      </div>
    </details>
  );
}

export function ConnectionPage(props: {
  connection: Connection;
  onChange: (c: Connection) => void;
  appRows?: boolean;
}) {
  const c = props.connection;
  return (
    <>
      <PageHead title={WHERE.title} />
      <div class="where" data-mode={c.mode}>
        <Now connection={c} onChange={props.onChange} />
        {c.home === undefined && <Where connection={c} onChange={props.onChange} />}
        {c.mode === "managed" && <StartingPluxy />}
        {props.appRows && <ThisApp connection={c} />}
        <Advanced connection={c} onChange={props.onChange} />
      </div>
    </>
  );
}
