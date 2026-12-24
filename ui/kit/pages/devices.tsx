import type { ComponentChildren } from "preact";
import { useEffect, useState } from "preact/hooks";
import type { Account } from "../api/accounts";
import {
  DEVICES_CHANGED,
  type Device,
  type DeviceRemoved,
  type DeviceStatus,
  type DevicesReply,
  type HomeAddress,
  LINK_CHANGED,
  type LinkRequest,
  type LinkStatus,
  type NetworkNote,
  type NoAddressWhy,
} from "../api/devices";
import { Button, Empty, SegmentedControl, StateChip } from "../base";
import { forgetLinkForm, linkFormAsked } from "../homeLink";
import type { Reply } from "../host";
import { Icon } from "../icons";
import { accountHref, ProviderMark, providerName, SettingRow, StatePane } from "../parts";
import { accountIdentities, usePrivacy } from "../privacy";
import { usePageRefresh } from "../refresh";
import type { PageDef } from "../shell";
import { rich, strings } from "../strings";
import { clockText } from "../time";
import {
  ConfirmButton,
  Notice,
  PageHead,
  Time,
  useCoreEvents,
  useKit,
  useLoad,
  usePoll,
  usePref,
} from "../ui";
import { CopyButton } from "./copyButton";
import { DeviceView, EndedNotice, LinkToHome, MakeHomeRow, NotToldNotice } from "./deviceLink";
import {
  coreMap,
  DEVICES_LOOKS,
  type DevicesLook,
  type DevicesMode,
  devicesMode,
  isDevicesLook,
  type LentRow,
  type LinkAddress,
  lentRows,
  linkAddress,
  linkCommand,
  type MapPick,
  osName,
  sortedDevices,
} from "./devices.helpers";
import { DevicesMap } from "./devicesMap";
import { SettingGroup, SettingsColumn } from "./settingGroup";

