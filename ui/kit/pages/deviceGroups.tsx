import { useState } from "preact/hooks";
import type { DeviceLimited } from "../api/devices";
import { Button, Search, SegmentedControl } from "../base";
import { useNow } from "../parts";
import { usePrivacy } from "../privacy";
import { strings } from "../strings";
import { Notice, useKit } from "../ui";
import { type Computer, shownNames } from "./computers";
import {
  AccountChoice,
  accessChoices,
  groupNames,
  toolKeyExpired,
  toolKeyName,
  useToolKeys,
} from "./deviceAccess";
import { KeysLeft } from "./devicePanel";
import { useRun } from "./deviceParts";
import type { LentRow } from "./devices.helpers";

const t = strings("deviceGroups", {
  newGroup: "New group",
  members: "Computers",
  offline: "{name} · Offline",
  never: "{name} · Not connected yet",
  delayed: "Offline computers need to connect to receive changes.",
  find: "Find computers for this group",
  selected: "{count} selected",
  select: "Select all shown ({count})",
  clear: "Clear shown",
  none: "No matching computers.",
  name: "Group name",
  hint: "Work or servers",
  changes: "Changes on save",
  many: "All {count}",
  saveError: "Couldn’t save this group.",
  joining: "Joining",
  leaving: "Leaving",
  keep: "Keep current accounts and tool keys",
  addAccounts: "Accounts added",
  removeAccounts: "Accounts removed",
  addKeys: "Tool keys added",
  removeKeys: "Tool keys removed",
  futureAccounts: "Future accounts",
  futureKeys: "Future tool keys",
  include: "Off → On",
  exclude: "On → Off",
  inactive: "Inactive keys",
  cleared: "Inactive keys cleared",
  hidden: "{count} hidden by search",
  moved: "{name} is now in {group}.",
  unlinked: "{name} is no longer linked.",
  removeFromDraft: { one: "Remove from draft", other: "Remove {count} computers from draft" },
  checking: "Checking tool keys…",
  unknown: "Couldn’t check which tool keys are active.",
  accounts: "Accounts for this group",
  available: "Available now",
  noAccounts: "No accounts",
  all: "Every account this home lends, including future accounts and API keys.",
  chosen: "Only checked accounts. New accounts stay off until you add them here.",
  toolKeys: "Tool keys from home",
  allKeys: "All keys",
  someKeys: "Choose keys",
  keysAbout: "Includes new keys and guest keys. Each computer still accepts its own local keys.",
  chosenKeys:
    "Only checked, unexpired keys from home work. A key can be used by more than one app. Local keys still work.",
  widen: "Saving removes the limits on which tool keys these computers accept from home.",
  noKeys: "No keys from this home will work on these computers.",
  subscriptions: "Select subscriptions only",
  save: "Save group",
  remove: "Dissolve group",
  cancel: "Cancel",
  duplicate: "That group already exists. Open it to change its computers.",
  changed:
    "This group changed. Reload it to review the latest computers and choices. Your edits will be discarded.",
  gone: "This group no longer exists. Cancel to return to your groups.",
  refresh: "Reload group",
  accessChanged: "Access changed for {names}. Review the new choices before saving.",
  review: "Review changes",
  previewFailed: "Couldn’t refresh the access preview. Your edits are still here.",
  retry: "Retry preview",
  pending: "Refreshing the access preview…",
  saved: "Saved {name}.",
  savedHome: "Saved {name} at home. Offline computers may keep their previous access until they reconnect.",
  dissolved: "The group is gone. Each computer kept its account and key choices.",
});

interface Props {
  revisions?: Record<string, string>;
  checkAccess?: boolean;
  retryPreview?: "pending" | (() => void);
  computers: Computer[];
  rows: LentRow[];
  reload: () => void;
}

const memberName = (c: Computer) =>
  c.state === "offline" || c.state === "never" ? t(c.state, { name: c.shown }) : c.shown;

const memberChoices = (computers: Computer[]) =>
  new Map(computers.map((c) => [c.id, { name: c.name, revision: c.device?.access_revision ?? "" }]));

