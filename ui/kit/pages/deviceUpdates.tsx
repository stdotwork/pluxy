import { type ComponentChildren, createContext } from "preact";
import { useContext, useLayoutEffect, useRef, useState } from "preact/hooks";
import type { Device, LinkStatus } from "../api/devices";
import { Button, Dialog } from "../base";
import { usePrivacy } from "../privacy";
import { strings } from "../strings";
import { Notice, useKit } from "../ui";
import { type Computer, needsUpdate, shownNames } from "./computers";
import { useRun } from "./deviceParts";

const t = strings("deviceUpdates", {
  allow: "Allow updates from home",
  stop: "Stop updates from home",
  about:
    "Your home can ask this computer to install the latest signed release. It restarts after requests finish.",
  off: "Only you can update pluxy here. Allow your home to install signed releases and restart pluxy after requests finish.",
  behind: { one: "One computer is behind", other: "{count} computers are behind" },
  update: "Update pluxy",
  available: "pluxy {version} → {latest}",
  installed: "pluxy {version}",
  review: "Review updates ({count})",
  reviewRetries: "Review retries ({count})",
  apply: "Update {count} computers",
  retryBatch: "Retry {count} updates",
  changed: "A computer changed. Review the list again before updating.",
  restart: "Each computer installs the latest signed release. pluxy restarts there after requests finish.",
  cancel: "Cancel",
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
  receipt: "Update results",
  requested: "Requested · {name}",
  unsent: "Not sent · {name}",
  skipped: "Skipped · {name}",
  unconfirmed: "Not confirmed · {name}. Check its status before trying again.",
  checkFailed: "Could not check {name}. The update request is still unconfirmed.",
  checked: "Still eligible for an update · {name}",
  check: "Check status",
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
  if (!needsUpdate(c)) return;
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
    d.since === c.device?.since &&
    d.linked_at === c.device?.linked_at &&
    d.update.latest === c.device?.update?.latest &&
    d.update.state === c.device?.update?.state
  );
}

type Action = "ready" | "retry";
type Outcome = "requested" | "unsent" | "skipped" | "unconfirmed" | "checkFailed" | "checked";
type Result = { computer: Computer; outcome: Outcome };

function sameSelection(c: Computer, d?: Device) {
  return sameTarget(c, d) && d?.group === c.device?.group;
}

function useRequests(devices?: Device[]) {
  const { api, unauthorized } = useKit();
  const latest = useRef(new Map<string, Device>());
  const active = useRef(false);
  const [busy, setBusy] = useState(false);
  const [results, setResults] = useState(new Map<string, Result>());
  const [receipt, setReceipt] = useState(new Map<string, Result>());
  useLayoutEffect(() => {
    latest.current = new Map(devices?.map((device) => [device.id, device]));
    return () => latest.current.clear();
  }, [devices]);
  useLayoutEffect(() => {
    if (results.size) {
      const kept = new Map(results);
      for (const [id, result] of results) {
        const device = latest.current.get(id);
        if (!device || (result.outcome !== "skipped" && !sameTarget(result.computer, device)))
          kept.delete(id);
      }
      if (kept.size !== results.size) setResults(kept);
    }
  }, [devices, results]);
  const current = (c: Computer) => sameSelection(c, latest.current.get(c.id));
  async function request(c: Computer, check: boolean): Promise<Outcome | undefined> {
    if (!current(c)) return "skipped";
    const list = await api.devices();
    if (list.status === 401) return;
    if (list.status !== 200 || !list.body) return check ? "checkFailed" : "unsent";
    const device = list.body.devices.find((d) => d.id === c.id);
    if (!current(c) || !sameSelection(c, device)) return "skipped";
    if (check) return "checked";
    const r = await api.updateDevice(c.id);
    if (r.status === 401) return;
    if (r.status === 0) return "unconfirmed";
    return r.status === 202 ? "requested" : "unsent";
  }
  async function send(targets: Computer[], check: boolean) {
    if (active.current) return false;
    active.current = true;
    setBusy(true);
    try {
      const next = new Map(results);
      const batch = new Map(receipt);
      const reviewed = !check && targets.length > 1 && !receipt.size;
      for (const c of targets) {
        const outcome = await request(c, check);
        if (!outcome) {
          unauthorized();
          return false;
        }
        const result = { computer: c, outcome };
        next.set(c.id, result);
        if (reviewed || receipt.has(c.id)) batch.set(c.id, result);
      }
      setReceipt(batch);
      setResults(next);
      return true;
    } finally {
      active.current = false;
      setBusy(false);
    }
  }
  function clear(computers: Computer[], dismissBatch: boolean) {
    const next = new Map(results);
    for (const c of computers) {
      const outcome = next.get(c.id)?.outcome;
      if (outcome !== "unconfirmed" && outcome !== "checkFailed") next.delete(c.id);
    }
    if (dismissBatch) setReceipt(new Map());
    setResults(next);
  }
  return { busy, results, receipt, send, clear };
}

