import type { ComponentChildren } from "preact";
import { useLayoutEffect, useRef, useState } from "preact/hooks";
import type { Device, DeviceLimited, DeviceRemoved, LentKey } from "../api/devices";
import { Button, LinkButton } from "../base";
import type { Reply } from "../host";
import { Icon } from "../icons";
import { accountHref, ProviderMark, providerColour, providerName } from "../parts";
import { usePrivacy } from "../privacy";
import { stateText } from "../states";
import { rich, strings } from "../strings";
import { clockText, parseTime } from "../time";
import { ConfirmButton, Facts, Notice, Time, useCoreEvents, useKit, useLoad } from "../ui";
import { requestsHref } from "./activity";
import { CommandLine } from "./commandLine";
import {
  type Computer,
  type Flow,
  failures,
  flowsOf,
  isOwnRow,
  joinedTo,
  type Network,
  type ProviderNode,
  providerPick,
  toolsOf,
} from "./computers";
import { Panel, Section } from "./detailPane";
import { AccountChoice, AccountName, accessChoices } from "./deviceAccess";
import { DeviceHealth } from "./deviceHealth";
import { MissingProviders } from "./deviceProviders";
import { type LentRow, recipientSummary } from "./devices.helpers";
import { ComputerTags, providerAccounts, StateLine } from "./devicesMap";
import { UpdateOne } from "./deviceUpdates";
import { count, Hours } from "./hourly";
import { runningFor, slug, useSeconds } from "./requestsRunning";
import { ToolMark } from "./toolMark";

const t = strings("devicePanel", {
  providers: "Providers",
  access: "Account access",
  running: "{count} running",
  online: "Online",
  onlineSince: "Online, connected {time}",
  rename: "Rename",
  renameOf: "Rename {name}",
  name: "Name",
  nameTaken: "Another computer already has that name.",
  save: "Save",
  cancel: "Cancel",
  now: "Running now",
  nothing: "Nothing is running",
  someModel: "choosing a model",
  someRequest: "A request",
  sibling: "Only your home can change this computer, or say which accounts it uses.",
  unknown: "Showing the last known details. Connection status and activity will update when pluxy replies.",
  never: "Finish linking on {name}. If pluxy is already running there, check its connection.",
  reconnect: "Restore the home link",
  connect: "Check the home link",
  day: "Recent requests",
  requests: { one: "{count} request", other: "{count} requests" },
  noRequests: "No recent requests reported.",
  hours: "Requests in each hour, from {from} to now. The most in one hour was {most}.",
  unknownStart: "Unknown start",
  hoursNow: "now",
  otherKey: "Another key",
  failed: "{count} failed",
  seeFailed: "See failed requests",
  seeRequests: "See its requests",
  seeUsage: "See its usage",
  usageFor: "Usage for {account}",
  keysLeft: "{name} had keys that keep working there until you replace them where they were made:",
  about: "About",
  toolKeys: "Tool keys from home · {keys}",
  noKeys: "No tool keys from home.",
  selected: "Accounts from home",
  total: "{count} of {total} selected",
  saveAccess: "Save access",
  saved: "Saved at home",
  previous: "Review previous selection",
  all: "Includes every account this home shares, now and in the future.",
  chosen: "New accounts stay off until you select them.",
  include: "New accounts will be included automatically.",
  exclude: "New accounts will stay off until you select them.",
  group: "In the {group} group.",
  leaving: "This computer leaves {group} when you save.",
  later: "Changes take effect when it reconnects.",
  first: "Changes take effect when it connects.",
  stale: "Account access changed. Cancel to see the latest selection.",
  retry: "Try again",
  failedSave: "Couldn’t save account access.",
  disconnected: "Couldn’t confirm the save. Check your connection and try again.",
  system: "System",
  version: "pluxy",
  versionOld: "{version}, older than your home's {home}",
  address: "Address",
  linked: "Linked",
  joined: "Joined with",
  joinedCode: "Join code {id}",
  joinedWords: "The words {match}",
  offline:
    "Wake {name} and make sure pluxy is running. If it stays offline, run this command there to find out why.",
  delayed: "Existing sign-ins may work until they expire. Usage can catch up when the link returns.",
  noAccounts: "No accounts selected. Tick some above, or choose All accounts.",
  removeAll: "This computer will get no accounts from home.",
  old: "This computer runs an older pluxy than your home. Update pluxy on it to get the same fixes there.",
  unlink: "Unlink",
  unlinkQuestion: "Unlink {name}? If offline, it may keep using shared accounts until it contacts this home.",
  homeAbout:
    "This pluxy keeps the sign-ins and lends them to your other computers. They send their requests straight to the providers, so they do not wait for this one.",
  homeOff: "While this home is offline, existing sign-ins may work until they expire.",
  alone: "Your tools on this computer send their requests through this pluxy.",
  openAccounts: "Open Accounts",
  byComputer: "Requests by computer",
  viewSharing: "View sharing",
  viewFor: "View sharing for {name}",
  fromTo: "{total} from {computer} to {provider}",
  failedRequests: { one: "{count} failed request", other: "{count} failed requests" },
  yours: "Accounts",
  noOwn: "No account here uses it now.",
  fromHome: "from your home",
  notLent: "Stays here",
  notLentWhy: "Stays here: {why}",
  heldBack:
    "Its pluxy is too old to follow limits on accounts and keys, so it doesn't get the ones that have any. Update pluxy there.",
  heldAccounts: { one: "Held back: 1 account.", other: "Held back: {count} accounts." },
  heldKeys: { one: "Held back: 1 key.", other: "Held back: {count} keys." },
});

