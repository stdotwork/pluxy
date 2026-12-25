import { useEffect, useRef, useState } from "preact/hooks";
import type { ConfigDocument } from "../api/config";
import type { CoreSettings } from "../api/settings";
import { Select } from "../base";
import { Slot } from "../extensions/slot";
import { Icon } from "../icons";
import { SettingRow, useSetting } from "../parts";
import { usePrivacy } from "../privacy";
import { strings } from "../strings";
import { Switch, useKit, useLoad } from "../ui";
import { configText } from "./configStrings";
import {
  fromShown,
  numberText,
  parseNumber,
  type RuleDef,
  ruleWords,
  settingAt,
  strategies,
  switchOn,
  switchValue,
  withPackageStrategies,
} from "./routing.rules";
import { configKeyOf, lockedBecause, useSettingInfo } from "./settingsSchema";
import { changeSettingGuarded, settingsAfterSave } from "./settingsWrite.rules";

const t = strings("routing.rulesPane", {
  moreStrategies: "More ways to choose an account",
  saved: "Saved",
});

const SAVED_MS = 1500;

function useSave(settings: CoreSettings, reload: () => void) {
  const { api } = useKit();
  const seen = useRef(settings);
  const given = useRef(settings);
  if (given.current !== settings) {
    given.current = settings;
    seen.current = settings;
  }
  const [saved, setSaved] = useState(false);
  const timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const live = useRef(true);
  useEffect(() => {
    live.current = true;
    return () => {
      live.current = false;
      clearTimeout(timer.current);
    };
  }, []);
  const save = async (key: string, value: unknown) => {
    const { reply, fresh } = await changeSettingGuarded(api, seen.current, key, value, {
      changedElsewhere: configText("changedElsewhere"),
    });
    if (reply.status >= 200 && reply.status < 300 && reply.body) {
      seen.current = settingsAfterSave(seen.current, key, reply.body, fresh);
    } else if (fresh) seen.current = fresh;
    if (fresh || (reply.status >= 200 && reply.status < 300)) reload();
    if (reply.status >= 200 && reply.status < 300) {
      if (live.current) {
        clearTimeout(timer.current);
        setSaved(true);
        timer.current = setTimeout(() => {
          if (live.current) setSaved(false);
        }, SAVED_MS);
      }
    }
    return reply;
  };
  return { save, saved };
}

function SavedTick(props: { shown: boolean }) {
  if (!props.shown) return null;
  return (
    <span class="routing-saved" aria-live="polite">
      <Icon name="check" size={12} />
      {t("saved")}
    </span>
  );
}

export interface RuleProps {
  def: RuleDef;
  settings: CoreSettings;
  format?: ConfigDocument["format"];
  reload: () => void;
}

export function SwitchRule(props: RuleProps) {
  const { def } = props;
  const words = ruleWords(def.key);
  const p = usePrivacy();
  const info = useSettingInfo(def.key);
  const { save, saved } = useSave(props.settings, props.reload);
  const s = useSetting(switchOn(def.key, settingAt(props.settings, def.key)), (on: boolean) =>
    save(def.key, switchValue(def.key, on)),
  );
  return (
    <div class="routing-rule-item" data-kind="switch">
      <SettingRow
        name={words.name}
        description={words.about}
        configKey={configKeyOf(def.key, info, props.format)}
        saving={s.saving}
        error={s.error}
        disabled={lockedBecause(info, props.format, p)}
      >
        <span class="routing-control-wrap">
          <SavedTick shown={saved && !s.saving && !s.error} />
          <Switch label={words.name} checked={s.value} onChange={s.set} />
        </span>
      </SettingRow>
    </div>
  );
}

export function StrategyRule(props: RuleProps) {
  const { def } = props;
  const words = ruleWords(def.key);
  const p = usePrivacy();
  const info = useSettingInfo(def.key);
  const { save, saved } = useSave(props.settings, props.reload);
  const { api } = useKit();
  const listed = useLoad("strategies", api.routingStrategies);
  const selected = String(settingAt(props.settings, def.key));
  const s = useSetting<string>(selected, (value) => save(def.key, value));
  const options = withPackageStrategies(strategies(), listed.data, selected);
  return (
    <div class="routing-rule-item" data-kind="strategy">
      <SettingRow
        name={words.name}
        description={options.find((o) => o.value === s.value)?.about}
        configKey={configKeyOf(def.key, info, props.format)}
        saving={s.saving}
        error={s.error}
        disabled={lockedBecause(info, props.format, p)}
      >
        <span class="routing-control-wrap">
          <Select
            label={words.name}
            value={s.value}
            options={options.map((o) => ({ value: o.value, label: o.label }))}
            onChange={(value) => void s.set(value)}
          />
          <SavedTick shown={saved && !s.saving && !s.error} />
        </span>
      </SettingRow>
      <Slot slot="routing.strategy" layout="rows" title={t("moreStrategies")} />
    </div>
  );
}

export function FieldRule(props: RuleProps) {
  const { def } = props;
  const words = ruleWords(def.key);
  const p = usePrivacy();
  const info = useSettingInfo(def.key);
  const { save, saved } = useSave(props.settings, props.reload);
  const value = settingAt(props.settings, def.key) ?? def.defaultValue;
  const savedText = def.kind === "number" ? numberText(value, def.perShown) : String(value ?? "");
  const s = useSetting<string>(
    savedText,
    (text) => {
      if (def.kind === "text") return save(def.key, text.trim());
      const n = parseNumber(def, text);
      return "error" in n ? n.error : save(def.key, fromShown(n.value, def.perShown));
    },
    { keepOnError: true },
  );
  const disabled = lockedBecause(info, props.format, p);
  const [draft, setDraft] = useState(s.value);
  useEffect(() => setDraft(s.value), [s.value]);
  const commit = () => {
    if (draft !== s.value) void s.set(draft);
  };
  const onKey = (e: KeyboardEvent) => {
    if (e.key === "Enter") {
      e.preventDefault();
      commit();
    }
  };
  return (
    <div class="routing-rule-item" data-kind={def.kind}>
      <SettingRow
        name={words.name}
        description={words.about}
        configKey={configKeyOf(def.key, info, props.format)}
        saving={s.saving}
        error={s.error}
        disabled={disabled}
      >
        <span class="routing-control-wrap">
          {def.kind === "number" ? (
            <input
              type="number"
              min={def.min}
              max={def.max}
              step={def.whole ? undefined : "any"}
              data-slot="input"
              aria-label={words.name}
              placeholder={words.placeholder}
              value={draft}
              onInput={(e) => setDraft(e.currentTarget.value)}
              onBlur={commit}
              onKeyDown={onKey}
            />
          ) : (
            <input
              type="text"
              data-slot="input"
              aria-label={words.name}
              placeholder={words.placeholder}
              value={draft}
              onInput={(e) => setDraft(e.currentTarget.value)}
              onBlur={commit}
              onKeyDown={onKey}
            />
          )}
          <SavedTick shown={saved && !s.saving && !s.error} />
        </span>
      </SettingRow>
    </div>
  );
}

export function Rule(props: RuleProps) {
  const Row =
    props.def.kind === "strategy" ? StrategyRule : props.def.kind === "switch" ? SwitchRule : FieldRule;
  return <Row {...props} />;
}