const t = strings("devices", {
  title: "Devices",
  standalone: "Not linked",
  thisComputer: "This computer",
  intro: "Your home keeps the sign-ins. Each device sends requests directly to providers.",
  loading: "Reading devices…",
  failed: "Could not read this pluxy's devices",
  tryAgain: "Try again",
  choose: "Link computers",
  becomeHome: "Let your other computers link to this pluxy",
  becomeHomeAbout: "Keep sign-ins here and approve each device that asks to use them.",
  becomeDevice: "Link this pluxy to your home",
  becomeDeviceAbout: "Use accounts from another computer and sign in only there.",
  letLink: "Let a device link",
  linking: "Linking",
  letLinkAbout: "Accept requests for 10 minutes. You approve each device here.",
  taking: "Taking link requests",
  closes: "Closes {time}",
  stop: "Stop",
  onDevice: "On the device, run:",
  copyCommand: "Copy the command",
  addressChoice: "Address of this computer",
  tailnet: "Tailnet",
  homeNetwork: "Home network",
  otherNetwork: "Other",
  local: "This pluxy only listens on this computer. Other computers cannot link directly.",
  localHow: "Turn on {network}, or share it on your tailnet from {sharing}. Then come back here.",
  needsHttps:
    "This computer's addresses are not on a home network or a tailnet, and a device links to those only over https.",
  needsHttpsHow: "Turn on Use HTTPS in {network}, then come back here.",
  needsHttpsNoNetwork:
    "This computer's addresses are not on a home network, so a device links to them over plain http only through a network that encrypts them.",
  noteFix: "To fix: {fix}.",
  noAddress: "This computer has no network address a device could reach this pluxy at.",
  noAddressHow: "Connect it to a network, or check {network}.",
  network: "Network settings",
  openToOthers: "Open to other computers",
  remoteAccess: "Remote access",
  waiting: "Waiting for you",
  waitingAbout: "Check that your device shows the same three words before you approve it.",
  request: "Link request from {name}",
  from: "from {address}",
  expires: "Expires {time}",
  replaces: "Approving it unlinks {name}, which linked from the same pluxy before.",
  approve: "Approve",
  decline: "Decline",
  devices: "Devices",
  noDevices: "No device is linked yet",
  nextDevice: "Approve a request here to add your first device.",
  reconnect: "Check that pluxy is running on {name} and can reach this home.",
  hourly: {
    one: "Requests per hour over the last 24 hours. Peak of {count} request at {time}.",
    other: "Requests per hour over the last 24 hours. Peak of {count} requests at {time}.",
  },
  hourRequests: { one: "{time} · {count} request", other: "{time} · {count} requests" },
  counts: "How requests are counted",
  online: "Online",
  offline: "Offline",
  connected: "Connected {time}",
  lastSeen: "Last seen {time}",
  neverSeen: "Not connected yet",
  lastHour: { one: "{value} request in the last hour", other: "{value} requests in the last hour" },
  today: { one: "{value} request today", other: "{value} requests today" },
  countPrecision:
    "Today starts at midnight on your home computer. Older records are grouped by hour, so a count may include earlier requests.",
  viewUsage: "View usage",
  viewUsageFor: "View usage for {name}",
  pluxyVersion: "pluxy {version}",
  missing: "Missing on this device: {providers}. Its accounts for them cannot be used there yet.",
  missingSeen: "Missing as last reported {time}: {providers}. Its accounts for them could not be used there.",
  providerHelp: "How to add missing providers",
  missingHow:
    "The device installs a provider by itself when it comes with pluxy or from a verified registry. For any other, run {command} on {name}.",
  remove: "Remove",
  removeQuestion: "Unlink {name}? It stops using this pluxy's accounts at once.",
  removed: "{name} is unlinked.",
  replaceKeys:
    "{name} was lent keys that keep working after it is gone. Replace them where they were made, so only you hold them:",
  dismiss: "Dismiss",
  report: "Reported {time}: {accounts} and {packages}",
  reportAccounts: { one: "{count} account", other: "{count} accounts" },
  reportPackages: { one: "{count} package", other: "{count} packages" },
  reportAccountsTitle: "Accounts on this device",
  reportPackagesTitle: "Packages on this device",
  fromHome: "lent by this pluxy",
  fromDevice: "its own",
  turnedOff: "turned off",
  reportMore: "and {count} more",
  accounts: "Accounts your devices use",
  accountsAbout: "Every account here that is turned on and that its provider lets pluxy lend.",
  noAccounts: "This pluxy has no accounts to lend yet. Add one in {accounts}.",
  accountsPlace: "Accounts",
  lent: "Lent",
  notLent: "Not lent",
  showAs: "Show devices as",
  viewGraph: "Map",
  viewTimeline: "Timeline",
  viewCards: "Cards",
  viewList: "List",
});

const POLL_MS = 5000;
const COUNT_REFRESH_MS = 60_000;

const DEVICE_EVENTS = [DEVICES_CHANGED, LINK_CHANGED];

interface DevicesView {
  devices: DevicesReply;
  link: LinkStatus;
}

function useDevices() {
  const { api } = useKit();
  const state = useLoad("devices", async (): Promise<Reply<DevicesView>> => {
    const [devices, link] = await Promise.all([api.devices(), api.linkStatus()]);
    if (!devices.body || devices.status >= 300) return { ...devices, body: undefined };
    if (!link.body || link.status >= 300) return { ...link, body: undefined };
    return { status: 200, body: { devices: devices.body, link: link.body } };
  });
  const followed = useCoreEvents(DEVICE_EVENTS, () => state.reload());
  const canExpire = state.data?.devices.devices.some(
    ({ requests }) => requests && (requests.last_hour > 0 || requests.today > 0),
  );
  usePoll(state.reload, followed ? COUNT_REFRESH_MS : POLL_MS, !state.loading && (!followed || !!canExpire));
  return state;
}