function useAct(reload: () => void) {
  const { unauthorized } = useKit();
  const [error, setError] = useState<string>();
  const [status, setStatus] = useState(0);
  const [busy, setBusy] = useState(false);
  const act = async <T,>(call: () => Promise<Reply<T>>): Promise<T | undefined> => {
    setError(undefined);
    setBusy(true);
    const r = await call();
    setBusy(false);
    if (r.status === 401) {
      unauthorized();
      return undefined;
    }
    const ok = r.status >= 200 && r.status < 300;
    setStatus(r.status);
    if (!ok) setError(r.error?.message ?? `HTTP ${r.status}`);
    reload();
    return ok ? r.body : undefined;
  };
  return { error, status, busy, act, clear: () => setError(undefined) };
}

function NameHead(props: { computer: Computer; reload: () => void }) {
  const { api } = useKit();
  const c = props.computer;
  const { error, status, busy, act, clear } = useAct(props.reload);
  const [typed, setTyped] = useState<string>();
  const field = useRef<HTMLInputElement>(null);
  const pencil = useRef<HTMLButtonElement>(null);
  const was = useRef(false);
  const editing = typed !== undefined;
  useLayoutEffect(() => {
    if (editing) field.current?.select();
    else if (was.current) pencil.current?.focus();
    was.current = editing;
  }, [editing]);
  const stop = () => {
    clear();
    setTyped(undefined);
  };
  const save = async (e: Event) => {
    e.preventDefault();
    const name = (typed ?? "").trim();
    if (!name || name === c.name) return stop();
    if (await act(() => api.renameDevice(c.id, name))) stop();
  };
  if (c.state === "unknown")
    return (
      <h2>
        <span>{c.shown}</span>
      </h2>
    );
  if (editing)
    return (
      <form class="dpane-rename" onSubmit={save}>
        <input
          ref={field}
          type="text"
          data-slot="input"
          aria-label={t("name")}
          maxLength={64}
          value={typed}
          onInput={(e) => setTyped(e.currentTarget.value)}
          onKeyDown={(e) => {
            if (e.key !== "Escape") return;
            e.preventDefault();
            stop();
          }}
        />
        <Button type="submit" size="small" variant="primary" busy={busy}>
          {t("save")}
        </Button>
        <Button size="small" onClick={stop}>
          {t("cancel")}
        </Button>
        {error && <Notice tone="danger">{status === 409 ? t("nameTaken") : error}</Notice>}
      </form>
    );
  return (
    <h2>
      <span>{c.shown}</span>
      {c.device && (
        <Button
          variant="ghost"
          size="small"
          icon="pencil"
          label={t("renameOf", { name: c.shown })}
          buttonRef={pencil}
          onClick={() => setTyped(c.name)}
        />
      )}
    </h2>
  );
}

