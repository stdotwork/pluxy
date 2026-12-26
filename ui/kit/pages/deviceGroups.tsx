import { useState } from "preact/hooks";
import type { DeviceLimited } from "../api/devices";
import { Button, Search, SegmentedControl } from "../base";
import { useNow } from "../parts";
import { usePrivacy } from "../privacy";
import { strings } from "../strings";
import { Notice, useKit, useLoad } from "../ui";
import type { Computer } from "./computers";
import { AccountChoice, groupNames, toolKeyExpired, toolKeyName } from "./deviceAccess";
import { KeysLeft } from "./devicePanel";
import { useRun } from "./deviceParts";
import type { LentRow } from "./devices.helpers";

const t = strings("deviceGroups", {
  newGroup: "New group",
  members: "Computers",
  find: "Find computers for this group",
  selected: "{count} selected",
  select: "Select all shown ({count})",
  clear: "Clear shown",
  none: "No matching computers.",
  name: "Group name",
  hint: "Work or servers",
  about:
    "Saving replaces the account and key choices on selected computers. Unchecked computers keep theirs.",
  accounts: "Accounts for this group",
  all: "Every account this home lends, including future accounts and API keys.",
  chosen: "Only checked accounts. New accounts stay off until you add them here.",
  toolKeys: "Tool keys from home",
  allKeys: "All keys",
  someKeys: "Choose keys",
  keysAbout: "Includes new keys and guest keys. Each computer still accepts its own local keys.",
  chosenKeys:
    "Only checked, unexpired keys from home work. A key can be used by more than one app. Local keys still work.",
  widen: "Some selected computers accept fewer keys today. Saving will give them all keys from home.",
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
  saved: "Saved {name}.",
  dissolved: "The group is gone. Each computer kept its account and key choices.",
});

interface Props {
  revisions?: Record<string, string>;
  computers: Computer[];
  rows: LentRow[];
  reload: () => void;
}