export function DeviceGroups({
  computers,
  rows: offered,
  revisions,
  checkAccess,
  retryPreview,
  reload,
}: Props) {
  const { api } = useKit();
  const p = usePrivacy();
  const [draft, setDraft] = useState<{
    group: string;
    revision?: string;
    unlinked: Map<string, string>;
  }>();
  const edit = draft?.group;
  const [name, setName] = useState("");
  const [find, setFind] = useState("");
  const [selection, setSelection] = useState(() => memberChoices([]));
  const members = [...selection.keys()];
  const [toolKeys, setToolKeys] = useState<string[] | null>(null);
  const [accounts, setAccounts] = useState<string[] | null>([]);
  const [busy, setBusy] = useState(false);
  const [warnings, setWarnings] = useState<DeviceLimited[]>([]);
  const [saved, setSaved] = useState<{ group: string; offline: boolean }>();
  const { run, error, clearError } = useRun(reload);
  const unlinked = new Map(draft?.unlinked);
  if (draft) {
    for (const [id, choice] of selection) unlinked.set(id, choice.name);
    for (const c of computers) unlinked.delete(c.id);
  }
  const names =
    p.on && unlinked.size
      ? shownNames([...computers, ...[...unlinked].map(([id, name]) => ({ id, name }))], p)
      : undefined;
  const current = names ? computers.map((c) => ({ ...c, shown: names.get(c.id) ?? c.shown })) : computers;
  const devices = current.filter((c) => c.device);
  const groups = [...new Set(devices.flatMap((c) => (c.device?.group ? [c.device.group] : [])))];
  const groupName = groupNames(groups, p);
  const gone = !!edit && !groups.includes(edit);
  const stale = !busy && !!edit && (gone || revisions?.[edit] !== draft?.revision);
  const locked = busy || stale || !!retryPreview;
  if (!devices.length && !warnings.length) return null;
  const open = (group: string) => {
    const selected = devices.filter((c) => c.device?.group === group);
    setFind("");
    clearError();
    setDraft({ group, revision: revisions && (group ? revisions[group] : ""), unlinked: new Map() });
    setName(group);
    setSelection(memberChoices(selected));
    setToolKeys(group ? (selected[0]?.device?.client_key_ids ?? null) : null);
    setAccounts(group ? (selected[0]?.device?.limited_to ?? null) : []);
    setSaved(undefined);
  };
  function select(list: Computer[], checked: boolean) {
    const next = new Map(selection);
    for (const [id, choice] of memberChoices(list)) {
      if (!checked) next.delete(id);
      else if (!next.has(id)) next.set(id, choice);
    }
    setSelection(next);
  }
  const available = devices.filter((c) => !c.device?.group || c.device.group === edit);
  const searchable = available.length > 8 || !!find;
  const shown = available.filter((c) => c.shown.toLowerCase().includes(find.trim().toLowerCase()));
  const ids = new Set(shown.map((c) => c.id));
  const all = shown.length > 0 && shown.every((c) => selection.has(c.id));
  const duplicate = !edit && groups.some((g) => g.toLowerCase() === name.trim().toLowerCase());
  const selected = draft ? available.filter((c) => selection.has(c.id)) : [];
  const hidden = selected.filter((c) => !ids.has(c.id)).length;
  const missing = new Map(draft && selection);
  for (const c of selected) missing.delete(c.id);
  const unavailable = missing.size > 0;
  const changed = checkAccess
    ? selected.filter((c) => selection.get(c.id)?.revision !== c.device?.access_revision)
    : [];
  const needsReview = changed.length > 0 && !busy;
  const widen = !toolKeys && selected.some((c) => c.device?.client_key_ids);
  const choices = accessChoices(
    offered,
    [...(accounts ?? []), ...selected.flatMap((c) => c.device?.limited_to ?? [])],
    p,
  );
  const { rows } = choices;
  const accessLocked = locked || needsReview || (members.length > 0 && choices.ambiguous);
  const review = {
    computers: available,
    isMember: (id: string) => selection.has(id),
    choices,
    accounts,
    toolKeys,
    stale: stale || unavailable || needsReview || !!retryPreview,
  };
  function unavailableMessage() {
    const byId = new Map(devices.map((c) => [c.id, c]));
    return [...missing]
      .map(([id, choice]) => {
        const c = byId.get(id);
        return c?.device?.group
          ? t("moved", { name: c.shown, group: groupName(c.device.group) })
          : t("unlinked", { name: names?.get(id) ?? p.id(choice.name) });
      })
      .join(" ");
  }
  async function save() {
    if (accessLocked || unavailable) return;
    setBusy(true);
    const done = await run(() =>
      api.saveDeviceGroup(
        name.trim(),
        members,
        accounts,
        toolKeys,
        draft?.revision,
        checkAccess && members.length
          ? Object.fromEntries([...selection].map(([id, choice]) => [id, choice.revision]))
          : undefined,
      ),
    );
    setBusy(false);
    if (!done) return;
    setWarnings(done.changed.filter((d) => d.keys?.length));
    setSaved({
      group: members.length ? name.trim() : "",
      offline: done.changed.some(({ device }) => !device.online && selection.has(device.id)),
    });
    setDraft(undefined);
  }
  return (
    <>
      {edit === undefined ? (
        <div class="devices-actions">
          {groups.map((group) => (
            <Button key={group} size="small" onClick={() => open(group)}>
              {groupName(group)} · {devices.filter((c) => c.device?.group === group).length}
            </Button>
          ))}
          {!retryPreview && devices.some((c) => !c.device?.group) && (
            <Button icon="plus" size="small" variant="ghost" onClick={() => open("")}>
              {t("newGroup")}
            </Button>
          )}
          {saved !== undefined && (
            <span role="status" class="devices-muted">
              {saved.group
                ? t(saved.offline ? "savedHome" : "saved", { name: groupName(saved.group) })
                : t("dissolved")}
            </span>
          )}
        </div>
      ) : (
        <section class="device-group-edit">
          {edit ? (
            <strong>{groupName(edit)}</strong>
          ) : (
            <label>
              {t("name")}
              <input
                type="text"
                disabled={busy}
                maxLength={64}
                data-slot="input"
                placeholder={t("hint")}
                value={name}
                onInput={(e) => setName(e.currentTarget.value)}
              />
            </label>
          )}
          {duplicate && <Notice tone="warn">{t("duplicate")}</Notice>}
          <div class="devices-open-head">
            <strong>{t("members")}</strong>
            {searchable && (
              <span class="devices-muted">
                {t("selected", { count: members.length })}
                {hidden > 0 && ` · ${t("hidden", { count: hidden })}`}
              </span>
            )}
          </div>
          {searchable && (
            <div class="devices-actions">
              <Search label={t("find")} value={find} onInput={setFind} />
              {shown.length > 0 ? (
                <Button size="small" disabled={locked} onClick={() => select(shown, !all)}>
                  {all ? t("clear") : t("select", { count: shown.length })}
                </Button>
              ) : (
                <span class="devices-muted">{t("none")}</span>
              )}
            </div>
          )}
          <div class="devices-actions device-group-members">
            {shown.map((c) => (
              <label key={c.id}>
                <input
                  type="checkbox"
                  disabled={locked}
                  checked={selection.has(c.id)}
                  onChange={(e) => select([c], e.currentTarget.checked)}
                />
                {memberName(c)}
              </label>
            ))}
          </div>
          {(!edit || members.length > 0) && (
            <>
              <strong>{t("accounts")}</strong>
              <AccountChoice
                {...choices}
                limit={accounts ?? undefined}
                busy={locked || choices.ambiguous}
                about={{ all: t("all"), chosen: t("chosen") }}
                onChange={setAccounts}
              />
              {!retryPreview &&
                accounts === null &&
                groupLine(
                  t("available"),
                  rows.flatMap(({ id, lent }) => (lent ? (choices.labels.get(id) ?? []) : [])),
                )}
              {rows.some((r) => r.account?.kind === "api_key") && (
                <div>
                  <Button
                    size="small"
                    disabled={locked || choices.ambiguous}
                    onClick={() =>
                      setAccounts(rows.filter((r) => r.account?.kind === "oauth").map((r) => r.id))
                    }
                  >
                    {t("subscriptions")}
                  </Button>
                </div>
              )}
              <strong>{t("toolKeys")}</strong>
              <SegmentedControl
                disabled={locked}
                label={t("toolKeys")}
                choices={[
                  { value: "all", label: t("allKeys") },
                  { value: "chosen", label: t("someKeys") },
                ]}
                value={toolKeys ? "chosen" : "all"}
                onChange={(v) => setToolKeys(v === "all" ? null : [])}
              />
              <p class="dpane-quiet">{t(toolKeys ? "chosenKeys" : "keysAbout")}</p>
              {widen && <Notice tone="warn">{t("widen")}</Notice>}
            </>
          )}
          {(toolKeys || widen) && (!edit || members.length) ? (
            <ToolKeyChoices {...review} change={setToolKeys} busy={locked} />
          ) : (
            <GroupChanges {...review} keys={[]} />
          )}
          {retryPreview ? (
            <Notice tone="warn">{t(retryPreview === "pending" ? "pending" : "previewFailed")}</Notice>
          ) : stale ? (
            <Notice tone="warn">{t(gone ? "gone" : "changed")}</Notice>
          ) : unavailable ? (
            <Notice tone="warn">{unavailableMessage()}</Notice>
          ) : needsReview ? (
            <Notice tone="warn">
              {t("accessChanged", { names: changed.map((c) => c.shown).join(", ") })}
            </Notice>
          ) : (
            error && <Notice tone="danger">{p.on ? t("saveError") : error}</Notice>
          )}
          <div class="devices-actions">
            <Button
              variant="primary"
              busy={busy}
              disabled={
                accessLocked || unavailable || !name.trim() || duplicate || (!edit && !members.length)
              }
              onClick={save}
            >
              {t(edit && !members.length ? "remove" : "save")}
            </Button>
            {retryPreview
              ? retryPreview !== "pending" && <Button onClick={retryPreview}>{t("retry")}</Button>
              : stale && edit && !gone && <Button onClick={() => open(edit)}>{t("refresh")}</Button>}
            {!locked && unavailable && draft && (
              <Button
                onClick={() => {
                  clearError();
                  setDraft({ ...draft, unlinked });
                  setSelection(new Map([...selection].filter(([id]) => !missing.has(id))));
                }}
              >
                {t("removeFromDraft", { count: missing.size })}
              </Button>
            )}
            {!locked && !unavailable && needsReview && (
              <Button
                onClick={() => {
                  clearError();
                  setSelection(memberChoices(selected));
                }}
              >
                {t("review")}
              </Button>
            )}
            <Button disabled={busy} onClick={() => setDraft(undefined)}>
              {t("cancel")}
            </Button>
          </div>
        </section>
      )}
      {warnings.map(
        ({ device, keys }) => keys && <KeysLeft key={device.id} name={p.id(device.name)} keys={keys} />,
      )}
    </>
  );
}