export function Running(props: { computer: Pick<Computer, "traffic">; told: boolean }) {
  const now = useSeconds();
  const p = usePrivacy();
  const running = props.computer.traffic?.running ?? [];
  if (running.length === 0) return <p class="dpane-quiet">{t("nothing")}</p>;
  return (
    <ul class="dpane-list">
      {running.map((r) => (
        <li key={r.id}>
          {r.label && !p.on ? (
            <span class="dnet-tool" title={r.label}>
              <ToolMark id={slug(r.label)} name={r.label} />
            </span>
          ) : (
            <span class="dnet-tool">
              <Icon name="key" size={12} />
            </span>
          )}
          <span class="dpane-main mono">
            {r.model
              ? p.text(r.model)
              : props.told
                ? r.label
                  ? p.text(r.label)
                  : t("someRequest")
                : t("someModel")}
          </span>
          {r.provider && <ProviderMark extension={r.provider} size="small" named />}
          <span class="dpane-end">{runningFor(Date.parse(r.started_at), now)}</span>
        </li>
      ))}
    </ul>
  );
}

export function Day(props: { computer: Computer; filter?: string }) {
  const p = usePrivacy();
  const traffic = props.computer.traffic;
  if (!traffic) return null;
  const tools = toolsOf(props.computer).filter((tool) => tool.requests > 0);
  const top = Math.max(1, ...traffic.hourly);
  const since = props.computer.trafficSince;
  const start = parseTime(since);
  const from = start ? clockText(start, Date.now()) : t("unknownStart");
  return (
    <Section
      title={t("day")}
      end={<span class="dpane-total">{t("requests", { count: traffic.requests })}</span>}
    >
      {traffic.requests === 0 ? (
        <p class="dpane-quiet">{t("noRequests")}</p>
      ) : (
        <>
          <div class="dpane-hours" role="img" aria-label={t("hours", { from, most: top })}>
            <Hours hourly={traffic.hourly} top={top} />
            <span class="dpane-axis" aria-hidden="true">
              <span>{from}</span>
              <span>{t("hoursNow")}</span>
            </span>
          </div>
          <ul class="dpane-list">
            {tools.map((tool) => (
              <li key={tool.label}>
                <span class="dnet-tool">
                  {tool.label && !p.on ? (
                    <ToolMark id={slug(tool.label)} name={tool.label} />
                  ) : (
                    <Icon name="key" size={12} />
                  )}
                </span>
                <span class="dpane-main">{tool.label ? p.id(tool.label) : t("otherKey")}</span>
                <span class="dpane-marks">
                  {tool.providers.map((id) => (
                    <ProviderMark key={id} extension={id} size="small" named />
                  ))}
                </span>
                <span class="dpane-end">
                  {tool.failed > 0 && (
                    <span class="device-failed">{t("failed", { count: tool.failed })} / </span>
                  )}
                  {count(tool.requests)}
                </span>
              </li>
            ))}
          </ul>
        </>
      )}
      {props.filter && (
        <p class="dpane-links">
          <a href={`#/requests?device=${encodeURIComponent(props.filter)}`}>
            {t("seeRequests")}
            <Icon name="arrowUpRight" size={13} />
          </a>
          <a href={`#/usage?device=${encodeURIComponent(props.filter)}`}>
            {t("seeUsage")}
            <Icon name="arrowUpRight" size={13} />
          </a>
        </p>
      )}
    </Section>
  );
}

export function KeysLeft(props: { name: string; keys: readonly LentKey[] }) {
  const p = usePrivacy();
  return (
    <div class="notice" data-tone="warn" role="status">
      <p>{t("keysLeft", { name: props.name })}</p>
      <ul class="devices-keys">
        {props.keys.map((k) => (
          <li key={k.id}>
            <a href={accountHref(k.id)}>{p.id(k.name || k.id)}</a>
          </li>
        ))}
      </ul>
    </div>
  );
}

