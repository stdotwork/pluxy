import type { ComponentChildren } from "preact";
import { useEffect, useId, useLayoutEffect, useRef, useState } from "preact/hooks";
import { Info } from "../../ui/kit/base";
import { Button as Control } from "../../ui/kit/base/button";
import { strings } from "../../ui/kit/strings";
import { Button, Notice } from "../../ui/kit/ui";
import { addressKind, FORM, fill, fullAddress, HINT, plainError, plainReason, WHERE } from "./connectionCopy";
import {
  type Connection,
  canChooseFiles,
  certificateChoose,
  keyEntry,
  type TailscaleDiscovery,
  tailscalePluxyMachines,
} from "./host";

const t = strings("desktopConnectForm", { current: "Current address" });

function Field(props: {
  label: string;
  about?: string;
  hint?: string;
  placeholder?: string;
  bad?: boolean;
  value: string;
  disabled?: boolean;
  focused?: boolean;
  onInput: (v: string) => void;
}) {
  const id = useId();
  const input = useRef<HTMLInputElement>(null);
  useEffect(() => {
    if (props.focused) input.current?.focus();
  }, []);
  return (
    <div class="field" data-part="field">
      <label class="label" for={id}>
        {props.label}
        {props.about && <Info label={props.label}>{props.about}</Info>}
      </label>
      <input
        id={id}
        ref={input}
        type="text"
        value={props.value}
        disabled={props.disabled}
        placeholder={props.placeholder}
        autocomplete="off"
        spellcheck={false}
        aria-describedby={props.hint ? `${id}-hint` : undefined}
        onInput={(e) => props.onInput(e.currentTarget.value)}
      />
      {props.hint && (
        <small class="hint" id={`${id}-hint`} data-bad={props.bad ? "" : undefined}>
          {props.hint}
        </small>
      )}
    </div>
  );
}

export function manageableWays(found: TailscaleDiscovery): { name: string; url: string }[] {
  return found.machines.flatMap((m) =>
    m.ways.filter((w) => w.remote_management).map((w) => ({ name: m.name, url: w.url })),
  );
}

type Look =
  | { phase: "idle" }
  | { phase: "looking" }
  | { phase: "done"; found: TailscaleDiscovery }
  | { phase: "failed" };