export function DevicesPage() {
  usePageRefresh();
  const { toasts } = useKit();
  const state = useDevices();
  const [removed, setRemoved] = useState<DeviceRemoved>();
  const [notTold, setNotTold] = useState<string>();
  const view = state.data;
  const onRemoved = (r: DeviceRemoved) => {
    if (r.keys && r.keys.length > 0) return setRemoved(r);
    setRemoved(undefined);
    toasts?.show({ kind: "note", tone: "good", title: t("removed", { name: r.device.name }) });
  };
  return (
    <>
      <PageHead title={t("title")} />
      <SettingsColumn class="devices">
        {removed && <RemovedNotice removed={removed} dismiss={() => setRemoved(undefined)} />}
        {notTold && (
          <NotToldNotice home={notTold} dismiss={() => setNotTold(undefined)} dismissLabel={t("dismiss")} />
        )}
        {!view ? (
          <div class="setting-group-card" data-part="setting-card">
            {state.phase === "failed" ? (
              <StatePane
                kind="failed"
                title={t("failed")}
                details={state.error}
                primary={{ label: t("tryAgain"), onClick: state.reload }}
              />
            ) : (
              <StatePane kind="loading" title={t("loading")} rows={3} />
            )}
          </div>
        ) : (
          <DevicesBody
            mode={devicesMode(view.devices, view.link)}
            devices={view.devices}
            link={view.link}
            reload={state.reload}
            removed={onRemoved}
            notTold={setNotTold}
          />
        )}
      </SettingsColumn>
    </>
  );
}

function DevicesBody(props: {
  mode: DevicesMode;
  devices: DevicesReply;
  link: LinkStatus;
  reload: () => void;
  removed: (r: DeviceRemoved) => void;
  notTold: (home: string) => void;
}) {
  switch (props.mode.kind) {
    case "standalone":
      return <Standalone link={props.link} reload={props.reload} notTold={props.notTold} />;
    case "home":
      return (
        <HomeView
          homeName={props.link.name}
          devices={props.devices}
          reload={props.reload}
          removed={props.removed}
        />
      );
    case "device":
      return <DeviceView link={props.mode.link} reload={props.reload} notTold={props.notTold} />;
    default: {
      const _exhaustive: never = props.mode;
      return _exhaustive;
    }
  }
}

function useRun(reload: () => void) {
  const { unauthorized } = useKit();
  const [error, setError] = useState<string>();
  const run = async (call: () => Promise<{ status: number; error?: { message: string } }>) => {
    setError(undefined);
    const r = await call();
    if (r.status === 401) return unauthorized();
    if (r.status >= 300 || r.status === 0) setError(r.error?.message ?? `HTTP ${r.status}`);
    reload();
  };
  return { error, run };
}

function LetLinkButton(props: { reload: () => void }) {
  const { api } = useKit();
  const { error, run } = useRun(props.reload);
  return (
    <>
      <Button variant="primary" icon="plus" onClick={() => run(() => api.openLinking())}>
        {t("letLink")}
      </Button>
      {error && <Notice tone="danger">{error}</Notice>}
    </>
  );
}

function Standalone(props: { link: LinkStatus; reload: () => void; notTold: (home: string) => void }) {
  const [formAsked] = useState(() => linkFormAsked(location.hash));
  useEffect(() => {
    if (formAsked) forgetLinkForm();
  }, [formAsked]);
  return (
    <>
      {props.link.ended && <EndedNotice ended={props.link.ended} />}
      <div class="devices-identity">
        <span class="devices-icon">
          <Icon name="computer" size={22} />
        </span>
        <div>
          <span class="devices-muted">{t("thisComputer")}</span>
          <h2>{props.link.name}</h2>
        </div>
        <StateChip tone="muted">{t("standalone")}</StateChip>
      </div>
      <SettingGroup title={t("choose")} about={t("intro")}>
        <div class="setting-piece devices-choice-head">
          <span class="devices-icon">
            <Icon name="home" size={18} />
          </span>
          <div class="devices-choice-text">
            <span class="setting-name">{t("becomeHome")}</span>
            <span class="setting-description">{t("becomeHomeAbout")}</span>
          </div>
          <LetLinkButton reload={props.reload} />
        </div>
        <LinkToHome
          startOpen={formAsked}
          name={t("becomeDevice")}
          about={t("becomeDeviceAbout")}
          link={props.link}
          reload={props.reload}
        />
      </SettingGroup>
      <MakeHomeRow reload={props.reload} notTold={props.notTold} />
    </>
  );
}