function Access(props: {
  unavailable: boolean;
  device: Device;
  name: string;
  rows: readonly LentRow[];
  reload: () => void;
}) {
  const { api } = useKit();
  const { device } = props;
  const privacy = usePrivacy();
  const { error, status, busy, act, clear } = useAct(props.reload);
  const [saved, setSaved] = useState<{
    source: Device;
    before: Device;
    result: DeviceLimited;
    base: string;
  }>();
  const [draft, setDraft] = useState<{ base: string; before: Device; accounts: string[] | null }>();
  const d = saved?.source === device ? saved.result.device : device;
  const offered = props.rows
    .filter((r) => r.lent)
    .map((r) => r.id)
    .sort();
  const selection = (device: Device) =>
    JSON.stringify([device.access_revision, device.group, device.limited_to, offered]);
  const base = selection(d);
  const stale = !!draft && !busy && (draft.base !== base || (!!error && status === 409));
  const before = draft?.before ?? d;
  const current = before.limited_to;
  const limit = draft ? (draft.accounts ?? undefined) : current;
  const choices = accessChoices(props.rows, [...(current ?? []), ...(limit ?? [])], privacy);
  const rowCount = choices.rows.length;
  const locked = props.unavailable || stale || choices.ambiguous;
  const total = useRef<HTMLSpanElement>(null);
  const focusChoice = useRef(false);
  const cancel = useRef<HTMLButtonElement>(null);
  useLayoutEffect(() => {
    const focused = document.activeElement;
    if (stale && (focused === document.body || total.current?.closest("section")?.contains(focused)))
      cancel.current?.focus();
  }, [stale]);
  useLayoutEffect(() => {
    if (!focusChoice.current) return;
    focusChoice.current = false;
    total.current
      ?.closest("section")
      ?.querySelector<HTMLInputElement>('input[type="radio"]:checked')
      ?.focus();
  });

  const change = (accounts: string[] | null) => {
    clear();
    const same = accounts
      ? current?.length === accounts.length && accounts.every((id) => current.includes(id))
      : !current;
    setDraft(same ? undefined : { base, before, accounts });
  };
  const save = async () => {
    if (!draft || locked || busy) return;
    const result = await act(() => api.limitDevice(before.id, draft.accounts, before.access_revision));
    if (result) {
      focusChoice.current = true;
      setSaved({ source: device, before, result, base: selection(result.device) });
      setDraft(undefined);
    }
  };
  const keys = saved?.result.keys;
  return (
    <Section
      title={t("selected")}
      end={
        <span ref={total} class="dpane-quiet" role="status">
          {t("total", { count: limit?.length ?? rowCount, total: rowCount })}
        </span>
      }
    >
      <AccountChoice
        {...choices}
        about={{ all: t(current ? "include" : "all"), chosen: t(current ? "chosen" : "exclude") }}
        limit={limit}
        device={before}
        start={current}
        busy={busy || locked}
        onChange={change}
      />
      {limit?.length === 0 && <Notice tone="warn">{t(draft ? "removeAll" : "noAccounts")}</Notice>}
      {before.group && !stale && (
        <p class="dpane-quiet link-request-title">
          {t(draft ? "leaving" : "group", { group: privacy.id(before.group) })}
        </p>
      )}
      {!props.unavailable && !device.online && (
        <p class="dpane-quiet">{t(device.last_seen ? "later" : "first")}</p>
      )}
      {stale ? (
        <Notice tone="warn">{t("stale")}</Notice>
      ) : (
        error && (
          <Notice tone="danger">
            {status === 0 ? t("disconnected") : privacy.on ? t("failedSave") : error}
          </Notice>
        )
      )}
      {draft ? (
        <div class="devices-actions">
          <Button variant="primary" size="small" busy={busy} disabled={locked} onClick={save}>
            {t(error && !stale ? "retry" : "saveAccess")}
          </Button>
          <Button
            buttonRef={cancel}
            size="small"
            disabled={busy}
            onClick={() => {
              clear();
              focusChoice.current = true;
              setDraft(undefined);
            }}
          >
            {t("cancel")}
          </Button>
        </div>
      ) : (
        saved?.base === base && (
          <div class="devices-actions dpane-quiet">
            <span role="status">{t("saved")}</span>
            {!saved.before.group && (
              <Button
                size="small"
                onClick={() => {
                  focusChoice.current = true;
                  change(saved.before.limited_to ?? null);
                }}
              >
                {t("previous")}
              </Button>
            )}
          </div>
        )
      )}
      {!!keys?.length && <KeysLeft name={props.name} keys={keys} />}
      {d.client_key_ids && (
        <p class="dpane-quiet">
          {d.client_key_ids.length
            ? t("toolKeys", { keys: d.client_key_ids.map((id) => privacy.id(id)).join(", ") })
            : t("noKeys")}
        </p>
      )}
    </Section>
  );
}

