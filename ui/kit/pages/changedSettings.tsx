import { useState } from "preact/hooks";
import { problem } from "../api";
import type { CoreSettings, SettingInfo } from "../api/settings";
import { Button } from "../base";
import { StatePane } from "../parts";
import { usePrivacy } from "../privacy";
import type { PageDef } from "../shell";
import { strings } from "../strings";
import { Notice, PageHead, useKit, useLoad } from "../ui";
import { accessWarning } from "./configAccess.rules";
import { CoreSettingsFrame, type CoreSettingsState, useCoreSettings } from "./coreSettings";
import { CONFIG_FILE, defaultOf, isDefault, settingName, settingPlace, valueText } from "./settingFields";
import { SettingGroup } from "./settingGroup";
import { savedValue, useWarningDialog } from "./settingRows";
import { lockedBecause } from "./settingsSchema";

const t = strings("changedSettings", {
  title: "What you changed",
  about: "Every setting of this pluxy that is not at its usual value. Looks and Hide names are not listed.",
  none: "Everything is as pluxy came",
  noneAbout: "Change a setting and it shows here, with a way back.",
  now: "Now {value}, usually {usual}",
  own: "Your own",
  inFile: "In the config file",
  reset: "Reset",
  resetTo: "Reset {name} to {value}",
  back: "Back to {value}",
  undo: "Undo",
  undoName: "Undo: {name} back to {value}",
  loading: "Reading what you changed…",
});

const PER_EXTENSION = /^extensions\.<id>\.(model_alias|excluded_models)$/;
const WHOLE = new Set(["payload", "models.prices", "tools.env"]);

export interface ChangedSetting {
  key: string;
  value: unknown;
  usual: unknown;
  whole: boolean;
}

export function changedSettings(settings: CoreSettings, schema: readonly SettingInfo[]): ChangedSetting[] {
  return schema.flatMap((info): ChangedSetting[] => {
    const part = PER_EXTENSION.exec(info.name)?.[1] as "model_alias" | "excluded_models" | undefined;
    if (part) {
      const own = Object.values(settings.extensions ?? {}).some((e) => (e[part]?.length ?? 0) > 0);
      return own ? [{ key: info.name, value: undefined, usual: undefined, whole: true }] : [];
    }
    const value = savedValue(settings, info.name);
    if (isDefault(info.name, value, info.default)) return [];
    return [
      { key: info.name, value, usual: defaultOf(info.name, info.default), whole: WHOLE.has(info.name) },
    ];
  });
}

const secretHeld = (value: unknown) => typeof value === "string" && /:\/\/redacted(:redacted)?@/i.test(value);

function ChangedRow(props: {
  row: ChangedSetting;
  back: boolean;
  locked?: string;
  send: (key: string, value: unknown) => Promise<string | undefined>;
  onReset: () => void;
  onUndo: () => void;
}) {
  const p = usePrivacy();
  const { row, back } = props;
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const name = settingName(row.key);
  const place = settingPlace(row.key);
  const value = valueText(row.key, row.value);
  const usual = valueText(row.key, row.usual);
  const run = async (next: unknown, done: () => void) => {
    setBusy(true);
    setError(undefined);
    const why = await props.send(row.key, next);
    setBusy(false);
    if (why === undefined) done();
    else if (why) setError(why);
  };
  const canUndo = back && !secretHeld(row.value);
  return (
    <li class="changed-row" data-part="setting-row" data-back={back ? "" : undefined}>
      <span class="changed-what">
        <a class="setting-name" href={`#/${place}`}>
          {name}
        </a>
        <span class="setting-description">
          {row.whole
            ? t(place === CONFIG_FILE ? "inFile" : "own")
            : back
              ? t("back", { value: usual })
              : p.text(t("now", { value, usual }))}
        </span>
      </span>
      {!row.whole && !props.locked && (!back || canUndo) && (
        <Button
          size="small"
          disabled={busy}
          label={back ? t("undoName", { name, value }) : t("resetTo", { name, value: usual })}
          onClick={() => (back ? run(row.value, props.onUndo) : run(row.usual, props.onReset))}
        >
          {t(back ? "undo" : "reset")}
        </Button>
      )}
      {props.locked && <span class="setting-why">{p.text(props.locked)}</span>}
      {error && (
        <div class="setting-error">
          <Notice tone="danger">{p.text(error)}</Notice>
        </div>
      )}
    </li>
  );
}

function ChangedList(props: {
  settings: CoreSettings;
  schema: readonly SettingInfo[];
  core: CoreSettingsState;
}) {
  const { settings, schema, core } = props;
  const p = usePrivacy();
  const { host, unauthorized } = useKit();
  const { ask, dialog } = useWarningDialog();
  const [undoable, setUndoable] = useState<ReadonlyMap<string, ChangedSetting>>(new Map());
  const now = new Map(changedSettings(settings, schema).map((row) => [row.key, row]));
  const rows = schema.flatMap((info) => now.get(info.name) ?? undoable.get(info.name) ?? []);
  const forget = (key: string) => setUndoable((old) => new Map([...old].filter(([k]) => k !== key)));
  const send = async (key: string, value: unknown): Promise<string | undefined> => {
    const warning = accessWarning(key, value, {
      fromThisComputer: settings.from_this_computer !== false,
      reachedAt: host.address,
      followsCore: host.features.has("followsCoreAddress"),
    });
    if (warning && !(await ask(warning))) return "";
    const reply = await core.change(key, value);
    if (reply.status === 401) {
      unauthorized();
      return "";
    }
    return problem(reply);
  };
  if (rows.length === 0)
    return (
      <div class="setting-group-card" data-part="setting-card">
        <StatePane kind="empty" title={t("none")}>
          {t("noneAbout")}
        </StatePane>
      </div>
    );
  return (
    <>
      <SettingGroup about={t("about")} card={false}>
        <ul class="setting-group-card changed-list" data-part="setting-card" aria-label={t("title")}>
          {rows.map((row) => (
            <ChangedRow
              key={row.key}
              row={row}
              back={!now.has(row.key)}
              locked={
                core.disabled ??
                lockedBecause(
                  schema.find((s) => s.name === row.key),
                  core.format,
                  p,
                )
              }
              send={send}
              onReset={() => setUndoable((old) => new Map(old).set(row.key, row))}
              onUndo={() => forget(row.key)}
            />
          ))}
        </ul>
      </SettingGroup>
      {dialog}
    </>
  );
}

export function ChangedSettingsPage() {
  const { api } = useKit();
  const core = useCoreSettings();
  const schema = useLoad("settings", api.settingsSchema);
  return (
    <>
      <PageHead title={t("title")} />
      <CoreSettingsFrame state={core} loadingTitle={t("loading")}>
        {(settings) =>
          schema.data ? (
            <ChangedList settings={settings} schema={schema.data.settings} core={core} />
          ) : schema.phase === "failed" ? (
            <Notice tone="danger">{schema.error}</Notice>
          ) : null
        }
      </CoreSettingsFrame>
    </>
  );
}

export const changedSettingsPage = (): PageDef => ({
  id: "changed-settings",
  title: t("title"),
  render: () => <ChangedSettingsPage />,
});
