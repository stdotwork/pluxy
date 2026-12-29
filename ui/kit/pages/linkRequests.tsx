import { useEffect, useRef, useState } from "preact/hooks";
import type { ApprovalGroup, Device, DevicesReply, LinkRequest } from "../api/devices";
import { Button, Select } from "../base";
import { Icon } from "../icons";
import { usePrivacy } from "../privacy";
import { rich, strings } from "../strings";
import { Notice, Time, useKit } from "../ui";
import { Section } from "./detailPane";
import {
  AccountChoice,
  accessTitle,
  groupNames,
  individualChoice,
  reviewChoice,
  ToolKeys,
} from "./deviceAccess";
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
  replaces: "Approving it unlinks {name}.",
  pluxyVersion: "pluxy {version}",
  some: "Gets only {accounts}.",
  none: "Gets no accounts.",
  all: "Gets every account this home lends.",
  older: "Update pluxy to choose accounts.",
  group: "Computer group",
  changed: "This group changed or no longer exists. Choose again before approving.",
  follows: "This computer will follow changes to {group}.",
  futureAccounts: "Every account this home lends, including new accounts and API keys.",
  newAccounts: "New accounts stay off unless added to the group.",
  approve: "Approve",
  decline: "Decline",
  wants: "{name} wants to link to this pluxy",
  done: "Done",
});

interface ApprovalDraft {
  revision: string;
  picked?: string[] | null;
  previous?: string[];
}

export function useApprovalDrafts(requests?: readonly LinkRequest[]) {
  const drafts = useRef(new Map<string, ApprovalDraft>()).current;
  useEffect(() => {
    for (const id of drafts.keys()) if (!requests?.some((r) => r.id === id)) drafts.delete(id);
  }, [requests]);
  return drafts;
}

export function LinkRequests(props: {
  drafts?: Map<string, ApprovalDraft>;
  devices: DevicesReply;
  rows: readonly LentRow[];
  reload: () => void;
  follow?: boolean;
}) {
  const { rows, reload } = props;
  const { devices, requests } = props.devices;
  const groupName = groupNames(
    devices.flatMap((d) => (d.group ? [d.group] : [])),
    usePrivacy(),
  );
  const [approved, setApproved] = useState<{ id: string; linked_at: string; request: string }[]>([]);
  useEffect(() => {
    if (requests.length === 0) return;
    setApproved((all) => {
      const kept = all.filter((a) => !requests.some((r) => r.core_id === a.id && r.id !== a.request));
      return kept.length === all.length ? all : kept;
    });
  }, [requests]);
  const linked = devices.filter(
    (d) =>
      approved.some((a) => a.id === d.id && a.linked_at === d.linked_at) &&
      !requests.some((r) => r.core_id === d.id),
  );
  if (requests.length + linked.length === 0) return null;
  return (
    <div class="link-requests" data-part="link-requests">
      {requests.length > 0 && (
        <SettingGroup title={t("waiting")}>
          {requests.map((r) => (
            <RequestRow
              key={r.id}
              request={r}
              drafts={props.drafts}
              groups={props.devices.approval_groups ?? []}
              groupName={groupName}
              replacing={devices.find((d) => d.id === r.core_id)}
              rows={rows}
              reload={reload}
              approved={({ id, linked_at }) =>
                props.follow &&
                setApproved((all) => [...all.filter((x) => x.id !== id), { id, linked_at, request: r.id }])
              }
            />
          ))}
        </SettingGroup>
      )}
      {linked.map((d) => (
        <div key={d.id} class="link-requests-linked">
          <LinkedComputer device={d} groupName={groupName} rows={rows} reload={reload} />
          <Button onClick={() => setApproved((all) => all.filter((x) => x.id !== d.id))}>{t("done")}</Button>
        </div>
      ))}
    </div>
  );
}

function RequestRow(props: {
  drafts?: Map<string, ApprovalDraft>;
  request: LinkRequest;
  groups: ApprovalGroup[];
  groupName: (name: string) => string;
  replacing?: Device;
  rows: readonly LentRow[];
  reload: () => void;
  approved: (device: Device) => void;
}) {
  const { api } = useKit();
  const p = usePrivacy();
  const { request: r, groups } = props;
  const [draft, setDraft] = useState<ApprovalDraft>(() => props.drafts?.get(r.id) ?? { revision: "" });
  const { revision, picked, previous } = draft;
  const change = (next: ApprovalDraft) => {
    props.drafts?.set(r.id, next);
    setDraft(next);
  };
  const group = groups.find((g) => g.revision === revision);
  const stale = revision !== "" && !group;
  const showGroups = groups.length > 0 || stale;
  const older = r.limited_to === undefined;
  const inherited = older ? props.replacing?.limited_to : (r.limited_to ?? undefined);
  const rows = props.rows.map((row) => ({
    ...row,
    name: row.name === row.id ? p.id(row.id) : `${p.id(row.name)} (${p.id(row.id)})`,
  }));
  const byId = new Map(rows.map(({ id, name }) => [id, name]));
  const chosen = picked?.filter((id) => byId.has(id) || inherited?.includes(id)) ?? picked;
  const limit = group
    ? (group.limited_to ?? undefined)
    : chosen === undefined
      ? inherited
      : (chosen ?? undefined);
  const names = limit?.map((id) => byId.get(id) ?? p.id(id));
  const name = p.id(r.name);
  const { error, run, clearError } = useRun(props.reload);
  const approve = async () => {
    if (stale) return;
    const choice = group ? { group_revision: group.revision } : chosen;
    const answer = await run(() => api.approveRequest(r.id, choice));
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
        {showGroups && (
          <Section title={t("group")}>
            <Select
              label={t("group")}
              value={revision}
              options={[
                { value: "", label: individualChoice() },
                ...(stale ? [{ value: revision, label: reviewChoice(), disabled: true }] : []),
                ...groups.map((g) => ({ value: g.revision, label: props.groupName(g.name) })),
              ]}
              onChange={(value) => {
                clearError();
                change({ ...draft, revision: value });
              }}
            />
            {stale ? (
              <Notice tone="warn">{t("changed")}</Notice>
            ) : (
              group && (
                <p class="dpane-quiet link-request-title">
                  {t("follows", { group: props.groupName(group.name) })}
                </p>
              )
            )}
          </Section>
        )}
        {!stale && (
          <>
            <Section title={accessTitle()}>
              {group ? (
                !names && <span>{t("futureAccounts")}</span>
              ) : older ? (
                <Notice tone="warn">{t("older")}</Notice>
              ) : (
                <AccountChoice
                  rows={rows}
                  limit={limit}
                  start={previous ?? inherited}
                  busy={false}
                  onChange={(accounts) =>
                    change({ revision, picked: accounts, previous: accounts ?? previous })
                  }
                />
              )}
              {(older || names) && (
                <strong class="link-request-title">
                  {!names ? t("all") : names.length ? t("some", { accounts: names.join(", ") }) : t("none")}
                </strong>
              )}
              {group && names && <p class="dpane-quiet">{t("newAccounts")}</p>}
            </Section>
            {showGroups && <ToolKeys ids={group ? group.client_key_ids : props.replacing?.client_key_ids} />}
          </>
        )}
        {error && <Notice tone="danger">{p.text(error)}</Notice>}
      </div>
      <div class="devices-actions">
        <Button variant="primary" disabled={stale} onClick={approve}>
          {t("approve")}
        </Button>
        <Button onClick={() => run(() => api.declineRequest(r.id))}>{t("decline")}</Button>
      </div>
    </article>
  );
}
