import { type ComponentChildren, createContext } from "preact";
import { useContext, useEffect, useId, useRef, useState } from "preact/hooks";
import { Info } from "../base/info";
import { Icon } from "../icons";
import { usePrivacy } from "../privacy";
import { strings } from "../strings";
import { Notice } from "../ui";
import { type Outcome, useOutcome } from "./hooks";

const t = strings("parts.settingRow", {
  saving: "Saving…",
  saved: "Saved",
  changed: "Changed",
  changedFrom: "Changed from the default: {value}",
  restart: "Takes effect when pluxy restarts",
  about: "About {name}",
});

export const SettingsSearchContext = createContext("");

export function matchesSearch(query: string, ...texts: (string | undefined)[]): boolean {
  const hay = texts.filter(Boolean).join(" ").toLowerCase();
  return query
    .toLowerCase()
    .split(/\s+/)
    .filter(Boolean)
    .every((word) => hay.includes(word));
}

const SAVED_SHOWS_MS = 1600;

export function useSavedTick() {
  const [saved, setSaved] = useState(false);
  const timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  useEffect(() => () => clearTimeout(timer.current), []);
  return {
    saved,
    flash() {
      clearTimeout(timer.current);
      setSaved(true);
      timer.current = setTimeout(() => setSaved(false), SAVED_SHOWS_MS);
    },
    clear() {
      clearTimeout(timer.current);
      setSaved(false);
    },
  };
}

function savedOk(result: Outcome): boolean {
  if (result === undefined) return true;
  if (typeof result === "string") return false;
  return result.status >= 200 && result.status < 300;
}

export function useSetting<T>(
  saved: T,
  save: (value: T) => Promise<Outcome> | Outcome,
  options?: { keepOnError?: boolean },
) {
  const outcome = useOutcome();
  const tick = useSavedTick();
  const [value, setValue] = useState(saved);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<string>();
  const waiting = useRef<{ value: T } | undefined>(undefined);
  const sending = useRef<Promise<void> | undefined>(undefined);
  const savedNow = useRef(saved);
  savedNow.current = saved;
  const saveNow = useRef(save);
  saveNow.current = save;
  const keepOnError = useRef(options?.keepOnError);
  keepOnError.current = options?.keepOnError;
  const synced = useRef(saved);
  const live = useRef(true);
  useEffect(() => {
    live.current = true;
    return () => {
      live.current = false;
    };
  }, []);
  useEffect(() => {
    if (saving || synced.current === saved) return;
    synced.current = saved;
    setValue(saved);
  }, [saved, saving]);
  const send = async () => {
    let why: string | undefined;
    let ok = false;
    for (let next = waiting.current; next; next = waiting.current) {
      waiting.current = undefined;
      try {
        const result = await saveNow.current(next.value);
        why = outcome(result);
        ok = why === undefined && savedOk(result);
      } catch (err) {
        why = err instanceof Error ? err.message : String(err);
        ok = false;
      }
    }
    sending.current = undefined;
    if (!live.current) return;
    setSaving(false);
    if (ok) {
      tick.flash();
    } else {
      if (!keepOnError.current) setValue(savedNow.current);
      if (why !== undefined) setError(why);
    }
  };
  const set = (next: T): Promise<void> => {
    setValue(next);
    setSaving(true);
    setError(undefined);
    tick.clear();
    waiting.current = { value: next };
    sending.current ??= send();
    return sending.current;
  };
  return { value, set, saving, saved: tick.saved, error };
}

export function SettingRow(props: {
  name: string;
  description?: string;
  note?: string;
  noteAction?: ComponentChildren;
  configKey?: string;
  changedFrom?: string;
  restart?: boolean;
  saving?: boolean;
  saved?: boolean;
  disabled?: string;
  error?: string;
  children: ComponentChildren;
}) {
  const p = usePrivacy();
  const id = useId();
  const search = useContext(SettingsSearchContext);
  const changed =
    props.changedFrom === undefined ? undefined : t("changedFrom", { value: props.changedFrom });
  if (
    search &&
    !matchesSearch(
      search,
      props.name,
      props.description,
      props.note,
      props.configKey,
      changed && t("changed"),
    )
  )
    return null;
  return (
    <div class="setting-row" data-part="setting-row" data-disabled={props.disabled ? "" : undefined}>
      <div class="setting-grid">
        <div class="setting-about">
          <span class="setting-title">
            <span class="setting-name" id={`${id}-name`}>
              {props.name}
            </span>
            {changed && (
              <span class="setting-changed" data-part="setting-changed" title={changed}>
                <span aria-hidden="true">{t("changed")}</span>
                <span class="setting-hidden">{changed}</span>
              </span>
            )}
            {props.restart && (
              <span class="setting-restart" data-part="setting-restart" title={t("restart")}>
                <Icon name="refresh" size={12} label={t("restart")} />
              </span>
            )}
            {(props.description || props.configKey) && (
              <Info label={t("about", { name: props.name })}>
                {props.description && <span class="setting-description">{props.description}</span>}
                {props.configKey && <code class="setting-key">{props.configKey}</code>}
              </Info>
            )}
          </span>
          {props.note && (
            <span class="setting-note">
              {props.note}
              {props.noteAction && <> {props.noteAction}</>}
            </span>
          )}
        </div>
        <div class="setting-control">
          <fieldset
            disabled={!!props.disabled}
            aria-labelledby={`${id}-name`}
            aria-describedby={props.disabled ? `${id}-why` : undefined}
          >
            {props.children}
          </fieldset>
          <span
            class="setting-saving"
            aria-live="polite"
            data-saved={!props.saving && props.saved ? "" : undefined}
          >
            {props.saving ? (
              t("saving")
            ) : props.saved ? (
              <>
                <Icon name="check" size={12} />
                {t("saved")}
              </>
            ) : (
              ""
            )}
          </span>
          {props.disabled && (
            <span class="setting-why" id={`${id}-why`}>
              {p.text(props.disabled)}
            </span>
          )}
        </div>
      </div>
      {props.error && (
        <div class="setting-error">
          <Notice tone="danger">{p.text(props.error)}</Notice>
        </div>
      )}
    </div>
  );
}
