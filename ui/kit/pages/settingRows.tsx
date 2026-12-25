import type { ComponentChildren } from "preact";
import { useContext, useEffect, useRef, useState } from "preact/hooks";
import type { ConfigDocument } from "../api/config";
import type { CoreSettings } from "../api/settings";
import type { Reply } from "../host";
import { isLoopbackHost } from "../loopback";
import { SettingRow, useSetting } from "../parts";
import { usePrivacy } from "../privacy";
import { Button, Switch, useKit } from "../ui";
import { movedOrigin, parseListen, type Warning } from "./configAccess.rules";
import { ConfigDialog } from "./configDialog";
import { configText as t } from "./configStrings";
import type { ChangeSetting } from "./coreSettings";
import { fromShown, numberText, parseNumber, settingAt } from "./routing.rules";
import { defaultOf, type Field, isDefault, sameValue, valueText } from "./settingFields";
import { MoreSettings } from "./settingGroup";
import { configKeyOf, lockedBecause, SettingsSchemaContext, useSettingInfo } from "./settingsSchema";

export interface RowProps {
  field: Field;
  settings: CoreSettings;
  format?: ConfigDocument["format"];
  disabled?: string;
  change: ChangeSetting;
  reload?: () => void;
  warning?: (key: string, value: unknown) => Warning | undefined;
  ask?: (warning: Warning) => Promise<boolean>;
}

const PROXY = "proxy_url";
const LISTEN = "listen";
const TLS_ENABLE = "tls.enable";

export function savedValue(settings: CoreSettings, key: string): unknown {
  if (key === LISTEN && settings.listen_after_restart !== undefined) return settings.listen_after_restart;
  if (key.startsWith("tls.") && settings.tls_after_restart) {
    const sub = key.slice(4) as keyof CoreSettings["tls"];
    return settings.tls_after_restart[sub];
  }
  return settingAt(settings, key);
}

function proxyShown(saved: string): { address: string; login: boolean } {
  const m = /^([a-z][a-z0-9+.-]*:\/\/)redacted(?::redacted)?@(.*)$/i.exec(saved);
  return m ? { address: `${m[1]}${m[2]}`, login: true } : { address: saved, login: false };
}

function ownLogin(text: string) {
  const m = /^[a-z][a-z0-9+.-]*:\/\/([^/@\s]*)@/i.exec(text);
  return !!m && !/^redacted(?::redacted)?$/i.test(m[1] ?? "");
}

function parseLines(text: string): string[] {
  return text
    .split(/\r?\n/)
    .map((line) => line.trim())
    .filter((line) => line.length > 0);
}

function sameList(a: readonly string[], b: readonly string[]): boolean {
  return a.length === b.length && a.every((v, i) => v === b[i]);
}

const sleep = (ms: number) => new Promise<void>((done) => setTimeout(done, ms));

async function answersAt(origin: string): Promise<boolean> {
  for (let tries = 0; tries < 60; tries++) {
    try {
      await fetch(`${origin}/healthz`, { mode: "no-cors", cache: "no-store" });
      return true;
    } catch {
      await sleep(500);
    }
  }
  return false;
}

export function RestartCoreButton(props: { reload?: () => void; canRestart?: boolean }) {
  const { api, host } = useKit();
  const [restarting, setRestarting] = useState(false);
  const [error, setError] = useState<string>();
  const live = useRef(true);
  useEffect(() => {
    live.current = true;
    return () => {
      live.current = false;
    };
  }, []);
  const canUseApi = !host.restartCore && props.canRestart === true;
  if (!host.restartCore && !canUseApi) return null;
  const restart = async () => {
    setRestarting(true);
    setError(undefined);
    try {
      if (host.restartCore) {
        await host.restartCore();
      } else {
        const reply = await api.restartCore();
        if (reply.status < 200 || reply.status >= 300) {
          throw new Error(reply.error?.message ?? t("restartRefused", { status: reply.status }));
        }
        const moved = movedOrigin(host.address, reply.body?.listen);
        const origin = moved ?? host.address;
        if (origin) {
          await sleep(1000);
          if (!(await answersAt(origin))) throw new Error(t("restartNoAnswer"));
        }
        if (moved && typeof location !== "undefined") {
          location.assign(`${moved}${location.pathname}${location.search}${location.hash}`);
          return;
        }
      }
      if (live.current) props.reload?.();
    } catch (e) {
      if (live.current) setError(e instanceof Error ? e.message : String(e));
    } finally {
      if (live.current) setRestarting(false);
    }
  };
  return (
    <>
      <Button variant="quiet" disabled={restarting} onClick={() => void restart()}>
        {restarting ? t("restarting") : t("restartNow")}
      </Button>
      {error && <span class="setting-why">{error}</span>}
    </>
  );
}

