import type { ComponentChildren } from "preact";
import { useEffect, useState } from "preact/hooks";
import { AppFrame } from "../../ui/kit/appFrame";
import { Focus } from "../../ui/kit/focus";
import { LINK_FORM_ADDRESS } from "../../ui/kit/homeLink";
import { Icon } from "../../ui/kit/icons";
import { extensionPagesLabel, PLACE_ICONS, PLACES, placeLabel } from "../../ui/kit/nav";
import { StepHero } from "../../ui/kit/pages/setupStep";
import { StatePane } from "../../ui/kit/parts";
import { rich } from "../../ui/kit/strings";
import type { ThemeState } from "../../ui/kit/theme/state";
import { Button, Notice } from "../../ui/kit/ui";
import { useConnect } from "./connectForm";
import { ConnectionPage } from "./connection";
import {
  ACTIONS,
  type Act,
  FIRST,
  FORM,
  PANE,
  paneOf,
  plainError,
  plainReason,
  WHERE,
} from "./connectionCopy";
import { connectionStatus } from "./frameStatus";
import { type Connection, connectionSet, coreAdopt, coreRestart, coreStart, keyEntry } from "./host";

function Option(props: {
  icon: "computer" | "globe" | "devices";
  title: string;
  about: string;
  tag?: string;
  picked?: boolean;
  expands?: boolean;
  disabled: boolean;
  onPick: () => void;
}) {
  return (
    <button
      type="button"
      class="first-option"
      data-part="first-choice"
      data-icon={props.icon}
      data-picked={props.picked ? "" : undefined}
      aria-expanded={props.expands ? (props.picked ? "true" : "false") : undefined}
      disabled={props.disabled}
      onClick={props.onPick}
    >
      <span class="first-option-icon" aria-hidden="true">
        <Icon name={props.icon} size={20} />
      </span>
      <span class="first-option-text">
        <span class="first-option-title">
          <b>{props.title}</b>
          {props.tag && <span class="first-option-tag">{props.tag}</span>}
        </span>
        <small>{props.about}</small>
      </span>
      {!props.expands && (
        <span class="first-option-go" aria-hidden="true">
          <Icon name="arrow" size={16} />
        </span>
      )}
    </button>
  );
}

function FirstRail() {
  return (
    <div class="focus-above setup-top">
      <nav class="setup-rail" aria-label={FIRST.steps}>
        <ol>
          {FIRST.rail.map((label, i) => (
            <li key={label} data-state={i === 0 ? "now" : "todo"}>
              <span class="setup-rail-item" aria-current={i === 0 ? "step" : undefined}>
                <span class="setup-rail-mark" aria-hidden="true" />
                <span>{label}</span>
              </span>
            </li>
          ))}
        </ol>
      </nav>
    </div>
  );
}

export function FirstLaunch(props: { connection: Connection; onChange: (c: Connection) => void }) {
  const [there, setThere] = useState(false);
  const [starting, setStarting] = useState<"here" | "device">();
  const [problem, setProblem] = useState<string>();
  const connect = useConnect(props.connection, props.onChange);
  async function here(as: "here" | "device") {
    setThere(false);
    setStarting(as);
    setProblem(undefined);
    try {
      const started = await connectionSet({ mode: "managed" });
      if (as === "device") location.hash = LINK_FORM_ADDRESS;
      props.onChange(started);
    } catch (e) {
      setProblem(plainError(String(e)));
      setStarting(undefined);
    }
  }
  if (starting) {
    return (
      <Focus part="first-launch" width="wide" above={<FirstRail />}>
        <section class="first-progress" role="status" aria-live="polite">
          <div class="setup-head">
            <StepHero icon="loader" busy />
            <h1>{FIRST.startingHeading}</h1>
            <p class="setup-lead">
              {starting === "device" ? FIRST.startingAboutDevice : FIRST.startingAbout}
            </p>
          </div>
          <div class="first-progress-bar" aria-hidden="true">
            <span />
          </div>
        </section>
      </Focus>
    );
  }
  const busy = connect.busy;
  const said = there ? connect.problem : problem;
  return (
    <Focus part="first-launch" width="wide" above={<FirstRail />} below={<p>{FIRST.later}</p>}>
      <section class="first-form setup-screen" aria-labelledby="first-heading">
        <div class="setup-head">
          <StepHero icon="server" />
          <h1 id="first-heading">{FIRST.heading}</h1>
          <p class="setup-lead">{FIRST.lead}</p>
        </div>
        {props.connection.error && <p class="first-quiet">{FIRST.damaged}</p>}
        <div class="first-options">
          <Option
            icon="computer"
            title={FIRST.here.title}
            tag={FIRST.recommended}
            about={FIRST.here.about}
            disabled={busy}
            onPick={() => void here("here")}
          />
          <div class="first-option-group" data-picked={there ? "" : undefined}>
            <Option
              icon="globe"
              title={FIRST.there.title}
              about={FIRST.there.about}
              picked={there}
              expands
              disabled={busy}
              onPick={() => {
                if (!there) setProblem(undefined);
                setThere(!there);
              }}
            />
            {there && (
              <form
                class="first-there"
                aria-label={FIRST.there.title}
                onSubmit={(e) => {
                  e.preventDefault();
                  void connect.submit();
                }}
              >
                {connect.fields}
                <p class="first-note">{FORM.note}</p>
                <div class="first-there-foot">
                  <Button type="submit" variant="primary" disabled={busy || !connect.ready}>
                    {busy ? FORM.waiting : FORM.connect}
                  </Button>
                </div>
              </form>
            )}
          </div>
          <Option
            icon="devices"
            title={FIRST.device.title}
            about={FIRST.device.about}
            disabled={busy}
            onPick={() => void here("device")}
          />
        </div>
        {said && <Notice tone="danger">{said}</Notice>}
      </section>
    </Focus>
  );
}