interface Review {
  computers: Computer[];
  isMember: (id: string) => boolean;
  choices: ReturnType<typeof accessChoices>;
  accounts: string[] | null;
  toolKeys: string[] | null;
  stale: boolean;
}

function ToolKeyChoices(
  props: Review & {
    change: (ids: string[]) => void;
    busy: boolean;
  },
) {
  const keys = useToolKeys();
  const now = useNow();
  const p = usePrivacy();
  const { toolKeys: selected, change, busy } = props;
  const own = new Map(keys.data?.keys.filter((k) => k.source !== "home").map((k) => [k.id, k]));
  const name = (id: string) => toolKeyName(p, own.get(id), id, now);
  const active = [...own.values()]
    .filter((k) => !toolKeyExpired(k, now))
    .map((k) => ({ id: k.id, name: name(k.id) }));
  const ids = new Set([...active.map((k) => k.id), ...(selected ?? [])]);
  return (
    <>
      {keys.error && (
        <Notice tone="danger">
          {t("unknown")} {p.text(keys.error)}
        </Notice>
      )}
      {keys.loading && <p class="dpane-quiet">{t("checking")}</p>}
      {selected?.length === 0 && <p class="dpane-quiet">{t("noKeys")}</p>}
      {selected && keys.data && (
        <ul class="dpane-checks device-group-members">
          {[...ids].map((id) => (
            <li key={id}>
              <label>
                <input
                  type="checkbox"
                  disabled={busy}
                  checked={selected.includes(id)}
                  onChange={(e) =>
                    change(e.currentTarget.checked ? [...selected, id] : selected.filter((v) => v !== id))
                  }
                />
                <span class="dpane-main">{name(id)}</span>
              </label>
            </li>
          ))}
        </ul>
      )}
      <GroupChanges {...props} keys={keys.data ? active : undefined} keyName={name} />
    </>
  );
}

