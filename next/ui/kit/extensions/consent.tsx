import { useState } from "preact/hooks";
import { problem } from "../api";
import type { Gate, Installed, Package } from "../api/packages";
import { Button, Dialog } from "../base";
import { Icon } from "../icons";
import { strings } from "../strings";
import { useKit } from "../ui";
import { gateCan, gateTrust, nameOfSource, publisherOf, sourceText, titleOf, trustAbout } from "./catalog";

const t = strings("extensions.consent", {
  installTitle: "Install {name}?",
  tryTitle: "Try {name}?",
  updateTitle: "Update {name} to {version}?",
  who: "by {publisher}",
  version: "version {version}",
  from: "from {source}",
  tryLead: "It runs until pluxy restarts, then it is gone unless you keep it.",
  canHead: "If you go ahead, it:",
  installConfirm: "Install anyway",
  tryConfirm: "Try anyway",
  updateConfirm: "Update anyway",
  cancel: "Cancel",
  close: "Close",
  cannotBind:
    "pluxy has no checksum for this package, so it cannot install exactly what you were shown from here. Install it from the Extensions page.",
  failed: "Could not finish: {reason}",
  changed:
    "It changed after you were shown it, so nothing was installed. This is what it is now: look at it again before you go ahead.",
});

export type Mode = "install" | "try" | "update";

export interface Consent {
  sha256?: string;
  version?: string;
}

export interface Attempt<P = Package> {
  mode: Mode;
  name?: string;
  cannotBind?: boolean;
  run: (consent?: Consent) => Promise<Installed<P>>;
}

export function ConsentDialog(props: {
  gate: Gate;
  mode: Mode;
  name?: string;
  busy: boolean;
  error?: string;
  notice?: string;
  cannotBind?: boolean;
  onCancel: () => void;
  onConfirm: () => void;
}) {
  const g = props.gate;
  const id = g.id ?? g.source.id ?? "";
  const name =
    g.title?.trim() || props.name || (id ? titleOf(id) : nameOfSource(g.source) || sourceText(g.source));
  const title =
    props.mode === "try"
      ? t("tryTitle", { name })
      : props.mode === "update"
        ? t("updateTitle", { name, version: g.version ?? "" })
        : t("installTitle", { name });
  const facts = [
    id ? t("who", { publisher: publisherOf(id) }) : "",
    g.version && props.mode !== "update" ? t("version", { version: g.version }) : "",
    t("from", { source: sourceText(g.source) }),
  ].filter(Boolean);
  const can = gateCan(g);
  return (
    <Dialog
      open
      onClose={props.onCancel}
      title={title}
      actions={
        <>
          <Button variant="ghost" onClick={props.onCancel} disabled={props.busy}>
            {props.cannotBind ? t("close") : t("cancel")}
          </Button>
          {!props.cannotBind && (
            <Button variant="primary" busy={props.busy} disabled={props.busy} onClick={props.onConfirm}>
              {props.mode === "try"
                ? t("tryConfirm")
                : props.mode === "update"
                  ? t("updateConfirm")
                  : t("installConfirm")}
            </Button>
          )}
        </>
      }
    >
      <div class="ext-consent" data-part="consent">
        {props.notice && (
          <p class="ext-consent-error" role="alert">
            {props.notice}
          </p>
        )}
        <p class="ext-consent-facts">{facts.join(" · ")}</p>
        {g.summary && <p class="ext-consent-summary">{g.summary}</p>}
        <p class="ext-consent-tier" data-tier="unverified">
          <Icon name="info" size={14} />
          <span>{trustAbout(gateTrust(g))}</span>
        </p>
        {props.mode === "try" && <p class="ext-consent-try">{t("tryLead")}</p>}
        <p class="ext-consent-head">{t("canHead")}</p>
        <ul class="ext-can" aria-label={t("canHead")}>
          {can.map((line) => (
            <li key={line}>{line}</li>
          ))}
        </ul>
        {props.cannotBind && (
          <p class="ext-consent-error" role="alert">
            {t("cannotBind")}
          </p>
        )}
        {props.error && (
          <p class="ext-consent-error" role="alert">
            {t("failed", { reason: props.error })}
          </p>
        )}
      </div>
    </Dialog>
  );
}

type Phase<P> =
  | { kind: "idle" }
  | { kind: "busy"; attempt: Attempt<P> }
  | { kind: "asking"; attempt: Attempt<P>; gate: Gate; busy: boolean; error?: string; notice?: string }
  | { kind: "failed"; message: string };

export function useInstaller<P = Package>(done: (p: P, mode: Mode) => void) {
  const { unauthorized, extensionsChanged, toasts } = useKit();
  const [phase, setPhase] = useState<Phase<P>>({ kind: "idle" });
  const finish = async (r: Installed<P>, attempt: Attempt<P>, asked?: Gate) => {
    if (asked && r.kind === "failed" && r.reply.status === 409 && r.reply.error?.code === "conflict") {
      const again = await attempt.run();
      if (
        again.kind === "gate" &&
        (again.gate.sha256 !== asked.sha256 || again.gate.version !== asked.version)
      ) {
        setPhase({ kind: "asking", attempt, gate: again.gate, busy: false, notice: t("changed") });
        return;
      }
      if (again.kind !== "gate") r = again;
    }
    if (r.kind === "done") {
      setPhase({ kind: "idle" });
      extensionsChanged();
      done(r.package, attempt.mode);
      if (r.notice) toasts?.show({ kind: "note", tone: "warn", title: r.notice });
      return;
    }
    if (r.kind === "gate") {
      setPhase({ kind: "asking", attempt, gate: r.gate, busy: false });
      return;
    }
    if (r.reply.status === 401) {
      setPhase({ kind: "idle" });
      unauthorized();
      return;
    }
    const message = problem(r.reply) ?? "";
    if (asked) setPhase({ kind: "asking", attempt, gate: asked, busy: false, error: message });
    else setPhase({ kind: "failed", message });
  };
  const ask = (attempt: Attempt<P>, gate: Gate) => setPhase({ kind: "asking", attempt, gate, busy: false });
  const start = async (attempt: Attempt<P>) => {
    setPhase({ kind: "busy", attempt });
    await finish(await attempt.run(), attempt);
  };
  const confirm = async () => {
    if (phase.kind !== "asking") return;
    const { attempt, gate } = phase;
    setPhase({ ...phase, busy: true, error: undefined, notice: undefined });
    await finish(await attempt.run({ sha256: gate.sha256, version: gate.version }), attempt, gate);
  };
  const cancel = () => setPhase({ kind: "idle" });
  const dialog =
    phase.kind === "asking" ? (
      <ConsentDialog
        gate={phase.gate}
        mode={phase.attempt.mode}
        name={phase.attempt.name}
        busy={phase.busy}
        error={phase.error}
        notice={phase.notice}
        cannotBind={phase.attempt.cannotBind}
        onCancel={cancel}
        onConfirm={confirm}
      />
    ) : null;
  const busyMode = phase.kind === "busy" ? phase.attempt.mode : undefined;
  return {
    start,
    ask,
    dialog,
    busy: phase.kind === "busy" || (phase.kind === "asking" && phase.busy),
    busyMode,
    error: phase.kind === "failed" ? phase.message : undefined,
    clear: cancel,
  };
}