function Trouble(props: { computer: Computer; reload: () => void }) {
  const c = props.computer;
  const held = c.device?.held_back;
  return (
    <>
      {c.state !== "online" && (
        <div class="notice" data-tone="muted" role="status">
          <strong>{t(c.state === "never" ? "connect" : "reconnect")}</strong>
          <p>{t(c.state === "never" ? "never" : "offline", { name: c.shown })}</p>
          <CommandLine command="pluxy link status" />
          {c.state === "offline" && <p class="dpane-quiet">{t("delayed")}</p>}
        </div>
      )}
      <MissingProviders
        name={c.shown}
        problem={c.problem}
        online={c.state === "online"}
        device={c.device?.id}
        reload={props.reload}
      />
      {c.outdated && !c.device && <Notice tone="muted">{t("old")}</Notice>}
      {held && (
        <Notice tone="warn">
          {[
            t("heldBack"),
            held.accounts ? t("heldAccounts", { count: held.accounts }) : "",
            held.keys ? t("heldKeys", { count: held.keys }) : "",
          ]
            .filter(Boolean)
            .join(" ")}
        </Notice>
      )}
    </>
  );
}

export function StatusLine(props: { computer: Computer }) {
  const c = props.computer;
  return (
    <p class="dpane-state" data-state={c.state}>
      <span class="dnet-state" aria-hidden="true" />
      {c.state === "online" && c.since ? (
        <span>{rich(t("onlineSince"), { time: <Time value={c.since} /> })}</span>
      ) : (
        <span>
          <StateLine computer={c} />
        </span>
      )}
      <ComputerTags computer={c} />
    </p>
  );
}

