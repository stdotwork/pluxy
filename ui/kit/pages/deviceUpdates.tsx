import { useState } from "preact/hooks";
import type { LinkStatus } from "../api/devices";
import { Button } from "../base";
import { strings } from "../strings";
import { Notice, useKit } from "../ui";
import { type Computer, olderThan } from "./computers";
import { useRun } from "./deviceParts";

const t = strings("deviceUpdates", {
  allow: "Allow updates from home",
  stop: "Stop updates from home",
  about:
    "Your home can ask this computer to install the latest signed release. It restarts after requests finish.",
  off: "Only you can update pluxy here. Allow your home to install signed releases and restart pluxy after requests finish.",
  behind: { one: "One computer is behind", other: "{count} computers are behind" },
  update: "Update pluxy",
  all: "Update all ({count})",
  one: "Update {name}",
  working: "Updating…",
  waiting: "Waiting for requests to finish before restarting.",
  failed: "The update failed. Check Updates on that computer for details.",
  refused: "pluxy could not verify this release. Nothing was installed.",
  restored: "Back on the previous version. Check Updates on that computer before trying again.",
  local: "Update pluxy there the way it was installed.",
  disabled: "Choose “Allow updates from home” in Devices on that computer first.",
  offline: "Connect this computer to update it.",
  ready: "Installs the latest signed release and restarts after requests finish.",
  retry: "Try again",
  problem: "Could not reach {name}. Refresh and try again.",
});

export function UpdatePermission({ link, reload }: { link: LinkStatus; reload: () => void }) {
  const { api } = useKit();
  const { run, error } = useRun(reload);
  const [busy, setBusy] = useState(false);
  const id = link.home?.core_id;
  const u = link.update;
  if (!id || !u || (!u.allowed && u.state === "local")) return null;
  return (
    <div class="devices-open-head">
      <span class="devices-device-main devices-muted">{t(u.allowed ? "about" : "off")}</span>
      <Button
        disabled={busy}
        onClick={async () => {
          setBusy(true);
          await run(() => api.allowDeviceUpdates(id, !u.allowed));
          setBusy(false);
        }}
      >
        {t(u.allowed ? "stop" : "allow")}
      </Button>
      {error && <Notice tone="danger">{error}</Notice>}
    </div>
  );
}

export function updateState(c: Computer) {
  const u = c.device?.update;
  if (!c.device) return;
  if (u?.state === "checking" || u?.state === "installing") return "working";
  if (u?.state === "restarting") return "waiting";
  if (u?.state === "restored") return "restored";
  if (!c.outdated && !olderThan(c.version, u?.latest)) return;
  if (!c.device.online) return "offline";
  if (!u || u.state === "local") return "local";
  if (!u.allowed) return "disabled";
  if (u.state === "failed" || u.state === "refused" || u.state === "ready") return u.state;
  return "local";
}

function UpdateButton({
  targets,
  reload,
  single,
}: {
  targets: Computer[];
  reload: () => void;
  single?: boolean;
}) {
  const { api, unauthorized } = useKit();
  const [busy, setBusy] = useState(false);
  const [failed, setFailed] = useState<string[]>([]);
  const first = targets[0];
  async function ask() {
    setBusy(true);
    const errors: string[] = [];
    for (const c of targets) {
      const r = await api.updateDevice(c.id);
      if (r.status === 401) {
        unauthorized();
        break;
      }
      if (r.status !== 202) errors.push(c.shown);
    }
    setFailed(errors);
    setBusy(false);
    reload();
  }
  return (
    <>
      {first && (
        <Button disabled={busy} onClick={ask}>
          {busy
            ? t("working")
            : single
              ? t(updateState(first) === "ready" ? "update" : "retry")
              : targets.length === 1
                ? t("one", { name: first.shown })
                : t("all", { count: targets.length })}
        </Button>
      )}
      {failed.length > 0 && <Notice tone="danger">{t("problem", { name: failed.join(", ") })}</Notice>}
    </>
  );
}

export function UpdateOne({ computer, reload }: { computer: Computer; reload: () => void }) {
  const state = updateState(computer);
  if (!state) return null;
  return (
    <div class="devices-actions">
      <span class="devices-muted">{t(state)}</span>
      {(state === "ready" || state === "refused" || state === "failed") && (
        <UpdateButton single targets={[computer]} reload={reload} />
      )}
    </div>
  );
}

export function DeviceUpdates({
  computers,
  reload,
  pick,
}: {
  computers: Computer[];
  reload: () => void;
  pick: (id: string) => void;
}) {
  let count = 0;
  const groups = new Map<NonNullable<ReturnType<typeof updateState>>, Computer[]>();
  for (const c of computers) {
    const state = updateState(c);
    if (!state) continue;
    count++;
    const members = groups.get(state);
    if (members) members.push(c);
    else groups.set(state, [c]);
  }
  if (!count) return null;
  return (
    <div class="device-updates">
      <details>
        <summary>{t("behind", { count })}</summary>
        {Array.from(groups, ([state, members]) => (
          <div class="device-update-group" key={state}>
            <span class="devices-muted">{t(state)}</span>
            <div class="devices-actions">
              {members.map((c) => (
                <Button key={c.id} size="small" onClick={() => pick(c.id)}>
                  {c.shown} · {c.version}
                </Button>
              ))}
            </div>
          </div>
        ))}
      </details>
      <UpdateButton targets={groups.get("ready") ?? []} reload={reload} />
    </div>
  );
}