function HomeView(props: {
  homeName: string;
  devices: DevicesReply;
  reload: () => void;
  removed: (r: DeviceRemoved) => void;
}) {
  const { api } = useKit();
  const { devices, reload } = props;
  const accounts = useLoad("accounts", api.accounts).data?.accounts;
  return (
    <>
      <LinkingGroup devices={devices} reload={reload} />
      {devices.requests.length > 0 && (
        <SettingGroup title={t("waiting")} about={t("waitingAbout")}>
          {devices.requests.map((r) => (
            <RequestRow key={r.id} request={r} reload={reload} />
          ))}
        </SettingGroup>
      )}
      <DevicesGroup
        homeName={props.homeName}
        devices={devices}
        accounts={accounts}
        reload={reload}
        removed={props.removed}
      />
      {devices.devices.length > 0 && <LentGroup lent={devices.accounts} accounts={accounts} />}
    </>
  );
}

function LinkingGroup(props: { devices: DevicesReply; reload: () => void }) {
  const { api, host } = useKit();
  const { error, run } = useRun(props.reload);
  const linking = props.devices.linking;
  if (!linking.open || !linking.until) {
    return (
      <SettingGroup title={t("linking")}>
        <SettingRow name={t("letLink")} description={t("letLinkAbout")}>
          <LetLinkButton reload={props.reload} />
        </SettingRow>
      </SettingGroup>
    );
  }
  return (
    <SettingGroup title={t("linking")}>
      <div class="setting-piece devices-open">
        <div class="devices-open-head">
          <StateChip tone="good">{t("taking")}</StateChip>
          <span class="devices-muted">{rich(t("closes"), { time: <Time value={linking.until} /> })}</span>
          <span class="devices-spacer" />
          <Button onClick={() => run(() => api.closeLinking())}>{t("stop")}</Button>
        </div>
        <LinkHowTo address={linkAddress(host.address, props.devices)} />
        {error && <Notice tone="danger">{error}</Notice>}
      </div>
    </SettingGroup>
  );
}

const kindName = (kind: HomeAddress["kind"]): string =>
  kind === "tailnet" ? t("tailnet") : kind === "home" ? t("homeNetwork") : t("otherNetwork");

function CommandLine(props: { address: string }) {
  const command = linkCommand(props.address);
  return (
    <div class="devices-command-line">
      <code class="mono">{command}</code>
      <CopyButton value={command} name={t("copyCommand")} />
    </div>
  );
}

function ListedCommand(props: { addresses: readonly HomeAddress[] }) {
  const [chosen, setChosen] = useState(props.addresses[0]?.url);
  const shown = props.addresses.find((a) => a.url === chosen) ?? props.addresses[0];
  if (!shown) return null;
  return (
    <div class="devices-command">
      <span class="devices-muted">{t("onDevice")}</span>
      <CommandLine address={shown.url} />
      {props.addresses.length > 1 && (
        <SegmentedControl
          label={t("addressChoice")}
          choices={props.addresses.map((a) => ({
            value: a.url,
            label: `${kindName(a.kind)} ${new URL(a.url).host}`,
          }))}
          value={shown.url}
          onChange={setChosen}
        />
      )}
    </div>
  );
}

function LinkHowTo(props: { address: LinkAddress }) {
  const a = props.address;
  switch (a.kind) {
    case "listed":
      return <ListedCommand addresses={a.addresses} />;
    case "reached":
      return (
        <div class="devices-command">
          <span class="devices-muted">{t("onDevice")}</span>
          <CommandLine address={a.address} />
        </div>
      );
    case "closed":
      return <NoAddress why={a.why} note={a.note} />;
    default: {
      const _exhaustive: never = a;
      return _exhaustive;
    }
  }
}

function NoAddress(props: { why: NoAddressWhy; note?: NetworkNote }) {
  const network = <a href="#/settings/network">{t("network")}</a>;
  switch (props.why) {
    case "loopback":
      return (
        <Notice tone="warn">
          <p>{t("local")}</p>
          <p>
            {rich(t("localHow"), {
              network: <a href="#/settings/network">{t("openToOthers")}</a>,
              sharing: <a href="#/settings/remote">{t("remoteAccess")}</a>,
            })}
          </p>
        </Notice>
      );
    case "needs_https":
      if (props.note) {
        return (
          <Notice tone="warn">
            <p>{t("needsHttpsNoNetwork")}</p>
            <p>{props.note.message}</p>
            {props.note.fix && <p>{t("noteFix", { fix: props.note.fix })}</p>}
            <p>{rich(t("needsHttpsHow"), { network })}</p>
          </Notice>
        );
      }
      return (
        <Notice tone="warn">
          <p>{t("needsHttps")}</p>
          <p>{rich(t("needsHttpsHow"), { network })}</p>
        </Notice>
      );
    case "no_address":
      return (
        <Notice tone="warn">
          <p>{t("noAddress")}</p>
          <p>{rich(t("noAddressHow"), { network })}</p>
        </Notice>
      );
    default: {
      const _exhaustive: never = props.why;
      return _exhaustive;
    }
  }
}

