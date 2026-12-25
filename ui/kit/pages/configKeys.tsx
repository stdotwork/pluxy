import { useEffect, useRef, useState } from "preact/hooks";
import { problem } from "../api";
import { Button as BaseButton } from "../base";
import type { Host } from "../host";
import { Icon } from "../icons";
import { SettingRow } from "../parts";
import { usePrivacy } from "../privacy";
import { rich, strings } from "../strings";
import { Button, ConfirmButton, Notice, useCopy, useKit } from "../ui";

const t = strings("configKeys", {
  management: "Management key",
  managementAbout:
    "The password of this page. Replace it if someone else may have seen it; every other window and command must then sign in again.",
  replace: "Replace key",
  confirmReplace: "Yes, replace key",
  unavailable: "Replace it with {command} on the computer pluxy runs on.",
  newManagement: "New management key",
  newManagementNote: "This browser already uses it. Copy it now: it is not shown again.",
  replacedApart: "Replaced. The app showed the new key once in its own window.",
  noAnswer:
    "pluxy did not answer, so the key may have been replaced. Sign in again with the old key. If it is refused, run {command} on the computer pluxy runs on: it makes a new key and shows it once.",
  once: "Copy this key now. pluxy hides it once you close this notice or leave the tab.",
  copy: "Copy",
  copied: "Copied",
  close: "Close",
  copyFailed: "Could not copy. Select the key and copy it manually.",
});

const ROTATE_KEY = "pluxy key rotate-management --show-key";

export type Replaced =
  | { kind: "key"; id: number; value: string; seen: boolean }
  | { kind: "apart"; warning?: string }
  | { kind: "noAnswer" }
  | { kind: "failed"; error: string };

interface ReplaceEvents {
  replaced: () => void;
  refused: () => void;
}

interface KeyStore {
  pending: boolean;
  outcome?: Replaced;
  next: number;
  events?: ReplaceEvents;
  listeners: Set<() => void>;
}
const stores = new WeakMap<Host, KeyStore>();
function keyStore(host: Host): KeyStore {
  let store = stores.get(host);
  if (!store) {
    store = { pending: false, next: 0, listeners: new Set() };
    stores.set(host, store);
  }
  return store;
}

export function useReplaceKey(events: ReplaceEvents) {
  const { host, api, unauthorized } = useKit();
  const store = keyStore(host);
  store.events = events;
  const mine = useRef(events);
  mine.current = events;
  const [, redraw] = useState(0);
  useEffect(() => {
    const listener = () => redraw((n) => n + 1);
    store.listeners.add(listener);
    return () => {
      store.listeners.delete(listener);
      if (store.events === mine.current) store.events = undefined;
    };
  }, [store]);
  const update = (change: (s: KeyStore) => Partial<KeyStore>) => {
    Object.assign(store, change(store));
    for (const listener of store.listeners) listener();
  };
  const settle = (outcome: Replaced | undefined) => update(() => ({ pending: false, outcome }));
  const replace = async () => {
    update(() => ({ pending: true, outcome: undefined }));
    const reply = await api.rotateManagementKey();
    if (reply.status === 401) {
      settle(undefined);
      return unauthorized();
    }
    if (reply.status === 0) return settle({ kind: "noAnswer" });
    const why = problem(reply);
    if (why !== undefined) {
      settle({ kind: "failed", error: why });
      if (reply.status === 422) store.events?.refused();
      return;
    }
    if (!reply.body) return settle(undefined);
    const value = reply.body.value;
    settle(
      value
        ? { kind: "key", id: ++store.next, value, seen: false }
        : { kind: "apart", warning: reply.error?.message },
    );
    store.events?.replaced();
  };
  return {
    outcome: store.outcome,
    pending: store.pending,
    replace,
    seen: () =>
      update((s) => ({ outcome: s.outcome?.kind === "key" ? { ...s.outcome, seen: true } : s.outcome })),
    close: () => update(() => ({ outcome: undefined })),
    left: () =>
      update((s) => ({ outcome: s.outcome?.kind === "key" && s.outcome.seen ? undefined : s.outcome })),
  };
}
export type ReplaceKey = ReturnType<typeof useReplaceKey>;

export function KeyNotice(props: {
  title: string;
  value: string;
  note?: string;
  close: () => void;
  seen: () => void;
}) {
  const { state, copy } = useCopy(props.value);
  const ref = useRef<HTMLElement>(null);
  useEffect(() => {
    ref.current?.focus();
    props.seen();
  }, []);
  return (
    <section
      ref={ref}
      tabIndex={-1}
      class="config-key-notice"
      data-part="key-notice"
      aria-label={props.title}
    >
      <div class="config-key-head">
        <span class="config-key-icon" aria-hidden="true">
          <Icon name="key" size={16} />
        </span>
        <span class="config-key-text">
          <strong>{props.title}</strong>
          <span>{props.note ?? t("once")}</span>
        </span>
        <BaseButton size="small" variant="ghost" icon="close" label={t("close")} onClick={props.close} />
      </div>
      <div class="config-key-well">
        <code data-part="key-value">{props.value}</code>
        <BaseButton size="small" icon={state === "copied" ? "check" : "copy"} onClick={copy}>
          {t("copy")}
        </BaseButton>
      </div>
      <span role="status" class="config-key-copied">
        {state === "copied" ? t("copied") : ""}
      </span>
      {state === "failed" && <Notice tone="danger">{t("copyFailed")}</Notice>}
    </section>
  );
}

const command = (c: string) => <code class="mono">{c}</code>;

export function ManagementKey(props: { state: ReplaceKey; configKey?: string; disabled?: string }) {
  const { host } = useKit();
  const p = usePrivacy();
  const can = host.features.has("rotateManagementKey");
  const asks = !host.features.has("confirmsKeyReplacement");
  const o = props.state.outcome;
  const why = props.disabled ?? (can ? undefined : t("unavailable", { command: ROTATE_KEY }));
  const off = !!why || props.state.pending || o?.kind === "noAnswer" || o?.kind === "key";
  const said = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (o && o.kind !== "key") said.current?.scrollIntoView?.({ block: "nearest" });
  }, [o]);
  return (
    <>
      <SettingRow
        name={t("management")}
        description={t("managementAbout")}
        configKey={props.configKey}
        disabled={why}
      >
        {asks ? (
          <ConfirmButton
            variant="quiet"
            confirmLabel={t("confirmReplace")}
            disabled={off}
            onConfirm={props.state.replace}
          >
            {t("replace")}
          </ConfirmButton>
        ) : (
          <Button variant="quiet" disabled={off} onClick={props.state.replace}>
            {t("replace")}
          </Button>
        )}
      </SettingRow>
      {o?.kind === "key" && (
        <KeyNotice
          key={o.id}
          title={t("newManagement")}
          note={t("newManagementNote")}
          value={o.value}
          close={props.state.close}
          seen={props.state.seen}
        />
      )}
      {o && o.kind !== "key" && (
        <div ref={said} class="config-key-said">
          {o.kind === "apart" && <Notice tone="ok">{t("replacedApart")}</Notice>}
          {o.kind === "apart" && o.warning && <Notice tone="warn">{p.text(o.warning)}</Notice>}
          {o.kind === "noAnswer" && (
            <Notice tone="warn">
              {rich(t("noAnswer", { command: "{command}" }), { command: command(ROTATE_KEY) })}
            </Notice>
          )}
          {o.kind === "failed" && <Notice tone="danger">{p.text(o.error)}</Notice>}
        </div>
      )}
    </>
  );
}