export function ComputerPanel(props: {
  sharing?: LentRow;
  back: string;
  computer: Computer;
  network: Network;
  rows: readonly LentRow[];
  homeVersion?: string;
  hereFilter?: string;
  pick: (id: string) => void;
  reload: () => void;
  removed: (r: DeviceRemoved) => void;
  close: () => void;
  children?: ComponentChildren;
}) {
  const { api } = useKit();
  const p = usePrivacy();
  const c = props.computer;
  const d = c.device;
  const linked = props.network.computers.length > 1;
  const sibling = !c.here && !d;
  const unavailable = c.state === "unknown";
  const { error, act } = useAct(props.reload);
  const unlink = async () => {
    const gone = await act(() => api.removeDevice(c.id));
    if (gone) props.removed(gone);
  };
  const filter = c.here ? props.hereFilter : d?.id;
  const failed = failures(c);
  const urgent = !!c.routing?.issue || c.problem?.kind === "health";
  const health = !unavailable && d?.status && (
    <DeviceHealth
      key={d.id}
      name={c.shown}
      device={d}
      status={d.status}
      routing={c.routing}
      rows={props.rows}
      failed={failed > 0}
      reload={props.reload}
    />
  );
  const access = d && (
    <Access
      key="access"
      unavailable={unavailable}
      device={d}
      name={c.shown}
      rows={props.rows}
      reload={props.reload}
    />
  );
  const facts: [string, ComponentChildren][] = [];
  if (c.os) facts.push([t("system"), c.os]);
  if (c.version)
    facts.push([
      t("version"),
      c.outdated && props.homeVersion
        ? t("versionOld", { version: c.version, home: props.homeVersion })
        : c.version,
    ]);
  if (d?.address) facts.push([t("address"), p.text(d.address, [d.name])]);
  if (d) facts.push([t("linked"), <Time value={d.linked_at} />]);
  if (d && (d.code || !p.on)) {
    facts.push([
      t("joined"),
      d.code ? t("joinedCode", { id: d.code }) : t("joinedWords", { match: d.match }),
    ]);
  }
  return (
    <Panel
      back={props.back}
      name={c.shown}
      close={props.close}
      head={
        <>
          <NameHead computer={c} reload={props.reload} />
          <StatusLine computer={c} />
          {props.sharing && (
            <p class="dpane-links">
              <a href={`#/usage?${new URLSearchParams({ account: props.sharing.id, device: c.id })}`}>
                {t("usageFor", { account: p.id(props.sharing.name) })} <Icon name="arrowUpRight" size={13} />
              </a>
            </p>
          )}
        </>
      }
    >
      {sibling || unavailable ? (
        <p class="dpane-quiet">{t(c.state === "unknown" ? "unknown" : "sibling")}</p>
      ) : (
        <Trouble computer={c} reload={props.reload} />
      )}
      {!unavailable && d && <UpdateOne computer={c} reload={props.reload} />}
      {filter && failed > 0 && (
        <div class="device-failures">
          <strong class="device-failed">{t("failedRequests", { count: failed })}</strong>
          <LinkButton
            size="small"
            icon="arrowUpRight"
            href={requestsHref({ device: filter, failed: true, since: c.trafficSince })}
          >
            {t("seeFailed")}
          </LinkButton>
        </div>
      )}
      {urgent && health}
      {access}
      {props.children}
      {c.here && !linked && <p class="dpane-quiet">{t("alone")}</p>}
      {c.here && c.isHome && linked && (
        <>
          <p class="dpane-quiet">{t("homeAbout")}</p>
          <p class="dpane-quiet">{t("homeOff")}</p>
        </>
      )}
      {c.traffic && c.state === "online" && (
        <Section title={t("now")}>
          <Running computer={c} told={sibling} />
        </Section>
      )}
      <ComputerProviders
        computer={c}
        network={props.network}
        pick={props.pick}
        hereFilter={props.hereFilter}
      />
      <Day computer={c} filter={filter} />
      {!urgent && health}
      {facts.length > 0 && (
        <Section title={t("about")}>
          <Facts rows={facts} />
        </Section>
      )}
      {error && <Notice tone="danger">{p.text(error, [c.name])}</Notice>}
      {!unavailable && d && (
        <footer class="dpane-foot">
          <ConfirmButton question={t("unlinkQuestion", { name: c.shown })} onConfirm={unlink}>
            {t("unlink")}
          </ConfirmButton>
        </footer>
      )}
    </Panel>
  );
}

function useTotals(hereFilter?: string) {
  const { api } = useKit();
  const settings = useLoad("settings", api.coreSettings);
  useCoreEvents(["config.changed"], settings.reload);
  const total = (c: Computer, flow: Flow, failed: boolean) => {
    const since = c.trafficSince;
    const device = c.here ? hereFilter : c.device?.id;
    const label = failed ? t("failed", { count: flow.failed }) : t("requests", { count: flow.requests });
    const className = failed ? "device-failed" : undefined;
    if (!device || !since || !flow.requests || settings.phase !== "ready" || !settings.data?.usage.enabled)
      return <span class={className}>{label}</span>;
    return (
      <a
        class={className}
        href={requestsHref({ provider: flow.provider, device, since, failed })}
        aria-label={t("fromTo", {
          total: failed ? t("failedRequests", { count: flow.failed }) : label,
          computer: c.shown,
          provider: providerName(flow.provider),
        })}
      >
        {label}
        <Icon name="arrowUpRight" size={13} />
      </a>
    );
  };
  return (c: Computer, flow: Flow) => (
    <span class="dpane-links">
      {flow.running.length > 0 && (
        <span class="dnet-running">{t("running", { count: flow.running.length })}</span>
      )}
      {flow.requests > 0 && total(c, flow, false)}
      {flow.failed > 0 && total(c, flow, true)}
    </span>
  );
}