type MetaPart = [key: string, value: ComponentChildren];

function Meta(props: { parts: MetaPart[] }) {
  const shown = props.parts.filter(([, v]) => v !== undefined && v !== "" && v !== false && v !== null);
  return (
    <span class="devices-meta">
      {shown.map(([key, value]) => (
        <span key={key}>{value}</span>
      ))}
    </span>
  );
}

function RequestRow(props: { request: LinkRequest; reload: () => void }) {
  const { api } = useKit();
  const p = usePrivacy();
  const r = props.request;
  const { error, run } = useRun(props.reload);
  return (
    <article class="setting-piece devices-request" aria-label={t("request", { name: r.name })}>
      <div class="devices-request-main">
        <span class="devices-match">{r.match}</span>
        <span class="devices-name">{r.name}</span>
        <Meta
          parts={[
            ["os", osName(r.os)],
            ["version", r.version && t("pluxyVersion", { version: r.version })],
            ["address", r.address && t("from", { address: p.text(r.address) })],
            ["expires", rich(t("expires"), { time: <Time value={r.expires_at} /> })],
          ]}
        />
        {r.replaces && <Notice tone="warn">{t("replaces", { name: r.replaces })}</Notice>}
        {error && <Notice tone="danger">{error}</Notice>}
      </div>
      <div class="devices-actions">
        <Button variant="primary" onClick={() => run(() => api.approveRequest(r.id))}>
          {t("approve")}
        </Button>
        <Button onClick={() => run(() => api.declineRequest(r.id))}>{t("decline")}</Button>
      </div>
    </article>
  );
}

const VIEW_PREF = "devices-view";

function DevicesGroup(props: {
  homeName: string;
  devices: DevicesReply;
  accounts: Account[] | undefined;
  reload: () => void;
  removed: (r: DeviceRemoved) => void;
}) {
  const [view, setView] = usePref<DevicesLook>(VIEW_PREF, isDevicesLook, "graph");
  const { devices, reload, removed } = props;
  const map = coreMap(props.homeName, devices, props.accounts);
  const details = (pick: MapPick) => {
    if (pick.kind === "device") {
      const d = devices.devices.find((x) => x.id === pick.id);
      return d && <DeviceRow key={d.id} device={d} reload={reload} removed={removed} />;
    }
    if (pick.kind === "request") {
      const r = devices.requests.find((x) => x.id === pick.id);
      return r && <RequestRow request={r} reload={reload} />;
    }
    return null;
  };
  return (
    <SettingGroup
      title={t("devices")}
      actions={
        <SegmentedControl
          label={t("showAs")}
          choices={DEVICES_LOOKS.map((v) => ({ value: v, label: t(VIEW_LABELS[v]) }))}
          value={view}
          onChange={setView}
        />
      }
    >
      {view === "list" ? (
        devices.devices.length === 0 ? (
          <Empty icon="devices" question={t("noDevices")} sentence={t("nextDevice")} />
        ) : (
          sortedDevices(devices.devices).map((d) => (
            <DeviceRow key={d.id} device={d} reload={reload} removed={removed} />
          ))
        )
      ) : (
        <DevicesMap map={map} view={view} details={details} />
      )}
      {devices.devices.some((d) => d.requests) && (
        <details class="devices-count-note devices-muted">
          <summary>{t("counts")}</summary>
          {t("countPrecision")}
        </details>
      )}
    </SettingGroup>
  );
}

const VIEW_LABELS = {
  graph: "viewGraph",
  timeline: "viewTimeline",
  cards: "viewCards",
  list: "viewList",
} as const satisfies Record<DevicesLook, string>;

