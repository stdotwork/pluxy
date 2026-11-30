import type { ComponentChildren } from "preact";
import { useEffect, useRef, useState } from "preact/hooks";
import type { ConfigDocument } from "../api/config";
import type { CoreSettings } from "../api/settings";
import type { Reply } from "../host";
import { SettingRow, useSetting } from "../parts";
import { Button, Switch, useKit } from "../ui";
import { accessWarning, isLoopback, parseListen, type Warning } from "./configAccess.rules";
import { ConfigDialog } from "./configDialog";
import { ManagementKey, type ReplaceKey } from "./configKeys";
import { configText as t } from "./configStrings";
import { parseNumber, settingAt } from "./routing.rules";
import { SettingGroup } from "./settingGroup";
import { type Field, fields, managementKeyFile } from "./settingsFields";

export type ChangeSetting = (key: string, value: unknown) => Promise<Reply<CoreSettings>>;

interface RowProps {
  field: Field;
  settings: CoreSettings;
  format?: ConfigDocument["format"];
  disabled?: string;
  change: ChangeSetting;
  warning: (key: string, value: unknown) => Warning | undefined;
  ask: (warning: Warning) => Promise<boolean>;
}

const PROXY = "proxy-url";
const LISTEN = "listen";

function proxyShown(saved: string): { address: string; login: boolean } {
  const m = /^([a-z][a-z0-9+.-]*:\/\/)redacted(?::redacted)?@(.*)$/i.exec(saved);
  return m ? { address: `${m[1]}${m[2]}`, login: true } : { address: saved, login: false };
}

function ownLogin(text: string) {
  const m = /^[a-z][a-z0-9+.-]*:\/\/([^/@\s]*)@/i.exec(text);
  return !!m && !/^redacted(?::redacted)?$/i.test(m[1] ?? "");
}

function Row(
  props: RowProps & {
    note?: string;
    saving: boolean;
    saved: boolean;
    error?: string;
    children: ComponentChildren;
  },
) {
  const f = props.field;
  return (
    <SettingRow
      name={f.name}
      description={f.about}
      note={props.note ?? f.note}
      configKey={props.format && f.file[props.format]}
      saving={props.saving}
      saved={props.saved}
      error={props.error}
      disabled={props.disabled}
    >
      {props.children}
    </SettingRow>
  );
}

function SwitchRow(props: RowProps) {
  const f = props.field;
  const s = useSetting(settingAt(props.settings, f.key) === true, (on: boolean) => props.change(f.key, on));
  const [, redraw] = useState(0);
  const change = async (on: boolean) => {
    const warning = props.warning(f.key, on);
    if (warning && !(await props.ask(warning))) return redraw((n) => n + 1);
    void s.set(on);
  };
  return (
    <Row {...props} saving={s.saving} saved={s.saved} error={s.error}>
      <Switch label={f.name} checked={s.value} onChange={(on) => void change(on)} />
    </Row>
  );
}

function FieldRow(props: RowProps) {
  const f = props.field;
  const waiting = f.key === LISTEN ? props.settings.listen_after_restart : undefined;
  const saved = waiting ?? String(settingAt(props.settings, f.key) ?? "");
  const proxy = f.key === PROXY ? proxyShown(saved) : undefined;
  const shownValue = proxy ? proxy.address : saved;
  const lostReply = useRef(false);
  const s = useSetting<string>(shownValue, async (text) => {
    let reply: Reply<CoreSettings> | string;
    if (f.kind === "text") reply = await props.change(f.key, text.trim());
    else {
      const n = parseNumber({ key: f.key, kind: "number", more: false, min: 0, whole: true }, text);
      reply = "error" in n ? n.error : await props.change(f.key, n.value);
    }
    lostReply.current = typeof reply !== "string" && reply.status === 0;
    return reply;
  });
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
    if (shown.current.value === shownValue && shown.current.round === round) return;
    shown.current = { value: shownValue, round };
    if (pending.current > 0) return;
    unanswered.current = undefined;
    if (draftNow.current !== base.current) return;
    base.current = shownValue;
    setDraft(shownValue);
  }, [shownValue, round]);
  const commit = () => {
    const text = draft;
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
    const warning = props.warning(f.key, typed);
    if (!warning) return send();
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
    onBlur: commit,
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
      saving={s.saving}
      saved={s.saved}
      error={refused ?? (lost ? t("noAnswerRow") : s.error)}
    >
      {f.kind === "number" ? (
        <input type="number" min={0} data-slot="input" class="config-number" {...input} />
      ) : (
        <input type="text" data-slot="input" class="config-text" spellcheck={false} {...input} />
      )}
    </Row>
  );
}

function listenNote(settings: CoreSettings): string | undefined {
  const waiting = settings.listen_after_restart;
  const notes: string[] = [];
  if (waiting) notes.push(t("listenWaits", { now: settings.listen, next: waiting }));
  const next = parseListen(waiting ?? settings.listen ?? "");
  if (next && !isLoopback(next.host) && settings.management_allow_remote === false)
    notes.push(t("listenNeedsRemote"));
  return notes.length ? notes.join(" ") : undefined;
}

function FieldRows(props: Omit<RowProps, "field"> & { fields: Field[] }) {
  return (
    <>
      {props.fields.map((field) =>
        field.kind === "switch" ? (
          <SwitchRow key={field.key} {...props} field={field} />
        ) : (
          <FieldRow key={field.key} {...props} field={field} />
        ),
      )}
    </>
  );
}

function LinkRow(props: { name: string; about: string; label: string; href: string }) {
  return (
    <SettingRow name={props.name} description={props.about}>
      <a class="btn" data-part="button" data-variant="quiet" href={props.href}>
        {props.label}
      </a>
    </SettingRow>
  );
}

export function ConfigSettings(props: {
  settings: CoreSettings;
  format?: ConfigDocument["format"];
  disabled?: string;
  change: ChangeSetting;
  keys: ReplaceKey;
}) {
  const f = fields();
  const { host } = useKit();
  const [asking, setAsking] = useState<{ warning: Warning; answer: (go: boolean) => void }>();
  const ask = (warning: Warning) =>
    new Promise<boolean>((answer) => {
      setAsking({ warning, answer });
    });
  const reach = { fromThisComputer: props.settings.from_this_computer !== false, reachedAt: host.address };
  const rows = {
    settings: props.settings,
    format: props.format,
    disabled: props.disabled,
    change: props.change,
    warning: (key: string, value: unknown) => accessWarning(key, value, reach),
    ask,
  };
  const close = (go: boolean) => {
    asking?.answer(go);
    setAsking(undefined);
  };
  return (
    <div class="settings-groups config-settings">
      <SettingGroup id="network" title={t("network")}>
        <FieldRows {...rows} fields={f.network} />
        <LinkRow name={t("routing")} about={t("routingAbout")} label={t("openRouting")} href="#/routing" />
      </SettingGroup>
      <SettingGroup id="access" title={t("access")}>
        <FieldRows {...rows} fields={f.access} />
      </SettingGroup>
      <SettingGroup id="logging" title={t("logging")}>
        <FieldRows {...rows} fields={f.logging} />
      </SettingGroup>
      <SettingGroup id="keys" title={t("keys")}>
        <LinkRow name={t("clientKeys")} about={t("clientKeysAbout")} label={t("openTools")} href="#/tools" />
        <ManagementKey
          state={props.keys}
          configKey={props.format && managementKeyFile[props.format]}
          disabled={props.disabled}
        />
      </SettingGroup>
      {asking && (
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
      )}
    </div>
  );
}
