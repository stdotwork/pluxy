import type { ComponentChildren } from "preact";
import { useLayoutEffect, useState } from "preact/hooks";
import { problem } from "../api";
import type { Host, Reply } from "../host";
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

const pending = new WeakMap<Host, { on: boolean; result: Promise<Reply<unknown> | undefined> }>();

export function StartWithComputerRow(props: {
  setup?: boolean;
  wrap?: (row: ComponentChildren) => ComponentChildren;
}) {
  const wrap = props.wrap ?? ((row: ComponentChildren) => row);
  const { api, host, unauthorized } = useKit();
  const status = useLoad("status", api.status);
  const [picked, setPicked] = useState<boolean>();
  const [saving, setSaving] = useState(() => pending.get(host));
  const [error, setError] = useState<string>();
  useLayoutEffect(() => {
    if (!saving) return;
    let live = true;
    saving.result.then((reply) => {
      if (!live) return;
      if (pending.get(host) === saving) pending.delete(host);
      setSaving(undefined);
      if (reply?.status === 401) return unauthorized();
      const why = reply && problem(reply);
      if (why !== undefined) return setError(why);
      setPicked(saving.on);
      if (reply) status.reload();
    });
    return () => {
      live = false;
    };
  }, [saving]);
  const coreLabel = useCoreLabel();
  const name = props.setup ? coreLabel(t("start")) : t("start");
  const starts = status.data?.starts_with_computer;
  useLayoutEffect(() => {
    if (status.phase === "ready" && !status.loading)
      setPicked((previous) => (previous === undefined ? undefined : starts));
  }, [status.phase, status.loading, starts]);
  const command = status.data?.service_command;
  if (starts === undefined || (props.setup && starts && !saving && !error && picked === undefined))
    return null;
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
  const save = async (on: boolean) => {
    const reply = await api.startWithComputer(on);
    const read = reply.status === 0 ? await api.status() : undefined;
    if (read?.status === 401) return read;
    if (read?.status === 200 && read.body?.starts_with_computer === on) return;
    return reply;
  };
  const change = (on: boolean) => {
    if (pending.has(host)) return;
    const result = save(on).then((reply) => {
      if (!reply || problem(reply) === undefined) pending.delete(host);
      return reply;
    });
    const request = { on, result };
    pending.set(host, request);
    setSaving(request);
    setError(undefined);
  };
  return wrap(
    <SettingRow name={name} description={t("about")} saving={!!saving} error={error}>
      <Switch label={name} checked={saving?.on ?? picked ?? starts} disabled={!!saving} onChange={change} />
    </SettingRow>,
  );
}