function RemovedNotice(props: { removed: DeviceRemoved; dismiss: () => void }) {
  const keys = props.removed.keys ?? [];
  return (
    <div class="notice devices-removed" data-tone="warn" role="alert">
      <div class="devices-removed-text">
        <span>{t("replaceKeys", { name: props.removed.device.name })}</span>
        <ul class="devices-keys">
          {keys.map((k) => (
            <li key={k.id}>
              <a href={accountHref(k.id)}>{k.name || k.id}</a>
              {k.why && <span class="devices-muted"> · {k.why}</span>}
            </li>
          ))}
        </ul>
      </div>
      <Button variant="ghost" onClick={props.dismiss}>
        {t("dismiss")}
      </Button>
    </div>
  );
}

function HourlyRequests(props: { id: string }) {
  const { api } = useKit();
  const history = useLoad("usage", () =>
    api.usage(`device=${encodeURIComponent(props.id)}&since=24h&bucket=1h`),
  );
  usePoll(history.reload, COUNT_REFRESH_MS, !history.loading);
  const series = history.data?.series;
  if (history.phase === "failed" || !history.data?.enabled || !series?.length) return null;
  const peak = series.reduce((best, b) => (b.requests > best.requests ? b : best));
  if (!peak.requests) return null;
  const now = Date.now();
  const hour = (start: string) => clockText(Date.parse(start), now);
  return (
    <span
      class="devices-history"
      role="img"
      aria-label={t("hourly", { time: hour(peak.start), count: peak.requests })}
    >
      {series.map((b) => (
        <span
          key={b.start}
          title={t("hourRequests", { time: hour(b.start), count: b.requests })}
          style={{ height: `${(b.requests / peak.requests) * 100}%` }}
          data-empty={b.requests === 0 ? "" : undefined}
        />
      ))}
    </span>
  );
}

function DeviceRow(props: { device: Device; reload: () => void; removed: (r: DeviceRemoved) => void }) {
  const { api, unauthorized } = useKit();
  const p = usePrivacy();
  const d = props.device;
  const [error, setError] = useState<string>();
  const remove = async () => {
    setError(undefined);
    const r = await api.removeDevice(d.id);
    if (r.status === 401) return unauthorized();
    if (r.body && r.status < 300) props.removed(r.body);
    else setError(r.error?.message ?? `HTTP ${r.status}`);
    props.reload();
  };
  const missing = d.missing_providers ?? [];
  const seen = d.online
    ? d.since && rich(t("connected"), { time: <Time value={d.since} /> })
    : d.last_seen
      ? rich(t("lastSeen"), { time: <Time value={d.last_seen} /> })
      : t("neverSeen");
  return (
    <div class="setting-piece devices-device">
      <div class="devices-device-main">
        <div class="devices-device-head">
          <Icon name="computer" />
          <span class="devices-name">{d.name}</span>
          <StateChip tone={d.online ? "good" : "muted"}>{d.online ? t("online") : t("offline")}</StateChip>
        </div>
        <Meta
          parts={[
            ["seen", seen],
            ["os", osName(d.os)],
            ["version", d.version && t("pluxyVersion", { version: d.version })],
            ["address", d.address && p.text(d.address)],
          ]}
        />
        {d.requests && (
          <div class="devices-usage">
            <span class="devices-meter">
              {rich(t("lastHour", { count: d.requests.last_hour }), {
                value: <strong>{d.requests.last_hour}</strong>,
              })}
            </span>
            <span class="devices-meter">
              {rich(t("today", { count: d.requests.today }), { value: <strong>{d.requests.today}</strong> })}
            </span>
            {(d.requests.last_hour > 0 || d.requests.today > 0) && <HourlyRequests id={d.id} />}
            <a
              href={`#/usage?device=${encodeURIComponent(d.id)}`}
              aria-label={t("viewUsageFor", { name: d.name })}
            >
              {t("viewUsage")}
              <Icon name="arrowUpRight" size={14} />
            </a>
          </div>
        )}
        {!d.online && <span class="devices-muted">{t("reconnect", { name: d.name })}</span>}
        {missing.length > 0 && (
          <Notice tone="warn">
            <p>
              {rich(t(d.online ? "missing" : "missingSeen"), {
                time: <Time value={d.missing_reported_at ?? d.last_seen ?? d.linked_at} />,
                providers: missing.map((id, i) => (
                  <span key={id}>
                    {i > 0 && ", "}
                    <code class="mono">{id}</code>
                  </span>
                )),
              })}
            </p>
            <details>
              <summary>{t("providerHelp")}</summary>
              {rich(t("missingHow"), {
                command: <code class="mono">pluxy ext install &lt;id&gt;</code>,
                name: d.name,
              })}
            </details>
          </Notice>
        )}
        {d.status && <DeviceReport status={d.status} />}
        {error && <Notice tone="danger">{error}</Notice>}
      </div>
      <div class="devices-actions">
        <ConfirmButton question={t("removeQuestion", { name: d.name })} onConfirm={remove}>
          {t("remove")}
        </ConfirmButton>
      </div>
    </div>
  );
}