function Row(
  props: RowProps & {
    note?: string;
    restartPending?: boolean;
    saving: boolean;
    saved: boolean;
    error?: string;
    reset: (value: unknown) => void;
    children: ComponentChildren;
  },
) {
  const f = props.field;
  const p = usePrivacy();
  const info = useSettingInfo(f.key);
  const note = props.note ?? f.note;
  const usual = info && defaultOf(f.key, info.default);
  const changed = info && !isDefault(f.key, savedValue(props.settings, f.key), info.default);
  const disabled = props.disabled ?? lockedBecause(info, props.format, p) ?? f.disabled;
  return (
    <SettingRow
      name={f.name}
      description={f.about}
      note={note}
      noteAction={
        props.restartPending ? (
          <RestartCoreButton reload={props.reload} canRestart={props.settings.can_restart} />
        ) : undefined
      }
      configKey={configKeyOf(f.key, info, props.format)}
      usually={changed ? valueText(f.key, usual) : undefined}
      onReset={() => props.reset(usual)}
      restart={info?.restart}
      saving={props.saving}
      saved={props.saved}
      error={props.error}
      disabled={disabled}
    >
      {props.children}
    </SettingRow>
  );
}

export function tlsNote(settings: CoreSettings): string | undefined {
  if (!settings.tls_after_restart) return undefined;
  return t("tlsWaits", { now: settings.tls.enable ? "https" : "http" });
}

export function SwitchRow(props: RowProps) {
  const f = props.field;
  const usual = useSettingInfo(f.key)?.default;
  const on = f.switchValues?.on ?? true;
  const off = f.switchValues?.off ?? false;
  const s = useSetting(sameValue(savedValue(props.settings, f.key) ?? usual, on), (checked: boolean) =>
    props.change(f.key, checked ? on : off),
  );
  const [, redraw] = useState(0);
  const change = async (checked: boolean) => {
    const warning = props.warning?.(f.key, checked ? on : off);
    if (warning && props.ask && !(await props.ask(warning))) return redraw((n) => n + 1);
    void s.set(checked);
  };
  return (
    <Row
      {...props}
      note={f.key === TLS_ENABLE ? tlsNote(props.settings) : undefined}
      restartPending={f.key === TLS_ENABLE && !!props.settings.tls_after_restart}
      saving={s.saving}
      saved={s.saved}
      error={s.error}
      reset={(value) => void change(sameValue(value, on))}
    >
      <Switch label={f.name} checked={s.value} onChange={(on) => void change(on)} />
    </Row>
  );
}

export function listenNote(settings: CoreSettings): string | undefined {
  const waiting = settings.listen_after_restart;
  const notes: string[] = [];
  if (waiting) notes.push(t("listenWaits", { now: settings.listen }));
  const next = parseListen(waiting ?? settings.listen ?? "");
  if (next && !isLoopbackHost(next.host) && settings.management_allow_remote === false)
    notes.push(t("listenNeedsRemote"));
  return notes.length ? notes.join(" ") : undefined;
}

