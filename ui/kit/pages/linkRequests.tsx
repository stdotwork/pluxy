import { useState } from "preact/hooks";
import type { Device, DevicesReply, LinkRequest } from "../api/devices";
import { Button } from "../base";
import { Icon } from "../icons";
import { usePrivacy } from "../privacy";
import { rich, strings } from "../strings";
import { Notice, Time, useKit } from "../ui";
import { Section } from "./detailPane";
import { AccountChoice, accessTitle } from "./deviceAccess";
import { Meta, useRun } from "./deviceParts";
import { type LentRow, osName } from "./devices.helpers";
import { LinkedComputer } from "./linkedComputer";
import { SettingGroup } from "./settingGroup";

const t = strings("linkRequests", {
  waiting: "Waiting for you",
  sameWords: "Approve only if {name} shows the same three words:",
  request: "Link request from {name}",
  from: "from {address}",
  expires: "Expires {time}",
  replaces: "Approving it unlinks {name}, which linked from the same pluxy before.",
  pluxyVersion: "pluxy {version}",
  approve: "Approve",
  decline: "Decline",
  wants: "{name} wants to link to this pluxy",
  done: "Done",
});

export function LinkRequests(props: {
  devices: DevicesReply;
  rows: readonly LentRow[];
  reload: () => void;
  follow?: boolean;
}) {
  const { rows, reload } = props;
  const { devices, requests } = props.devices;
  const [approved, setApproved] = useState<Device[]>([]);
  const linked = approved.map((a) => devices.find((d) => d.id === a.id) ?? a);
  if (requests.length + linked.length === 0) return null;
  return (
    <div class="link-requests" data-part="link-requests">
      {requests.length > 0 && (
        <SettingGroup title={t("waiting")}>
          {requests.map((r) => (
            <RequestRow
              key={r.id}
              request={r}
              limit={devices.find((d) => d.id === r.core_id)?.limited_to}
              rows={rows}
              reload={reload}
              approved={(d) => props.follow && setApproved((all) => [...all.filter((x) => x.id !== d.id), d])}
            />
          ))}
        </SettingGroup>
      )}
      {linked.map((d) => (
        <div key={d.id} class="link-requests-linked">
          <LinkedComputer device={d} rows={rows} reload={reload} />
          <Button onClick={() => setApproved((all) => all.filter((x) => x.id !== d.id))}>{t("done")}</Button>
        </div>
      ))}
    </div>
  );
}

function RequestRow(props: {
  request: LinkRequest;
  limit?: string[];
  rows: readonly LentRow[];
  reload: () => void;
  approved: (device: Device) => void;
}) {
  const { api } = useKit();
  const p = usePrivacy();
  const { request: r, rows } = props;
  const [picked, setPicked] = useState<string[] | null>();
  const known = new Set([...rows.map((row) => row.id), ...(props.limit ?? [])]);
  const chosen = picked?.filter((id) => known.has(id)) ?? picked;
  const name = p.id(r.name);
  const { error, run } = useRun(props.reload);
  const approve = async () => {
    const answer = await run(() => api.approveRequest(r.id, chosen));
    if (answer) props.approved(answer.device);
  };
  return (
    <article class="setting-piece link-request" aria-label={t("request", { name })}>
      <span class="link-request-mark">
        <Icon name="computer" size={20} />
      </span>
      <div class="link-request-main">
        <strong class="link-request-title">{t("wants", { name })}</strong>
        <Meta
          parts={[
            ["os", osName(r.os)],
            ["version", r.version && t("pluxyVersion", { version: r.version })],
            ["address", r.address && t("from", { address: p.text(r.address, [r.name]) })],
            ["expires", rich(t("expires"), { time: <Time value={r.expires_at} /> })],
          ]}
        />
        <span>{t("sameWords", { name })}</span>
        <span class="devices-match">{r.match}</span>
        {r.replaces && <Notice tone="warn">{t("replaces", { name: p.id(r.replaces) })}</Notice>}
        {rows.length > 0 && (
          <Section title={accessTitle()}>
            <AccountChoice
              rows={rows}
              limit={chosen === undefined ? props.limit : (chosen ?? undefined)}
              busy={false}
              onChange={setPicked}
            />
          </Section>
        )}
        {error && <Notice tone="danger">{error}</Notice>}
      </div>
      <div class="devices-actions">
        <Button variant="primary" onClick={approve}>
          {t("approve")}
        </Button>
        <Button onClick={() => run(() => api.declineRequest(r.id))}>{t("decline")}</Button>
      </div>
    </article>
  );
}