export function DeviceGroups({ computers, rows, revisions, reload }: Props) {
  const { api } = useKit();
  const p = usePrivacy();
  const devices = computers.filter((c) => c.device);
  const groups = [...new Set(devices.flatMap((c) => (c.device?.group ? [c.device.group] : [])))];
  const groupName = groupNames(groups, p);
  const [draft, setDraft] = useState<{ group: string; revision?: string }>();
  const edit = draft?.group;
  const [name, setName] = useState("");
  const [find, setFind] = useState("");
  const [members, setMembers] = useState<string[]>([]);
  const [toolKeys, setToolKeys] = useState<string[] | null>(null);
  const [accounts, setAccounts] = useState<string[] | null>([]);
  const [busy, setBusy] = useState(false);
  const [warnings, setWarnings] = useState<DeviceLimited[]>([]);
  const [saved, setSaved] = useState<string>();
  const { run, error, clearError } = useRun(reload);
  const gone = !!edit && !groups.includes(edit);
  const stale = !busy && !!edit && (gone || revisions?.[edit] !== draft?.revision);
  const locked = busy || stale;
  if (!devices.length && !warnings.length) return null;
  const open = (group: string) => {
    const selected = devices.filter((c) => c.device?.group === group);
    setFind("");
    clearError();
    setDraft({ group, revision: revisions && (group ? revisions[group] : "") });
    setName(group);
    setMembers(selected.map((c) => c.id));
    setToolKeys(group ? (selected[0]?.device?.client_key_ids ?? null) : null);
    setAccounts(group ? (selected[0]?.device?.limited_to ?? null) : []);
    setSaved(undefined);
  };
  const available = devices.filter((c) => !c.device?.group || c.device.group === edit);
  const shown = available.filter((c) => c.shown.toLowerCase().includes(find.trim().toLowerCase()));
  const ids = new Set(shown.map((c) => c.id));
  const all = shown.length > 0 && shown.every((c) => members.includes(c.id));
  const duplicate = !edit && groups.some((g) => g.toLowerCase() === name.trim().toLowerCase());
  async function save() {
    if (locked) return;
    setBusy(true);
    const done = await run(() =>
      api.saveDeviceGroup(name.trim(), members, accounts, toolKeys, draft?.revision),
    );
    setBusy(false);
    if (!done) return;
    setWarnings(done.changed.filter((d) => d.keys?.length));
    setSaved(members.length ? name.trim() : "");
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
          {devices.some((c) => !c.device?.group) && (
            <Button icon="plus" size="small" variant="ghost" onClick={() => open("")}>
              {t("newGroup")}
            </Button>
          )}
          {saved !== undefined && (
            <span role="status" class="devices-muted">
              {saved ? t("saved", { name: groupName(saved) }) : t("dissolved")}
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
            {available.length > 8 && (
              <span class="devices-muted">{t("selected", { count: members.length })}</span>
            )}
          </div>
          {available.length > 8 && (
            <div class="devices-actions">
              <Search label={t("find")} value={find} onInput={setFind} />
              {shown.length > 0 ? (
                <Button
                  size="small"
                  disabled={locked}
                  onClick={() =>
                    setMembers(
                      all ? members.filter((id) => !ids.has(id)) : [...new Set([...members, ...ids])],
                    )
                  }
                >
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
                  checked={members.includes(c.id)}
                  onChange={(e) =>
                    setMembers(
                      e.currentTarget.checked ? [...members, c.id] : members.filter((id) => id !== c.id),
                    )
                  }
                />
                {c.shown}
              </label>
            ))}
          </div>
          {(!edit || members.length > 0) && (
            <>
              <strong>{t("accounts")}</strong>
              <AccountChoice
                rows={rows}
                limit={accounts ?? undefined}
                busy={locked}
                about={{ all: t("all"), chosen: t("chosen") }}
                onChange={setAccounts}
              />
              {rows.some((r) => r.account?.kind === "api_key") && (
                <div>
                  <Button
                    size="small"
                    disabled={locked}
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
              {toolKeys ? (
                <ToolKeyChoices selected={toolKeys} change={setToolKeys} busy={locked} />
              ) : (
                devices.some((c) => members.includes(c.id) && c.device?.client_key_ids) && (
                  <Notice tone="warn">{t("widen")}</Notice>
                )
              )}
            </>
          )}
          <p class="devices-muted">{t("about")}</p>
          {stale ? (
            <Notice tone="warn">{t(gone ? "gone" : "changed")}</Notice>
          ) : (
            error && <Notice tone="danger">{p.text(error, [name])}</Notice>
          )}
          <div class="devices-actions">
            <Button
              variant="primary"
              busy={busy}
              disabled={locked || !name.trim() || duplicate || (!edit && !members.length)}
              onClick={save}
            >
              {t(members.length ? "save" : "remove")}
            </Button>
            {stale && edit && !gone && <Button onClick={() => open(edit)}>{t("refresh")}</Button>}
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

function ToolKeyChoices(props: { selected: string[]; change: (ids: string[]) => void; busy: boolean }) {
  const { api } = useKit();
  const keys = useLoad("keys", api.clientKeys);
  const now = useNow();
  const p = usePrivacy();
  const { selected, change, busy } = props;
  const own =
    keys.data?.keys.filter(
      (k) => k.source !== "home" && (!toolKeyExpired(k, now) || selected.includes(k.id)),
    ) ?? [];
  const ids = new Set([...own.map((k) => k.id), ...selected]);
  return (
    <>
      {keys.error && <Notice tone="danger">{p.text(keys.error)}</Notice>}
      {!selected.length && <p class="dpane-quiet">{t("noKeys")}</p>}
      {keys.data && (
        <ul class="dpane-checks device-group-members">
          {[...ids].map((id) => {
            const k = own.find((k) => k.id === id);
            return (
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
                  <span class="dpane-main">{toolKeyName(p, k, id, now)}</span>
                </label>
              </li>
            );
          })}
        </ul>
      )}
    </>
  );
}
