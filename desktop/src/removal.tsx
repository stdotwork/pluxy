import { useEffect, useState } from "preact/hooks";
import { SettingRow } from "../../ui/kit/parts";
import { Button, Notice, Switch } from "../../ui/kit/ui";
import {
  type RemovalPlan,
  type RemovalReport,
  type RemovalStep,
  removalFinish,
  removalPlan,
  removalRun,
} from "./host";

export const REMOVAL = {
  name: "Remove pluxy from this computer",
  about:
    "Disconnects your coding tools, stops pluxy and its background service, and deletes what the app keeps on this computer.",
  open: "Remove…",
  title: "Remove pluxy from this computer?",
  tools: "Disconnects every coding tool pluxy connected, and puts back its settings.",
  service: "Stops pluxy and removes its background service.",
  keys: "Removes the keys the app kept in the {store}, and the open-at-sign-in entry.",
  data: "Deletes the app's data and caches.",
  program: "Then removes the app itself.",
  programByHand: "The app's own file stays: delete it yourself afterwards.",
  keep: "Keep my sign-ins and settings",
  keepAbout:
    "Keeps the accounts you signed in to and pluxy's settings, so a later install picks them up. Everything else goes.",
  confirm: "Remove pluxy",
  cancel: "Cancel",
  working: "Disconnecting tools and stopping pluxy…",
  deleting: "Removing what the app keeps…",
  problems: "Some steps did not finish. Fix what they say and try again, or remove anyway.",
  retry: "Try again",
  anyway: "Remove anyway",
  closing: "pluxy is removed. This window closes in a few seconds.",
  incomplete: "Removal was incomplete. This window closes in a few seconds.",
  uninstalling: "The uninstaller will continue when this window closes in a few seconds.",
  closed: "pluxy could not finish removing itself. {error}",
};

const TITLES: Record<string, string> = {
  core: "Coding tools and background service",
  key: "Kept keys",
  autostart: "Open at sign-in",
  path: "PATH entry",
  data: "Data and caches",
  program: "The app",
};

type Phase =
  | { kind: "idle" }
  | { kind: "asking" }
  | { kind: "working"; text: string }
  | { kind: "problems"; report: RemovalReport }
  | { kind: "closing"; report: RemovalReport }
  | { kind: "refused"; error: string };

const failed = (r: RemovalReport) => r.steps.some((s) => s.outcome === "failed");

function Steps(props: { steps: RemovalStep[] }) {
  return (
    <ul class="removal-steps" data-part="removal-steps">
      {props.steps.map((s) => (
        <li key={s.what} data-outcome={s.outcome}>
          <b>{TITLES[s.what] ?? s.what}</b> {s.detail}
        </li>
      ))}
    </ul>
  );
}

export function RemoveRow() {
  const [phase, setPhase] = useState<Phase>({ kind: "idle" });
  const [keep, setKeep] = useState(false);
  const [plan, setPlan] = useState<RemovalPlan>();
  useEffect(() => {
    let live = true;
    removalPlan().then(
      (p) => live && setPlan(p),
      () => {},
    );
    return () => {
      live = false;
    };
  }, []);
  const go = async (earlier: RemovalStep[], check: boolean) => {
    let before = earlier;
    if (check) {
      setPhase({ kind: "working", text: REMOVAL.working });
      try {
        const first = await removalRun();
        before = first.steps;
        if (failed(first)) return setPhase({ kind: "problems", report: first });
      } catch (e) {
        return setPhase({ kind: "refused", error: String(e) });
      }
    }
    setPhase({ kind: "working", text: REMOVAL.deleting });
    try {
      const last = await removalFinish(keep);
      setPhase({ kind: "closing", report: { steps: [...before, ...last.steps] } });
    } catch (e) {
      setPhase({ kind: "refused", error: String(e) });
    }
  };
  const store = plan?.store ?? "keyring";
  return (
    <>
      <SettingRow name={REMOVAL.name} description={REMOVAL.about}>
        <Button
          variant="danger"
          disabled={phase.kind !== "idle"}
          onClick={() => setPhase({ kind: "asking" })}
        >
          {REMOVAL.open}
        </Button>
      </SettingRow>
      {phase.kind === "asking" && (
        <section class="removal" data-part="removal" aria-label={REMOVAL.title}>
          <h3>{REMOVAL.title}</h3>
          <ul>
            <li>{REMOVAL.tools}</li>
            <li>{REMOVAL.service}</li>
            <li>{REMOVAL.keys.replace("{store}", store)}</li>
            <li>{REMOVAL.data}</li>
            <li>{plan?.program === "uninstaller" ? REMOVAL.program : REMOVAL.programByHand}</li>
          </ul>
          <Switch label={REMOVAL.keep} hint={REMOVAL.keepAbout} checked={keep} onChange={setKeep} />
          <p class="actions">
            <Button variant="danger" onClick={() => go([], true)}>
              {REMOVAL.confirm}
            </Button>{" "}
            <Button onClick={() => setPhase({ kind: "idle" })}>{REMOVAL.cancel}</Button>
          </p>
        </section>
      )}
      {phase.kind === "working" && <Notice tone="info">{phase.text}</Notice>}
      {phase.kind === "problems" && (
        <section class="removal" data-part="removal" aria-label={REMOVAL.title}>
          <Notice tone="danger">{REMOVAL.problems}</Notice>
          <Steps steps={phase.report.steps} />
          <p class="actions">
            <Button onClick={() => go([], true)}>{REMOVAL.retry}</Button>{" "}
            <Button variant="danger" onClick={() => go(phase.report.steps, false)}>
              {REMOVAL.anyway}
            </Button>{" "}
            <Button onClick={() => setPhase({ kind: "idle" })}>{REMOVAL.cancel}</Button>
          </p>
        </section>
      )}
      {phase.kind === "closing" && (
        <section class="removal" data-part="removal" aria-label={REMOVAL.title}>
          {failed(phase.report) ? (
            <Notice tone="warn">{REMOVAL.incomplete}</Notice>
          ) : (
            <Notice tone="ok">
              {phase.report.steps.some((s) => s.what === "program") ? REMOVAL.uninstalling : REMOVAL.closing}
            </Notice>
          )}
          <Steps steps={phase.report.steps} />
        </section>
      )}
      {phase.kind === "refused" && (
        <Notice tone="danger">{REMOVAL.closed.replace("{error}", phase.error)}</Notice>
      )}
    </>
  );
}
