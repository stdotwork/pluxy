import { useId, useState } from "preact/hooks";
import type { ConfigDocument } from "../api/config";
import type { CoreSettings } from "../api/settings";
import { Slot } from "../extensions/slot";
import { Icon } from "../icons";
import { useSetting } from "../parts";
import { usePrivacy } from "../privacy";
import { strings } from "../strings";
import { Notice, Switch, useKit, useLoad } from "../ui";
import { type StrategyOption, settingAt, strategies, withPackageStrategies } from "./routing.rules";
import { useSaveSetting } from "./saveSetting";
import { lockedBecause, useSettingInfo } from "./settingsSchema";

const t = strings("routing.strategies", {
  heading: "How pluxy chooses",
  more: "More ways",
  packages: "More ways to choose an account",
  usual: "Default. {about}",
  keep: "Keep a conversation on one account",
  keepAbout:
    "A tool's conversation stays on the account it started on, so the provider's cache keeps working and it uses less quota.",
});

const KEY = "routing.strategy";
const KEEP = "routing.session_affinity.enabled";
const MAIN = new Set(["soonest-reset", "fill-first", "round-robin"]);

interface ChoiceProps {
  settings: CoreSettings;
  format?: ConfigDocument["format"];
  reload: () => void;
}

export function KeepConversations(props: ChoiceProps) {
  const p = usePrivacy();
  const locked = lockedBecause(useSettingInfo(KEEP), props.format, p);
  const save = useSaveSetting(props.settings, props.reload);
  const s = useSetting(settingAt(props.settings, KEEP) === true, (on: boolean) => save(KEEP, on));
  return (
    <section class="rs-keep" aria-label={t("keep")}>
      <fieldset disabled={locked !== undefined}>
        <Switch
          label={t("keep")}
          hint={locked ?? t("keepAbout")}
          checked={s.value}
          onChange={(on) => void s.set(on)}
        />
      </fieldset>
      {s.error && <Notice tone="danger">{p.text(s.error)}</Notice>}
    </section>
  );
}

export function StrategyChoice(props: ChoiceProps) {
  const { api } = useKit();
  const p = usePrivacy();
  const group = useId();
  const info = useSettingInfo(KEY);
  const save = useSaveSetting(props.settings, props.reload);
  const listed = useLoad("strategies", api.routingStrategies);
  const selected = String(settingAt(props.settings, KEY));
  const s = useSetting<string>(selected, (value) => save(KEY, value));
  const locked = lockedBecause(info, props.format, p);
  const options = withPackageStrategies(strategies(), listed.data, selected);
  const others = options.filter((o) => !MAIN.has(o.value));
  const [open, setOpen] = useState(!MAIN.has(selected));
  const card = (o: StrategyOption) => (
    <label key={o.value} class="rs-choice" data-on={s.value === o.value ? "" : undefined}>
      <input
        type="radio"
        name={group}
        value={o.value}
        checked={s.value === o.value}
        disabled={locked !== undefined}
        onChange={() => void s.set(o.value)}
      />
      <span>
        <span class="rs-name">{o.label}</span>
        <span class="rs-about">{o.value === "soonest-reset" ? t("usual", { about: o.about }) : o.about}</span>
      </span>
    </label>
  );
  return (
    <section class="rs" aria-labelledby={`${group}-h`} aria-busy={s.saving ? "true" : undefined}>
      <h2 id={`${group}-h`}>{t("heading")}</h2>
      {locked && <p class="rp-note">{locked}</p>}
      {s.error && <Notice tone="danger">{p.text(s.error)}</Notice>}
      <div class="rs-list" role="radiogroup" aria-labelledby={`${group}-h`}>
        {options.filter((o) => MAIN.has(o.value)).map(card)}
        <details class="rs-more" open={open} onToggle={(e) => setOpen(e.currentTarget.open)}>
          <summary>
            <Icon name="chevron" size={14} />
            {t("more")}
          </summary>
          {others.map(card)}
          <Slot slot="routing.strategy" layout="rows" title={t("packages")} />
        </details>
      </div>
    </section>
  );
}