function ComputerProviders(props: {
  computer: Computer;
  network: Network;
  hereFilter?: string;
  pick: (id: string) => void;
}) {
  const c = props.computer;
  const totals = useTotals(props.hereFilter);
  const flows = flowsOf(c).sort((a, b) => b.failed - a.failed || b.requests - a.requests);
  const access = joinedTo(c, props.network.providers).filter((id) => !flows.some((f) => f.provider === id));
  const providers = [
    ...flows.map((flow) => ({ id: flow.provider, flow })),
    ...access.map((id) => ({ id, flow: undefined })),
  ];
  if (!providers.length) return null;
  return (
    <Section title={t("providers")}>
      <ul class="dpane-list device-routes">
        {providers.map(({ id, flow }) => (
          <li key={id} class="dpane-flow">
            <button type="button" class="dpane-user" onClick={() => props.pick(providerPick(id))}>
              <ProviderMark extension={id} size="small" />
              <span class="dpane-main">{providerName(id)}</span>
              <Icon name="chevron" size={13} />
            </button>
            {flow ? totals(c, flow) : <span class="dpane-quiet">{t("access")}</span>}
          </li>
        ))}
      </ul>
    </Section>
  );
}

export function ProviderPanel(props: {
  back: string;
  node: ProviderNode;
  onSharing: (id: string) => void;
  hereFilter: string;
  network: Network;
  pick: (id: string) => void;
  close: () => void;
}) {
  const { node, network } = props;
  const totals = useTotals(props.hereFilter);
  const privacy = usePrivacy();
  const devices = network.computers.flatMap((c) => c.device ?? []);
  const accounts = [...node.accounts, ...node.disabled];
  const sharing = (row: LentRow) => {
    if (row.account?.disabled) return stateText("disabled", "account");
    if (!isOwnRow(row)) return t("fromHome");
    if (!devices.length) return null;
    if (row.lent) return recipientSummary(devices, row.id);
    return row.why && !privacy.on ? t("notLentWhy", { why: row.why }) : t("notLent");
  };
  const users = network.computers
    .flatMap((c) => {
      const flow = flowsOf(c).find((f) => f.provider === node.id);
      return flow ? [{ c, flow }] : [];
    })
    .sort((a, b) => b.flow.requests - a.flow.requests);
  const most = Math.max(1, ...users.map((u) => u.flow.requests));
  return (
    <Panel
      back={props.back}
      name={providerName(node.id)}
      close={props.close}
      head={
        <>
          <h2>
            <ProviderMark extension={node.id} />
            <span>{providerName(node.id)}</span>
          </h2>
          <p class="dpane-state">{providerAccounts(node)}</p>
        </>
      }
    >
      <Section title={t("byComputer")} end={<span class="dpane-total">{t("day")}</span>}>
        {users.length === 0 ? (
          <p class="dpane-quiet">{t("noRequests")}</p>
        ) : (
          <ul class="dpane-list" style={{ "--dnet-provider": providerColour(node.id) }}>
            {users.map(({ c, flow }) => (
              <li key={c.id} class="dpane-flow">
                <button type="button" class="dpane-user" onClick={() => props.pick(c.id)}>
                  <span class="dpane-main">{c.shown}</span>
                  <Icon name="chevron" size={13} />
                </button>
                {totals(c, flow)}
                <span class="dpane-bar" aria-hidden="true">
                  <span style={{ width: `${(flow.requests / most) * 100}%` }} />
                </span>
              </li>
            ))}
          </ul>
        )}
      </Section>
      <Section title={t("yours")}>
        {accounts.length === 0 ? (
          <p class="dpane-quiet">{t("noOwn")}</p>
        ) : (
          <ul class="dpane-list">
            {accounts.map((row) => (
              <li key={row.id} class="dpane-account">
                <a class="dpane-main" href={accountHref(row.id)}>
                  <AccountName row={row} />
                </a>
                <span class="dpane-why">{sharing(row)}</span>
                {devices.length > 0 && row.account?.source === "login" && (
                  <Button
                    size="small"
                    variant="ghost"
                    label={t("viewFor", { name: privacy.id(row.name) })}
                    icon="share"
                    onClick={() => props.onSharing(row.id)}
                  >
                    {t("viewSharing")}
                  </Button>
                )}
              </li>
            ))}
          </ul>
        )}
      </Section>
      <p class="dpane-links">
        <a href="#/accounts">
          {t("openAccounts")}
          <Icon name="arrowUpRight" size={13} />
        </a>
      </p>
    </Panel>
  );
}