export function NotRunningPane(props: {
  connection: Connection;
  onChange: (c: Connection) => void;
  safeMode?: boolean;
}) {
  const c = props.connection;
  const pane = paneOf(c);
  const [busy, setBusy] = useState<Act>();
  const [problem, setProblem] = useState<string>();
  const [asked, setAsked] = useState(false);
  useEffect(() => setAsked(false), [c]);
  if (!pane) return null;
  async function run(act: Act) {
    setBusy(act);
    setProblem(undefined);
    try {
      if (act === "adopt") {
        await coreAdopt();
        setAsked(true);
      } else if (act === "key") {
        const result = await keyEntry();
        if (result.status === "signed_in") props.onChange(result.connection);
        else if (result.status === "wrong_key")
          setProblem(plainReason("This management key was not accepted."));
        else if (result.status === "error") setProblem(plainError(result.connection.error, c.ca_file));
      } else {
        const next = await (act === "restart" ? coreRestart() : coreStart());
        if (next.error) setProblem(plainError(next.error, c.ca_file));
        props.onChange(next);
      }
    } catch (e) {
      setProblem(plainError(String(e), c.ca_file));
    } finally {
      setBusy(undefined);
    }
  }
  const button = (act: Act) => {
    const label = ACTIONS[act].label;
    if (act === "connect" || act === "where") return { label, href: "#/settings/connection" };
    const waiting = act === "adopt" && asked;
    const working = busy === act || waiting;
    return {
      label: working ? (ACTIONS[act].busy ?? label) : label,
      onClick: () => run(act),
      disabled: busy !== undefined || waiting,
    };
  };
  const failed = pane.tone === "danger";
  const mark = pane.working ? "refresh" : failed ? undefined : pane.key === "signed-out" ? "needsYou" : "off";
  const lines = pane.lines.map((line) =>
    pane.key === "missing" && pane.mono && line === PANE.missingWithProgram ? (
      <p key={line}>{rich(line, { path: <code class="mono">{pane.mono}</code> })}</p>
    ) : (
      <p key={line}>{line}</p>
    ),
  );
  return (
    <div
      class="not-running"
      data-tone={pane.tone}
      data-case={pane.key}
      data-working={pane.working ? "" : undefined}
    >
      <StatePane
        kind={failed ? "failed" : "empty"}
        title={pane.heading}
        mark={mark}
        details={pane.details}
        primary={pane.primary ? button(pane.primary) : undefined}
        secondary={pane.secondary ? button(pane.secondary) : undefined}
      >
        {pane.mono && pane.key !== "missing" && (
          <p>
            <code class="mono">{pane.mono}</code>
          </p>
        )}
        {pane.about && <p>{pane.about}</p>}
        {lines}
        {problem && problem !== pane.details && <Notice tone="danger">{problem}</Notice>}
      </StatePane>
      {props.safeMode && (
        <p class="not-running-safe">
          {PANE.safeMode} <a href="#/device">{PANE.openAddOns}</a>
        </p>
      )}
    </div>
  );
}

function routeOf(hash: string): "connection" | "device" | "state" {
  const path = hash.replace(/^#\/?/, "").split("?")[0] ?? "";
  if (path === "settings/connection") return "connection";
  return path === "device" || path.startsWith("device/") ? "device" : "state";
}

export function NotRunning(props: {
  connection: Connection;
  onChange: (c: Connection) => void;
  themes: ThemeState;
  brand: string;
  safeMode?: boolean;
  device: ComponentChildren;
}) {
  const c = props.connection;
  const [route, setRoute] = useState(() => routeOf(location.hash));
  useEffect(() => {
    const on = () => setRoute(routeOf(location.hash));
    window.addEventListener("hashchange", on);
    return () => window.removeEventListener("hashchange", on);
  }, []);
  const status = connectionStatus(c);
  return (
    <AppFrame
      themes={props.themes}
      brand={props.brand}
      places={PLACES.map((place) => ({ id: place, label: placeLabel(place), icon: PLACE_ICONS[place] }))}
      extensions={[]}
      extensionsLabel={extensionPagesLabel()}
      status={status}
      head={{
        title: route === "connection" ? WHERE.title : route === "device" ? "Add-ons" : status.word,
        lead:
          route === "state" ? undefined : (
            <span class="frame-crumb">
              <a href="#/">{status.word}</a>
              <span aria-hidden="true">/</span>
            </span>
          ),
      }}
      page={route}
    >
      {route === "connection" ? (
        <ConnectionPage connection={c} onChange={props.onChange} appRows />
      ) : route === "device" ? (
        props.device
      ) : (
        <NotRunningPane connection={c} onChange={props.onChange} safeMode={props.safeMode} />
      )}
    </AppFrame>
  );
}
