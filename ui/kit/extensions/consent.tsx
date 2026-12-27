import { useState } from "preact/hooks";
import { problem } from "../api";
import type { Gate, Installed, Package } from "../api/packages";
import { Button, CopyButton, Dialog, Group, GroupLabel, GroupRow, StateChip } from "../base";
import { Icon } from "../icons";
import { strings } from "../strings";
import { useKit } from "../ui";
import {
  gateCan,
  gateTrust,
  nameOfSource,
  publisherOf,
  sourceText,
  titleOf,
  trustAbout,
  trustLabel,
} from "./catalog";

const t = strings("extensions.consent", {
  installTitle: "Install {name}?",
  tryTitle: "Try {name}?",
  updateTitle: "Update {name} to {version}?",
  who: "by {publisher}",
  version: "version {version}",
  from: "from {source}",
  tryLead: "It runs until pluxy restarts, then it is gone unless you keep it.",
  checksum: "Check the SHA-256 checksum",
  compare: "Compare this with the checksum from a source you trust. If they differ, cancel.",
  copy: "Copy checksum",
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
  const trust = gateTrust(g);
  return (
    <Dialog
      open
      onClose={() => {
        if (!props.busy) props.onCancel();
      }}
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
          <p class="ext-dialog-note" data-tone="warn" role="alert">
            <Icon name="alert" size={16} />
            {props.notice}
          </p>
        )}
        <div class="ext-consent-package">
          <span class="ext-consent-mark">
            <Icon name="extensions" size={20} />
          </span>
          <div class="ext-consent-copy">
            {g.summary && <p class="ext-consent-summary">{g.summary}</p>}
            <p class="ext-consent-facts">{facts.join(" · ")}</p>
          </div>
        </div>
        <div class="ext-consent-trust">
          <Icon name="shield" size={18} />
          <div class="ext-consent-copy">
            <StateChip tone="warn">{trustLabel(trust)}</StateChip>
            <p>{trustAbout(trust)}</p>
          </div>
        </div>
        {props.mode === "try" && (
          <p class="ext-dialog-note" data-tone="info">
            <Icon name="clock" size={16} />
            {t("tryLead")}
          </p>
        )}
        <div class="ext-consent-permissions">
          <GroupLabel>{t("canHead")}</GroupLabel>
          <Group label={t("canHead")}>
            {can.map((line) => (
              <GroupRow key={line} title={line} lead={<Icon name="chevron" size={14} />} />
            ))}
          </Group>
        </div>
        {g.sha256 && (
          <details class="ext-checksum">
            <summary>{t("checksum")}</summary>
            <p>{t("compare")}</p>
            <div>
              <code>{g.sha256}</code>
              <CopyButton value={g.sha256} name={t("copy")} />
            </div>
          </details>
        )}
        {props.cannotBind && (
          <p class="ext-dialog-note" data-tone="bad" role="alert">
            <Icon name="alertCircle" size={16} />
            {t("cannotBind")}
          </p>
        )}
        {props.error && (
          <p class="ext-dialog-note" data-tone="bad" role="alert">
            <Icon name="alertCircle" size={16} />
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
  const [queue, setQueue] = useState<Phase<P>[]>([]);
  const phase = queue[0] ?? { kind: "idle" };
  const setPhase = (next: Phase<P>) => setQueue((q) => [next, ...q.slice(1)]);
  const advance = () => setQueue((q) => q.slice(1));
  const clear = () => setQueue([]);
  const finish = async (r: Installed<P>, attempt: Attempt<P>, asked?: Gate) => {
    if (asked && r.kind === "failed" && r.reply.status === 409 && r.reply.error?.code === "changed") {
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
      advance();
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
      clear();
      unauthorized();
      return;
    }
    const message = problem(r.reply) ?? "";
    if (asked) setPhase({ kind: "asking", attempt, gate: asked, busy: false, error: message });
    else setPhase({ kind: "failed", message });
  };
  const ask = (attempt: Attempt<P>, gate: Gate) =>
    setQueue((q) => [...q, { kind: "asking", attempt, gate, busy: false }]);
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
  const dialog =
    phase.kind === "asking" ? (
      <ConsentDialog
        key={phase.gate.id ?? phase.gate.source.id}
        gate={phase.gate}
        mode={phase.attempt.mode}
        name={phase.attempt.name}
        busy={phase.busy}
        error={phase.error}
        notice={phase.notice}
        cannotBind={phase.attempt.cannotBind}
        onCancel={advance}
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
    clear,
  };
}