export function FieldRow(props: RowProps) {
  const f = props.field;
  const usual = useSettingInfo(f.key)?.default;
  const raw = savedValue(props.settings, f.key) ?? usual;
  const saved = f.kind === "number" ? numberText(raw, f.perShown) : String(raw ?? "");
  const proxy = f.key === PROXY ? proxyShown(saved) : undefined;
  const shownValue = proxy ? proxy.address : saved;
  const lostReply = useRef(false);
  const s = useSetting<string>(
    shownValue,
    async (text) => {
      let reply: Reply<CoreSettings> | string;
      if (f.kind === "text") reply = await props.change(f.key, text.trim());
      else {
        const n = parseNumber({ ...f, min: f.min ?? 0, whole: f.whole ?? !f.perShown }, text);
        reply = "error" in n ? n.error : await props.change(f.key, fromShown(n.value, f.perShown));
      }
      lostReply.current = typeof reply !== "string" && reply.status === 0;
      return reply;
    },
    { keepOnError: true },
  );
  const [draft, setDraft] = useState(shownValue);
  const draftNow = useRef(draft);
  draftNow.current = draft;
  const base = useRef<string | null>(shownValue);
  const pending = useRef(0);
  const unanswered = useRef<string | undefined>(undefined);
  const [lost, setLost] = useState(false);
  const [refused, setRefused] = useState<string>();
  const [round, setRound] = useState(0);
  const shown = useRef({ value: shownValue, round });
  useEffect(() => {
    const valueChanged = shown.current.value !== shownValue;
    if (!valueChanged && shown.current.round === round) return;
    shown.current = { value: shownValue, round };
    if (pending.current > 0) return;
    unanswered.current = undefined;
    if (!valueChanged && s.error) return;
    if (draftNow.current !== base.current) return;
    base.current = shownValue;
    setDraft(shownValue);
  }, [shownValue, round, s.error]);
  const commit = (text = draft) => {
    if (text === unanswered.current) return;
    if (text === shownValue && base.current !== null) return;
    setRefused(undefined);
    const typed = text.trim();
    if (proxy?.login && typed !== saved && /^[a-z][a-z0-9+.-]*:\/\//i.test(typed) && !ownLogin(typed)) {
      setRefused(t("proxyNeedsLogin"));
      return;
    }
    if (f.key === LISTEN && !parseListen(typed)) {
      setRefused(t("listenInvalid"));
      return;
    }
    const send = () => {
      base.current = text;
      unanswered.current = text;
      pending.current++;
      setLost(false);
      void s.set(text).then(() => {
        pending.current--;
        if (pending.current === 0 && lostReply.current) {
          base.current = null;
          setLost(true);
        }
        setRound((n) => n + 1);
      });
    };
    const warning = props.warning?.(f.key, typed);
    if (!warning || !props.ask) return send();
    void props.ask(warning).then((go) => {
      if (go) return send();
      base.current = shownValue;
      setDraft(shownValue);
    });
  };
  const input = {
    "aria-label": f.name,
    placeholder: f.placeholder,
    value: draft,
    onInput: (e: Event) => {
      const typed = (e.currentTarget as HTMLInputElement).value;
      draftNow.current = typed;
      setDraft(typed);
      setRefused(undefined);
    },
    onBlur: () => commit(),
    onKeyDown: (e: KeyboardEvent) => {
      if (e.key === "Enter") {
        e.preventDefault();
        commit();
      }
    },
  };
  return (
    <Row
      {...props}
      note={proxy?.login ? t("proxySaved") : f.key === LISTEN ? listenNote(props.settings) : undefined}
      restartPending={f.key === LISTEN && !!props.settings.listen_after_restart}
      saving={s.saving}
      saved={s.saved}
      error={refused ?? (lost ? t("noAnswerRow") : s.error)}
      reset={(value) => {
        const text = f.kind === "number" ? numberText(value, f.perShown) : String(value ?? "");
        draftNow.current = text;
        setDraft(text);
        commit(text);
      }}
    >
      {f.kind === "number" ? (
        <input
          type="number"
          min={f.min ?? 0}
          max={f.max}
          step={f.perShown ? "any" : undefined}
          data-slot="input"
          class="config-number"
          {...input}
        />
      ) : (
        <input type="text" data-slot="input" class="config-text" spellcheck={false} {...input} />
      )}
    </Row>
  );
}

