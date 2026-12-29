import type { ComponentChildren } from "preact";
import { useEffect, useId, useRef, useState } from "preact/hooks";
import { useHosted } from "../hosted";
import { Icon } from "../icons";
import { usePrivacy } from "../privacy";
import { strings } from "../strings";
import { Notice } from "../ui";
import { type Outcome, useOutcome } from "./hooks";

const t = strings("parts.settingRow", {
  saving: "Saving…",
  saved: "Saved",
  savedOn: "Saved on {host}",
  usually: "Changed, usually {value}",
  reset: "Reset",
  resetTo: "Reset {name} to {value}",
  restart: "Takes effect when pluxy restarts",
});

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
  const saveNext = async (value: T) => saveNow.current(value);
  const send = async () => {
    let why: string | undefined;
    let ok = false;
    for (let next = waiting.current; next; next = waiting.current) {
      waiting.current = undefined;
      try {
        const result = await saveNext(next.value);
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
  usually?: string;
  onReset?: () => void;
  restart?: boolean;
  saving?: boolean;
  saved?: boolean;
  disabled?: string;
  error?: string;
  children: ComponentChildren;
}) {
  const p = usePrivacy();
  const { settingsHost, corePage } = useHosted();
  const id = useId();
  const row = useRef<HTMLDivElement>(null);
  const reset = () => {
    row.current
      ?.querySelector<HTMLElement>(".setting-control :is(input, textarea, button)")
      ?.focus({ preventScroll: true });
    props.onReset?.();
  };
  return (
    <div
      ref={row}
      class="setting-row"
      data-part="setting-row"
      data-disabled={props.disabled ? "" : undefined}
    >
      <div class="setting-grid">
        <div class="setting-about">
          <span class="setting-title">
            <span class="setting-name" id={`${id}-name`} title={props.configKey}>
              {props.name}
            </span>
            {props.restart && (
              <span class="setting-restart" data-part="setting-restart" title={t("restart")}>
                <Icon name="refresh" size={12} label={t("restart")} />
              </span>
            )}
          </span>
          {props.description && <span class="setting-description">{props.description}</span>}
          {props.note && (
            <span class="setting-note">
              {props.note}
              {props.noteAction && <> {props.noteAction}</>}
            </span>
          )}
          {props.disabled && (
            <span class="setting-why" id={`${id}-why`}>
              {p.text(props.disabled)}
            </span>
          )}
          {props.usually !== undefined && (
            <span class="setting-changed" data-part="setting-changed">
              {t("usually", { value: props.usually })}
              {props.onReset && !props.disabled && (
                <button
                  type="button"
                  class="setting-reset"
                  aria-label={t("resetTo", { name: props.name, value: props.usually })}
                  disabled={props.saving}
                  onClick={reset}
                >
                  {t("reset")}
                </button>
              )}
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
                {corePage && settingsHost ? (
                  <span class="setting-saved-on" title={settingsHost}>
                    {t("savedOn", { host: settingsHost })}
                  </span>
                ) : (
                  t("saved")
                )}
              </>
            ) : (
              ""
            )}
          </span>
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