function DeviceReport(props: { status: DeviceStatus }) {
  const p = usePrivacy();
  const s = props.status;
  const accounts = s.accounts.length + (s.more_accounts ?? 0);
  const packages = s.packages.length + (s.more_packages ?? 0);
  return (
    <details class="devices-report" data-part="device-report">
      <summary>
        {rich(t("report"), {
          time: <Time value={s.reported_at} />,
          accounts: t("reportAccounts", { count: accounts }),
          packages: t("reportPackages", { count: packages }),
        })}
      </summary>
      {s.accounts.length > 0 && (
        <>
          <h4 class="devices-report-title">{t("reportAccountsTitle")}</h4>
          <ul class="devices-report-list">
            {s.accounts.map((a) => (
              <li key={a.id} data-part="device-report-account">
                <span>{p.text(a.label || a.name || a.id)}</span>
                <span class="devices-muted">
                  {[
                    a.extension && providerName(a.extension),
                    t(a.source === "home" ? "fromHome" : "fromDevice"),
                    a.disabled ? t("turnedOff") : a.reason ? `${a.state}: ${a.reason}` : a.state,
                  ]
                    .filter(Boolean)
                    .join(" · ")}
                </span>
              </li>
            ))}
            {(s.more_accounts ?? 0) > 0 && (
              <li class="devices-muted">{t("reportMore", { count: s.more_accounts ?? 0 })}</li>
            )}
          </ul>
        </>
      )}
      {s.packages.length > 0 && (
        <>
          <h4 class="devices-report-title">{t("reportPackagesTitle")}</h4>
          <ul class="devices-report-list">
            {s.packages.map((k) => (
              <li key={k.id} data-part="device-report-package">
                <code class="mono">{k.id}</code>
                <span class="devices-muted">
                  {[k.version, k.error ? `${k.state}: ${k.error}` : k.state].filter(Boolean).join(" · ")}
                </span>
              </li>
            ))}
            {(s.more_packages ?? 0) > 0 && (
              <li class="devices-muted">{t("reportMore", { count: s.more_packages ?? 0 })}</li>
            )}
          </ul>
        </>
      )}
    </details>
  );
}

function LentGroup(props: { lent: DevicesReply["accounts"]; accounts: Account[] | undefined }) {
  const rows = lentRows(props.lent, props.accounts);
  return (
    <SettingGroup title={t("accounts")} about={t("accountsAbout")}>
      {rows.length === 0 ? (
        <p class="devices-empty">
          {rich(t("noAccounts"), { accounts: <a href="#/accounts">{t("accountsPlace")}</a> })}
        </p>
      ) : (
        rows.map((row) => <LentAccountRow key={row.id} row={row} />)
      )}
    </SettingGroup>
  );
}

function LentAccountRow(props: { row: LentRow }) {
  const p = usePrivacy();
  const { row } = props;
  const ids = row.account ? accountIdentities(row.account) : [];
  return (
    <div class="setting-piece devices-lent">
      <ProviderMark extension={row.extension} size="small" named />
      <div class="devices-lent-main">
        <a class="devices-name" href={accountHref(row.id)}>
          {p.text(row.name, ids)}
        </a>
        {!row.lent && row.why && <span class="devices-muted">{p.text(row.why, ids)}</span>}
      </div>
      <StateChip tone={row.lent ? "good" : "muted"}>{row.lent ? t("lent") : t("notLent")}</StateChip>
    </div>
  );
}

export const devicesPage = (): PageDef => ({
  id: "devices",
  title: t("title"),
  render: () => <DevicesPage />,
});
