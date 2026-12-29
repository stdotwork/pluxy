import type { ComponentChildren } from "preact";
import { useState } from "preact/hooks";
import { problem } from "../api";
import { useCoreLabel } from "../hosted";
import { SettingRow } from "../parts";
import { strings } from "../strings";
import { Switch, useKit, useLoad } from "../ui";
import { CopyButton } from "./copyButton";

const t = strings("start_with_computer", {
  start: "Start with the computer",
  about: "So your tools find pluxy after a restart.",
  aboutCommand:
    "So your tools find pluxy after a restart. Run this once in a terminal on the computer pluxy runs on.",
  copyCommand: "Copy {command}",
});

export function StartWithComputerRow(props: {
  setup?: boolean;
  wrap?: (row: ComponentChildren) => ComponentChildren;
}) {
  const wrap = props.wrap ?? ((row: ComponentChildren) => row);
  const { api, unauthorized } = useKit();
  const status = useLoad("status", api.status);
  const [picked, setPicked] = useState<boolean>();
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<string>();
  const coreLabel = useCoreLabel();
  const name = props.setup ? coreLabel(t("start")) : t("start");
  const starts = status.data?.starts_with_computer;
  const command = status.data?.service_command;
  if (starts === undefined || (props.setup && starts && picked === undefined)) return null;
  if (!status.data?.can_start_with_computer) {
    if (!command) return null;
    return wrap(
      <SettingRow name={name} description={t("aboutCommand")}>
        <span class="general-command">
          <code class="mono">{command}</code>
          <CopyButton value={command} name={t("copyCommand", { command })} />
        </span>
      </SettingRow>,
    );
  }
  const change = async (on: boolean) => {
    if (saving) return;
    setPicked(on);
    setSaving(true);
    setError(undefined);
    const reply = await api.startWithComputer(on);
    const read = reply.status === 0 ? await api.status() : undefined;
    setSaving(false);
    if (reply.status === 401 || read?.status === 401) return unauthorized();
    if (read?.status === 200 && read.body?.starts_with_computer === on) return;
    const why = problem(reply);
    if (why !== undefined) {
      setPicked(picked);
      setError(why);
      return;
    }
    status.reload();
  };
  return wrap(
    <SettingRow name={name} description={t("about")} saving={saving} error={error}>
      <Switch label={name} checked={picked ?? starts} disabled={saving} onChange={change} />
    </SettingRow>,
  );
}