type Choice = { id: string; name: string };
type Line = [label: string, items: string[]];

function compare(
  items: Choice[],
  current: string[] | undefined,
  chosen: string[] | null,
  [add, remove, future]: [string, string, string],
): Line[] {
  const gained: string[] = [];
  const lost: string[] = [];
  for (const { id, name } of items) {
    const before = current?.includes(id) ?? true;
    const after = chosen?.includes(id) ?? true;
    if (before !== after) (after ? gained : lost).push(name);
  }
  const lines: Line[] = [];
  if (gained.length) lines.push([add, gained]);
  if (lost.length) lines.push([remove, lost]);
  if (!current && chosen) lines.push([future, [t("exclude")]]);
  if (current && !chosen) lines.push([future, [t("include")]]);
  return lines;
}

function GroupChanges(props: Review & { keys: Choice[] | undefined; keyName?: (id: string) => string }) {
  if (props.stale) return null;
  const { computers, isMember, choices, accounts, keys, toolKeys, keyName } = props;
  const offered = [...choices.labels].map(([id, name]) => ({ id, name }));
  const groups = new Map<string, { names: string[]; title: "leaving" | "joining" | ""; lines: Line[] }>();
  let delayed = false;
  for (const computer of computers) {
    const { device, id } = computer;
    if (!device) continue;
    const leaving = !isMember(id);
    if (leaving && !device.group) continue;
    const title = leaving ? "leaving" : device.group ? "" : "joining";
    const lines: Line[] = [];
    if (!leaving) {
      lines.push(
        ...compare(offered, device.limited_to, accounts, [
          t("addAccounts"),
          t("removeAccounts"),
          t("futureAccounts"),
        ]),
      );
      const old = device.client_key_ids;
      lines.push(...compare(keys ?? [], old, toolKeys, [t("addKeys"), t("removeKeys"), t("futureKeys")]));
      if (keys && toolKeys && keyName) {
        const inactive = (ids: string[], other: string[]) =>
          ids.filter((id) => !other.includes(id) && !keys.some((k) => k.id === id)).map(keyName);
        const cleared = inactive(old ?? [], toolKeys);
        const added = inactive(toolKeys, old ?? []);
        if (cleared.length) lines.push([t("cleared"), cleared]);
        if (added.length) lines.push([t("inactive"), added]);
      }
      if (!device.online && lines.length) delayed = true;
    }
    if (!title && !lines.length) continue;
    const key = JSON.stringify([title, lines]);
    const group = groups.get(key) ?? { names: [], title, lines };
    group.names.push(memberName(computer));
    groups.set(key, group);
  }
  if (!groups.size) return null;
  return (
    <div data-part="group-changes" role="status">
      <strong>{t("changes")}</strong>
      {[...groups.values()].map(({ names, title, lines }) => (
        <div>
          {title && <span class="devices-muted">{t(title)} · </span>}
          <strong>{names.join(", ")}</strong>
          {lines.length
            ? lines.map(([label, items]) => groupLine(label, items))
            : (keys || title === "leaving") && <div class="devices-muted">{t("keep")}</div>}
        </div>
      ))}
      {delayed && <span class="devices-muted">{t("delayed")}</span>}
    </div>
  );
}

function groupLine(label: string, items: string[]) {
  return (
    <div class="group-change">
      <span class="devices-muted">{label}</span>
      {items.length > 4 ? (
        <details>
          <summary>{t("many", { count: items.length })}</summary>
          {items.join(", ")}
        </details>
      ) : (
        items.join(", ") || t("noAccounts")
      )}
    </div>
  );
}