interface UpdateView {
  computers?: Computer[];
  rows?: Computer[];
}

const Requests = createContext<(ReturnType<typeof useRequests> & UpdateView) | undefined>(undefined);

export function UpdateScope(props: UpdateView & { devices?: Device[]; children: ComponentChildren }) {
  const requests = useRequests(props.devices);
  return (
    <Requests.Provider value={{ ...requests, rows: props.rows, computers: props.computers }}>
      {props.children}
    </Requests.Provider>
  );
}

type Batch = { targets: Computer[]; kind: Action };

function UpdateReview({
  review,
  eligible,
  busy,
  close,
  ask,
}: {
  review: Batch | undefined;
  eligible: Computer[];
  busy: boolean;
  close: () => void;
  ask: (targets: Computer[]) => Promise<void>;
}) {
  const privacy = usePrivacy();
  const retry = review?.kind === "retry";
  const targets = review?.targets ?? [];
  const computers = useContext(Requests)?.computers;
  const names = new Map(review && computers?.map((c) => [c.id, c.shown]));
  const current = new Map(review && eligible.map((c) => [c.id, c.device]));
  const changed = targets.some((c) => !sameSelection(c, current.get(c.id)));
  return (
    <Dialog
      open={!!review}
      title={t(retry ? "reviewRetries" : "review", { count: targets.length })}
      description={t("restart")}
      onClose={close}
      actions={
        <>
          <Button onClick={close}>{t("cancel")}</Button>
          <Button
            variant="primary"
            disabled={busy || changed}
            onClick={() => {
              if (!review || changed) return;
              close();
              return ask(targets);
            }}
          >
            {t(retry ? "retryBatch" : "apply", { count: targets.length })}
          </Button>
        </>
      }
    >
      {changed && (
        <p role="alert" class="device-failed">
          {t("changed")}
        </p>
      )}
      <ul class="device-update-review">
        {targets.map((c) => {
          const latest = c.device?.update?.latest;
          const group = privacy.id(c.device?.group);
          return (
            <li key={c.id}>
              <strong>{names.get(c.id) ?? privacy.id(c.name)}</strong>
              <span class="devices-muted">
                {group && <>{group} · </>}
                {c.version &&
                  (latest
                    ? t("available", { version: c.version, latest })
                    : t("installed", { version: c.version }))}
              </span>
            </li>
          );
        })}
      </ul>
    </Dialog>
  );
}