function Nearby(props: { disabled: boolean; onPick: (url: string) => void }) {
  const [look, setLook] = useState<Look>({ phase: "idle" });
  async function run() {
    setLook({ phase: "looking" });
    try {
      setLook({ phase: "done", found: await tailscalePluxyMachines() });
    } catch {
      setLook({ phase: "failed" });
    }
  }
  const ways = look.phase === "done" ? manageableWays(look.found) : [];
  return (
    <div class="connect-nearby" data-part="connect-nearby">
      <Control icon="share" size="small" onClick={run} disabled={props.disabled || look.phase === "looking"}>
        {look.phase === "looking" ? FORM.lookingTailscale : FORM.lookTailscale}
      </Control>
      {look.phase === "failed" && <p class="hint">{FORM.lookFailed}</p>}
      {look.phase === "done" && ways.length === 0 && (
        <p class="hint">{look.found.state === "running" ? FORM.foundNone : look.found.message}</p>
      )}
      {ways.length > 0 && (
        <ul class="connect-nearby-list">
          {ways.map((w) => (
            <li key={w.url}>
              <Button onClick={() => props.onPick(w.url)} disabled={props.disabled}>
                {fill(FORM.useWay, { name: w.name, url: w.url })}
              </Button>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}

export interface Connect {
  fields: ComponentChildren;
  submit: () => Promise<void>;
  ready: boolean;
  busy: boolean;
  problem?: string;
  current: boolean;
  note: string;
}

function originOf(address?: string): string | undefined {
  try {
    return address ? new URL(fullAddress(address)).origin : undefined;
  } catch {
    return undefined;
  }
}

export function useConnect(c: Connection, onChange: (c: Connection) => void, focused = false): Connect {
  const [address, setAddress] = useState(c.mode === "managed" ? "" : (c.url ?? ""));
  const [certificate, setCertificate] = useState(c.mode === "remote" ? (c.ca_file ?? "") : "");
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState<string>();
  const secure = /^https:/i.test(fullAddress(address));
  const file = secure ? certificate.trim() : "";
  const kind = addressKind(address, file);
  const current =
    c.signed_in &&
    !!c.target &&
    c.mode === kind.mode &&
    originOf(address) !== undefined &&
    originOf(address) === originOf(c.url) &&
    (file || undefined) === (c.mode === "remote" ? c.ca_file || undefined : undefined);
  async function choose() {
    setProblem(undefined);
    try {
      const path = await certificateChoose();
      if (path) setCertificate(path);
    } catch (e) {
      setProblem(plainError(String(e)));
    }
  }
  async function submit() {
    if (!kind.ok || !kind.mode || busy || current) return;
    setBusy(true);
    setProblem(undefined);
    try {
      const result = await keyEntry({
        mode: kind.mode,
        url: fullAddress(address),
        ca_file: kind.mode === "remote" && file ? file : undefined,
      });
      if (result.status === "signed_in") onChange(result.connection);
      else if (result.status === "wrong_key")
        setProblem(plainReason("This management key was not accepted."));
      else if (result.status === "error")
        setProblem(
          plainError(result.connection.error, file) ??
            plainReason("Could not reach pluxy, or could not read its reply."),
        );
    } catch (e) {
      setProblem(plainError(String(e), file));
    } finally {
      setBusy(false);
    }
  }
  function editAddress(value: string) {
    setProblem(undefined);
    setAddress(value);
  }
  const fields = (
    <>
      <Field
        label={FORM.address}
        value={address}
        disabled={busy}
        focused={focused}
        placeholder={HINT.example}
        hint={kind.hint}
        bad={!!address.trim() && !kind.ok}
        onInput={editAddress}
      />
      <Nearby disabled={busy} onPick={editAddress} />
      {secure && (
        <details class="connect-certificate" open={!!certificate.trim()}>
          <summary>{FORM.certificate}</summary>
          <Field
            label={FORM.certificateFile}
            value={certificate}
            disabled={busy}
            about={FORM.certificateHint}
            onInput={(value) => {
              setProblem(undefined);
              setCertificate(value);
            }}
          />
          {canChooseFiles() && (
            <Button onClick={choose} disabled={busy}>
              {FORM.choose}
            </Button>
          )}
        </details>
      )}
    </>
  );
  const note = kind.mode === "local" ? FORM.noteHere : FORM.note;
  return { fields, submit, ready: kind.ok, busy, problem, current, note };
}

export function ConnectForm(props: {
  connection: Connection;
  onChange: (c: Connection) => void;
  submit: string;
}) {
  const c = props.connection;
  const form = useConnect(c, props.onChange);
  const actions = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    if (form.problem) actions.current?.scrollIntoView?.({ block: "nearest" });
  }, [form.problem]);
  const current = c.other_core || c.unreachable || c.link === "tailscale_off" ? t("current") : FORM.connected;
  return (
    <form
      class="connect-form"
      aria-label={WHERE.thereTitle}
      onSubmit={(e) => {
        e.preventDefault();
        void form.submit();
      }}
    >
      {form.fields}
      <div class="connect-actions" ref={actions}>
        {form.problem && <Notice tone="danger">{form.problem}</Notice>}
        <Button
          type="submit"
          variant={form.current ? "quiet" : "primary"}
          disabled={form.busy || !form.ready || form.current}
        >
          {form.busy ? FORM.waiting : form.current ? current : props.submit}
        </Button>
      </div>
      {!form.current && (
        <p class="connect-note">
          {form.note} <Info label={FORM.keyAbout}>{FORM.keyWhere}</Info>
        </p>
      )}
    </form>
  );
}
