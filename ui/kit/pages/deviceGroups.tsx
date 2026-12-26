import { useState } from "preact/hooks";
import type { DeviceLimited } from "../api/devices";
import { Button } from "../base";
import { usePrivacy } from "../privacy";
import { strings } from "../strings";
import { Notice, useKit } from "../ui";
import type { Computer } from "./computers";
import { AccountChoice } from "./deviceAccess";
import { KeysLeft } from "./devicePanel";
import { useRun } from "./deviceParts";
import type { LentRow } from "./devices.helpers";

const t = strings("deviceGroups", {
  newGroup: "New group",
  members: "Computers",
  name: "Group name",
  hint: "Work or servers",
  about:
    "Saving replaces the account choices on every selected computer. Unchecked computers keep their choices.",
  accounts: "Accounts for this group",
  all: "Every account this home lends, including future accounts and API keys.",
  chosen: "Only checked accounts. New accounts stay off until you add them here.",
  subscriptions: "Select subscriptions only",
  save: "Save group",
  remove: "Dissolve group",
  cancel: "Cancel",
  duplicate: "That group already exists. Open it to change its computers.",
  saved: "Saved {name}.",
  dissolved: "The group is gone. Each computer kept its account choices.",
});

interface Props {
  computers: Computer[];
  rows: LentRow[];
  reload: () => void;
}

export function DeviceGroups({ computers, rows, reload }: Props) {
  const { api } = useKit();
  const p = usePrivacy();
  const devices = computers.filter((c) => c.device);
  const groups = [...new Set(devices.flatMap((c) => (c.device?.group ? [c.device.group] : [])))];
  const [edit, setEdit] = useState<string>();
  const [name, setName] = useState("");
  const [members, setMembers] = useState<string[]>([]);
  const [accounts, setAccounts] = useState<string[] | null>([]);
  const [busy, setBusy] = useState(false);
  const [warnings, setWarnings] = useState<DeviceLimited[]>([]);
  const [saved, setSaved] = useState<string>();
  const { run, error } = useRun(reload);
  if (computers.length < 4 && groups.length === 0 && !saved) return null;
  const open = (group: string) => {
    const selected = devices.filter((c) => c.device?.group === group);
    setEdit(group);
    setName(group);
    setMembers(selected.map((c) => c.id));
    setAccounts(group ? (selected[0]?.device?.limited_to ?? null) : []);
    setSaved(undefined);
  };
  const duplicate = !edit && groups.some((g) => g.toLowerCase() === name.trim().toLowerCase());
  async function save() {
    setBusy(true);
    const done = await run(() => api.saveDeviceGroup(name.trim(), members, accounts));
    setBusy(false);
    if (!done) return;
    setWarnings(done.changed.filter((d) => d.keys?.length));
    setSaved(members.length ? name.trim() : "");
    setEdit(undefined);
  }
  return (
    <>
      {edit === undefined ? (
        <div class="devices-actions">
          {groups.map((group) => (
            <Button key={group} size="small" onClick={() => open(group)}>
              {p.id(group)} · {devices.filter((c) => c.device?.group === group).length}
            </Button>
          ))}
          {devices.some((c) => !c.device?.group) && (
            <Button icon="plus" size="small" variant="ghost" onClick={() => open("")}>
              {t("newGroup")}
            </Button>
          )}
          {saved !== undefined && (
            <span role="status" class="devices-muted">
              {saved ? t("saved", { name: p.id(saved) }) : t("dissolved")}
            </span>
          )}
        </div>
      ) : (
        <section class="device-group-edit">
          {edit ? (
            <strong>{p.id(edit)}</strong>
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
          <strong>{t("members")}</strong>
          <div class="devices-actions">
            {devices
              .filter((c) => !c.device?.group || c.device.group === edit)
              .map((c) => (
                <label key={c.id}>
                  <input
                    type="checkbox"
                    disabled={busy}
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
                busy={busy}
                about={{ all: t("all"), chosen: t("chosen") }}
                onChange={setAccounts}
              />
              {rows.some((r) => r.account?.kind === "api_key") && (
                <div>
                  <Button
                    size="small"
                    disabled={busy}
                    onClick={() =>
                      setAccounts(rows.filter((r) => r.account?.kind === "oauth").map((r) => r.id))
                    }
                  >
                    {t("subscriptions")}
                  </Button>
                </div>
              )}
            </>
          )}
          <p class="devices-muted">{t("about")}</p>
          {error && <Notice tone="danger">{p.text(error, [name])}</Notice>}
          <div class="devices-actions">
            <Button
              variant="primary"
              busy={busy}
              disabled={!name.trim() || duplicate || (!edit && !members.length)}
              onClick={save}
            >
              {t(members.length ? "save" : "remove")}
            </Button>
            <Button disabled={busy} onClick={() => setEdit(undefined)}>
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