function UpdateActions({
  computers,
  reload,
  single,
}: {
  computers: Computer[];
  reload: () => void;
  single?: boolean;
}) {
  const requests = useContext(Requests);
  const feedback = useRef<HTMLDivElement>(null);
  const [review, setReview] = useState<Batch>();
  const privacy = usePrivacy();
  if (!requests) return null;
  const { busy, results, receipt, send, clear } = requests;
  const batch = !single && receipt.size > 0;
  const ready: Computer[] = [];
  const failed: Computer[] = [];
  const uncertain: Computer[] = [];
  const shown = computers.filter((c) => {
    const r = results.get(c.id);
    return r && (!single || r.outcome !== "skipped") && (!batch || receipt.has(c.id));
  });
  const reported = batch ? Array.from(receipt.values(), (r) => r.computer) : shown;
  const names = batch && shownNames([...(requests.computers ?? []), ...reported], privacy);
  for (const c of reported.length ? shown : computers) {
    const result = results.get(c.id);
    if (shown.length && result) {
      if (result.outcome === "unsent" || result.outcome === "checked") failed.push(c);
      if (result.outcome === "unconfirmed" || result.outcome === "checkFailed") uncertain.push(c);
      continue;
    }
    const state = updateState(c);
    if (state === "ready") ready.push(c);
    if (state === "failed" && c.device?.update?.latest) failed.push(c);
  }
  async function ask(targets: Computer[], check = false) {
    const button = document.activeElement;
    if (!(await send(targets, check))) return;
    if (document.activeElement === button || document.activeElement === document.body)
      queueMicrotask(() => {
        feedback.current?.focus();
        feedback.current?.scrollIntoView?.({ block: "nearest" });
      });
    reload();
  }
  function dismiss() {
    const section = feedback.current?.parentElement?.parentElement;
    const list = section?.closest?.(".dlist");
    clear(reported, batch);
    queueMicrotask(() =>
      (section?.isConnected
        ? section.querySelector<HTMLElement>("summary,button")
        : list?.querySelector<HTMLElement>("input[type=search]")
      )?.focus(),
    );
  }
  function action(targets: Computer[], kind: Action) {
    const retry = kind === "retry";
    const first = targets[0];
    if (!first) return null;
    if (targets.length > 1)
      return (
        <Button key={kind} disabled={busy} onClick={() => setReview({ targets, kind })}>
          {t(retry ? "reviewRetries" : "review", { count: targets.length })}
        </Button>
      );
    const device = first.device;
    const key = JSON.stringify([
      kind,
      first.id,
      first.name,
      first.version,
      device?.group,
      device?.linked_at,
      device?.since,
      device?.update?.latest,
    ]);
    return (
      <Button key={key} disabled={busy} onClick={() => ask(targets)}>
        {single ? t(retry ? "retry" : "update") : t(retry ? "again" : "one", { name: first.shown })}
      </Button>
    );
  }
  return (
    <>
      {action(ready, "ready")}
      {action(failed, "retry")}
      {!single && (
        <UpdateReview
          review={review}
          eligible={review?.kind === "retry" ? failed : ready}
          busy={busy}
          close={() => setReview(undefined)}
          ask={ask}
        />
      )}
      {reported.length > 0 && (
        <div class="devices-actions" style={{ flexBasis: "100%" }}>
          <div ref={feedback} role="status" tabIndex={-1} class="devices-muted">
            {batch && <strong>{t("receipt")}</strong>}
            {reported.map((c) => {
              const result = (batch ? receipt : results).get(c.id);
              if (!result) return null;
              return (
                <div key={c.id} class={result.outcome === "unsent" ? "device-failed" : undefined}>
                  {t(result.outcome, { name: names ? (names.get(c.id) ?? privacy.id(c.name)) : c.shown })}
                </div>
              );
            })}
          </div>
          {uncertain.length > 0 && (
            <Button size="small" disabled={busy} onClick={() => ask(uncertain, true)}>
              {t("check")}
            </Button>
          )}
          {(batch || !uncertain.length) && (
            <Button size="small" variant="ghost" disabled={busy} onClick={dismiss}>
              {t("dismiss")}
            </Button>
          )}
        </div>
      )}
    </>
  );
}

export function UpdateOne({ computer, reload }: { computer: Computer; reload: () => void }) {
  const rows = useContext(Requests)?.rows;
  if (rows && !rows.some((c) => c.id === computer.id)) return null;
  const state = updateState(computer);
  if (!state) return null;
  const latest = computer.device?.update?.latest;
  const version = computer.version;
  return (
    <div class="device-update-one">
      {version && (
        <strong>
          {latest && needsUpdate(computer)
            ? t("available", { version, latest })
            : t("installed", { version })}
        </strong>
      )}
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
  const requests = useContext(Requests);
  if (!count && !requests?.receipt.size) return null;
  return (
    <div class="device-updates">
      {count > 0 && (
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
      )}
      <UpdateActions computers={computers} reload={reload} />
    </div>
  );
}
