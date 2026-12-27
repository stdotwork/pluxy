import { useRef, useState } from "preact/hooks";
import type { Device, LinkStatus } from "../api/devices";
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
  again: "Retry {name}",
  failedCount: "Retry failed ({count})",
  requested: "Requested · {name}",
  unsent: "Not sent · {name}",
  skipped: "Skipped · {name}",
  dismiss: "Dismiss",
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
  if (u?.latest ? !olderThan(c.version, u.latest) : !c.outdated) return;
  if (!c.device.online) return "offline";
  if (!u || u.state === "local") return "local";
  if (!u.allowed) return "disabled";
  if (u.state === "failed" || u.state === "refused" || u.state === "ready") return u.state;
  return "local";
}

function sameTarget(c: Computer, d?: Device) {
  return (
    d?.online &&
    d.update?.allowed &&
    d.name === c.name &&
    d.version === c.version &&
    d.linked_at === c.device?.linked_at &&
    d.update.latest === c.device?.update?.latest &&
    d.update.state === c.device?.update?.state
  );
}

type Action = "ready" | "retry";
type Result = { computer: Computer; outcome: "requested" | "unsent" | "skipped" };
const sending = new Set<string>();

function UpdateActions({
  computers,
  reload,
  single,
}: {
  computers: Computer[];
  reload: () => void;
  single?: boolean;
}) {
  const { api, unauthorized } = useKit();
  const [busy, setBusy] = useState<Action>();
  const [results, setResults] = useState(new Map<string, Result>());
  const feedback = useRef<HTMLDivElement>(null);
  const ready: Computer[] = [];
  const failed: Computer[] = [];
  for (const c of computers) {
    if (results.size) {
      const r = results.get(c.id);
      if (r?.outcome === "unsent" && sameTarget(r.computer, c.device)) failed.push(c);
      continue;
    }
    const state = updateState(c);
    if (state === "ready") ready.push(c);
    if (state === "failed" && c.device?.update?.latest) failed.push(c);
  }
  async function request(c: Computer) {
    if (sending.has(c.id)) return "skipped";
    sending.add(c.id);
    try {
      const list = await api.devices();
      if (list.status === 401) return;
      if (list.status !== 200) return "unsent";
      const device = list.body?.devices.find((d) => d.id === c.id);
      if (!sameTarget(c, device)) return "skipped";
      const r = await api.updateDevice(c.id);
      if (r.status === 401) return;
      return r.status === 202 ? "requested" : "unsent";
    } finally {
      sending.delete(c.id);
    }
  }
  async function ask(targets: Computer[], kind: Action) {
    setBusy(kind);
    const button = document.activeElement;
    const next = new Map(results);
    for (const c of targets) {
      const outcome = await request(c);
      if (!outcome) {
        setBusy(undefined);
        return unauthorized();
      }
      next.set(c.id, { computer: c, outcome });
    }
    setResults(next);
    if (document.activeElement === button && button !== document.body)
      queueMicrotask(() => {
        feedback.current?.focus();
        feedback.current?.scrollIntoView?.({ block: "nearest" });
      });
    setBusy(undefined);
    reload();
  }
  function dismiss() {
    const section = feedback.current?.parentElement?.parentElement;
    setResults(new Map());
    queueMicrotask(() => section?.querySelector<HTMLElement>("summary,button")?.focus());
  }
  function action(targets: Computer[], kind: Action) {
    const retry = kind === "retry";
    const first = targets[0];
    if (!first) return null;
    return (
      <Button
        disabled={busy !== undefined && busy !== kind}
        onClick={() => ask(targets, kind)}
        title={targets.map((c) => c.shown).join(", ")}
      >
        {single
          ? t(retry ? "retry" : "update")
          : targets.length === 1
            ? t(retry ? "again" : "one", { name: first.shown })
            : t(retry ? "failedCount" : "all", { count: targets.length })}
      </Button>
    );
  }
  return (
    <>
      {action(ready, "ready")}
      {action(failed, "retry")}
      {results.size > 0 && (
        <div class="devices-actions" style={{ flexBasis: "100%" }}>
          <div ref={feedback} role="status" tabIndex={-1} class="devices-muted">
            {computers.map((c) => {
              const result = results.get(c.id);
              if (!result) return null;
              return (
                <div key={c.id} class={result.outcome === "unsent" ? "device-failed" : undefined}>
                  {t(result.outcome, { name: c.shown })}
                </div>
              );
            })}
          </div>
          <Button size="small" variant="ghost" disabled={busy !== undefined} onClick={dismiss}>
            {t("dismiss")}
          </Button>
        </div>
      )}
    </>
  );
}

export function UpdateOne({ computer, reload }: { computer: Computer; reload: () => void }) {
  const state = updateState(computer);
  if (!state) return null;
  return (
    <div class="devices-actions">
      <span class="devices-muted">{t(state)}</span>
      <UpdateActions key={state} single computers={[computer]} reload={reload} />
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
      <UpdateActions computers={computers} reload={reload} />
    </div>
  );
}