export function ListRow(props: RowProps) {
  const f = props.field;
  const raw = savedValue(props.settings, f.key);
  const savedItems = Array.isArray(raw) ? raw.map(String) : [];
  const savedText = savedItems.join("\n");
  const lostReply = useRef(false);
  const okReply = useRef(false);
  const s = useSetting<string>(savedText, async (text) => {
    const reply = await props.change(f.key, parseLines(text));
    lostReply.current = reply.status === 0;
    okReply.current = reply.status >= 200 && reply.status < 300;
    return reply;
  });
  const [draft, setDraft] = useState(savedText);
  const draftNow = useRef(draft);
  draftNow.current = draft;
  const base = useRef<string | null>(savedText);
  const pending = useRef(0);
  const lastBlurSent = useRef<string | undefined>(undefined);
  const [lost, setLost] = useState(false);
  const [round, setRound] = useState(0);
  const shown = useRef({ value: savedText, round });
  useEffect(() => {
    if (shown.current.value === savedText && shown.current.round === round) return;
    shown.current = { value: savedText, round };
    if (pending.current > 0) return;
    if (draftNow.current !== base.current) return;
    base.current = savedText;
    lastBlurSent.current = undefined;
    setDraft(savedText);
  }, [savedText, round]);
  const dirty = !sameList(parseLines(draft), savedItems);
  const commit = (fromBlur: boolean) => {
    if (pending.current > 0) return;
    const text = draftNow.current;
    const items = parseLines(text);
    if (sameList(items, savedItems) && base.current !== null) return;
    if (fromBlur && text === lastBlurSent.current) return;
    lastBlurSent.current = text;
    pending.current++;
    setLost(false);
    okReply.current = false;
    void s.set(text).then(() => {
      pending.current--;
      if (pending.current === 0) {
        if (okReply.current) {
          base.current = text;
          lastBlurSent.current = undefined;
        } else if (lostReply.current) {
          base.current = null;
          setLost(true);
        }
      }
      setRound((n) => n + 1);
    });
  };
  return (
    <Row
      {...props}
      saving={s.saving}
      saved={s.saved}
      error={lost ? t("noAnswerList") : s.error}
      reset={(value) => {
        const text = Array.isArray(value) ? value.map(String).join("\n") : "";
        draftNow.current = text;
        setDraft(text);
        commit(false);
      }}
    >
      <div class="config-list">
        <textarea
          aria-label={f.name}
          placeholder={f.placeholder}
          class="config-list-input"
          rows={3}
          spellcheck={false}
          value={draft}
          onInput={(e) => {
            const typed = (e.currentTarget as HTMLTextAreaElement).value;
            draftNow.current = typed;
            setDraft(typed);
          }}
          onBlur={() => commit(true)}
        />
        <Button disabled={!dirty || s.saving} onClick={() => commit(false)}>
          {t("save")}
        </Button>
      </div>
    </Row>
  );
}

export function FieldRows(props: Omit<RowProps, "field"> & { fields: Field[] }) {
  return (
    <>
      {props.fields.map((field) =>
        field.kind === "switch" ? (
          <SwitchRow key={field.key} {...props} field={field} />
        ) : field.kind === "list" ? (
          <ListRow key={field.key} {...props} field={field} />
        ) : (
          <FieldRow key={field.key} {...props} field={field} />
        ),
      )}
    </>
  );
}

export function MoreFieldRows(props: Omit<RowProps, "field"> & { fields: Field[] }) {
  const schema = useContext(SettingsSchemaContext);
  const changed = props.fields.filter(({ key }) => {
    const info = schema?.find((s) => s.name === key);
    return info && !isDefault(key, savedValue(props.settings, key), info.default);
  });
  return (
    <MoreSettings changed={changed.length}>
      <FieldRows {...props} />
    </MoreSettings>
  );
}

export function LinkRow(props: { name: string; about: string; label: string; href: string }) {
  return (
    <SettingRow name={props.name} description={props.about}>
      <a class="btn" data-part="button" data-variant="quiet" href={props.href}>
        {props.label}
      </a>
    </SettingRow>
  );
}

export function useWarningDialog() {
  const [asking, setAsking] = useState<{ warning: Warning; answer: (go: boolean) => void }>();
  const ask = (warning: Warning) =>
    new Promise<boolean>((answer) => {
      setAsking({ warning, answer });
    });
  const close = (go: boolean) => {
    asking?.answer(go);
    setAsking(undefined);
  };
  const dialog = asking ? (
    <ConfigDialog title={asking.warning.title} close={() => close(false)}>
      {asking.warning.body.map((paragraph) => (
        <p key={paragraph}>{paragraph}</p>
      ))}
      <div class="actions">
        <Button variant="danger" onClick={() => close(true)}>
          {asking.warning.yes}
        </Button>
        <Button onClick={() => close(false)}>{asking.warning.no}</Button>
      </div>
    </ConfigDialog>
  ) : null;
  return { ask, dialog };
}
