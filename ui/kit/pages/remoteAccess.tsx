import type { ComponentChildren } from "preact";
import { useId, useState } from "preact/hooks";
import { problem } from "../api";
import type { HomeAddress } from "../api/devices";
import type { LocalDetail, NetworkMethod, NetworkProblem, NetworkShare, NetworkStatus } from "../api/network";
import { Group, GroupRow, LinkButton, SkeletonRows, StateChip, type Tone } from "../base";
import { Icon } from "../icons";
import { StatePane } from "../parts";
import { usePrivacy } from "../privacy";
import type { PageDef } from "../shell";
import { strings } from "../strings";
import { type Loaded, Notice, PageHead, Switch, useKit, useLoad, usePoll } from "../ui";
import { CopyButton } from "./copyButton";
import { SettingGroup, SettingsColumn } from "./settingGroup";
import { LinkRow, useWarningDialog } from "./settingRows";

const t = strings("remoteAccess", {
  title: "Remote access",
  devices: "Devices",
  loading: "Reading how other computers reach pluxy…",
  failed: "Could not read how other computers reach pluxy",
  tryAgain: "Try again",
  reach: "Reach from other computers",
  reachable:
    "From another computer on your network, try an address from the list. A firewall or your network settings may block the connection.",
  loopback: "pluxy listens only on this computer, so no other computer can reach it this way.",
  listens: "pluxy listens on {listen} over {scheme}.",
  fix: "To fix: {fix}",
  addresses: "Connection addresses",
  openLocal: "How to allow local connections",
  setupTailscale: "How to set up Tailscale",
  noAddresses: "None yet.",
  copy: "Copy {url}",
  tailnet: "Tailnet",
  homeNetwork: "Home network",
  otherNetwork: "Other",
  networkSettings: "Network settings",
  networkSettingsAbout: "The address and port pluxy listens on, and HTTPS.",
  open: "Open",
  manage: "Manage remote access",
  checking: "Checking…",
  unavailable: "Status unavailable",
  local: "Local network",
  tailscale: "Tailscale",
  addressesAvailable: "Addresses available",
  thisComputerOnly: "This computer only",
  needsHttps: "Needs HTTPS",
  noAddress: "No address",
  connected: "Connected",
  notInstalled: "Not installed",
  notRunning: "Not running",
  signedOut: "Sign-in needed",
  needsApproval: "Approval needed",
  starting: "Starting…",
  noAccess: "Access needed",
  otherUser: "In use by another user",
  shared: "Shared on tailnet",
  notShared: "Not shared",
  needsAttention: "Share needs attention",
  onTailnet: "On tailnet {tailnet} as {machine}.",
  running: "Tailscale is running on this computer.",
  signIn: "Sign in to Tailscale",
  share: "Share on your tailnet",
  shareOff:
    "Give devices on your tailnet a private HTTPS address. The share survives restarts and leaves pluxy's listening address unchanged.",
  shareNeedsTailscale: "Tailscale has to run on this computer first.",
  sharedAt: "Shared at {url}.",
  shareTrouble: "Shared at {url}, but the share does not work now.",
  sharing: "Sharing…",
  stopping: "Stopping…",
  stopTitle: "Stop sharing on your tailnet?",
  stopBody:
    "Devices linked to this pluxy through {url} go offline until you share it again. Other machines on the tailnet can no longer reach it there.",
  stopBodyNoUrl:
    "Devices linked to this pluxy through the share go offline until you share it again. Other machines on the tailnet can no longer reach it there.",
  stopYes: "Stop sharing",
  stopNo: "Keep sharing",
  peers: "Machines it sees",
  peersOnline: "{count} of {total} online",
  noPeers: "No other machines yet.",
  peerOnline: "Online",
  peerOffline: "Offline",
  refreshFailed: "Could not refresh reachability. Showing the last results.",
});

const POLL_MS = 5000;

export interface RemoteAccessOptions {
  tailscaleSetup?: (refresh: () => void) => ComponentChildren;
}

const kindName = (kind: HomeAddress["kind"]): string =>
  kind === "tailnet" ? t("tailnet") : kind === "home" ? t("homeNetwork") : t("otherNetwork");

type Status = { tone: Tone; label: string };

function localStatus(method: NetworkMethod): Status {
  switch (method.state) {
    case "reachable":
      return { tone: "info", label: t("addressesAvailable") };
    case "loopback":
      return { tone: "muted", label: t("thisComputerOnly") };
    case "needs_https":
      return { tone: "warn", label: t("needsHttps") };
    case "no_address":
      return { tone: "warn", label: t("noAddress") };
    default:
      return { tone: "muted", label: t("unavailable") };
  }
}

function tailscaleStatus(method: NetworkMethod): Status {
  switch (method.state) {
    case "running":
      return { tone: "good", label: t("connected") };
    case "not_installed":
      return { tone: "muted", label: t("notInstalled") };
    case "stopped":
    case "not_running":
      return { tone: "muted", label: t("notRunning") };
    case "logged_out":
      return { tone: "warn", label: t("signedOut") };
    case "needs_approval":
      return { tone: "warn", label: t("needsApproval") };
    case "starting":
      return { tone: "info", label: t("starting") };
    case "no_access":
      return { tone: "warn", label: t("noAccess") };
    case "other_user":
      return { tone: "warn", label: t("otherUser") };
    default:
      return { tone: "muted", label: t("unavailable") };
  }
}

function shareStatus(share: NetworkShare): Status {
  switch (share.state) {
    case "on":
      return { tone: "good", label: t("shared") };
    case "trouble":
      return { tone: "bad", label: t("needsAttention") };
    case "off":
      return { tone: "muted", label: t("notShared") };
  }
}

function tailnetReach(method: NetworkMethod): Status {
  if (method.share?.state === "trouble") return shareStatus(method.share);
  if (method.state !== "running") return tailscaleStatus(method);
  if (method.share?.state === "on") return shareStatus(method.share);
  return method.addresses?.length
    ? { tone: "info", label: t("addressesAvailable") }
    : { tone: "muted", label: t("notShared") };
}

function StatusChip({ status }: { status: Status }) {
  return <StateChip tone={status.tone}>{status.label}</StateChip>;
}

function NetworkMark(props: { name: "wifi" | "share" | "computer" | "globe" }) {
  return (
    <span class="network-mark">
      <Icon name={props.name} />
    </span>
  );
}

export function useNetwork(): Loaded<NetworkStatus> {
  const { api } = useKit();
  const load = useLoad("network", api.network);
  usePoll(load.reload, POLL_MS, !load.loading);
  return load;
}

export function addressesAt(listen: string, status?: NetworkStatus): string[] {
  const local = status?.methods.find((m) => m.id === "local");
  const at = (local?.detail as LocalDetail | undefined)?.listen;
  return at === listen ? (local?.addresses ?? []).map((a) => a.url) : [];
}

export function NetworkReachability({ load }: { load: Loaded<NetworkStatus> }) {
  const methods = load.phase !== "failed" ? load.data?.methods : undefined;
  const local = methods?.find((m) => m.id === "local");
  const tailscale = methods?.find((m) => m.id === "tailscale");
  const fallback: Status = { tone: "muted", label: load.loading ? t("checking") : t("unavailable") };
  return (
    <SettingGroup
      title={t("reach")}
      card={false}
      actions={
        <LinkButton href="#/settings/remote" size="small" icon="arrowUpRight">
          {t("manage")}
        </LinkButton>
      }
    >
      <Group label={t("reach")}>
        <GroupRow
          lead={<NetworkMark name="wifi" />}
          title={t("local")}
          end={<StatusChip status={local ? localStatus(local) : fallback} />}
        />
        <GroupRow
          lead={<NetworkMark name="share" />}
          title={t("tailscale")}
          end={<StatusChip status={tailscale ? tailnetReach(tailscale) : fallback} />}
        />
      </Group>
    </SettingGroup>
  );
}

function ProblemNote(props: { problem: NetworkProblem; tone: "warn" | "danger" }) {
  return (
    <Notice tone={props.tone}>
      <span>{props.problem.message}</span>
      {props.problem.fix && <span> {t("fix", { fix: props.problem.fix })}</span>}
    </Notice>
  );
}

function Problems(props: { method: NetworkMethod }) {
  const { problem, notes } = props.method;
  if (!problem && !notes?.length) return null;
  const help =
    problem?.code === "loopback"
      ? t("openLocal")
      : problem?.code === "not_installed"
        ? t("setupTailscale")
        : undefined;
  return (
    <div class="setting-piece remote-problems">
      {problem &&
        (help ? (
          <details>
            <summary>
              <Icon name="chevron" size={14} />
              {help}
            </summary>
            <ProblemNote problem={problem} tone="warn" />
          </details>
        ) : (
          <ProblemNote problem={problem} tone="warn" />
        ))}
      {(notes ?? []).map((n) => (
        <ProblemNote key={n.code} problem={n} tone="warn" />
      ))}
    </div>
  );
}

function Addresses(props: { addresses: HomeAddress[] | null; machine?: string }) {
  const p = usePrivacy();
  const addresses = props.addresses ?? [];
  return (
    <div class="setting-piece remote-addresses">
      <h3 class="setting-name">{t("addresses")}</h3>
      {addresses.length === 0 ? (
        <span class="setting-description">{t("noAddresses")}</span>
      ) : (
        <ul aria-label={t("addresses")}>
          {addresses.map((a) => (
            <li key={a.url}>
              <NetworkMark name="globe" />
              <span class="remote-address">
                <span>{p.text(a.url, [props.machine])}</span>
                <span class="setting-description">{kindName(a.kind)}</span>
              </span>
              <CopyButton value={a.url} name={t("copy", { url: p.text(a.url, [props.machine]) })} />
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}

function Peers(props: { method: NetworkMethod }) {
  const p = usePrivacy();
  const peers = props.method.peers ?? [];
  if (peers.length === 0) {
    return (
      <div class="setting-piece remote-peers-empty">
        <span class="setting-name">{t("peers")}</span>
        <span class="setting-description">{t("noPeers")}</span>
      </div>
    );
  }
  const online = peers.filter((peer) => peer.online).length;
  return (
    <details class="setting-piece remote-peers">
      <summary>
        <span class="setting-name">{t("peers")}</span>
        <StateChip tone={online ? "good" : "muted"}>
          {t("peersOnline", { count: online, total: peers.length })}
        </StateChip>
      </summary>
      <Group label={t("peers")}>
        {peers.map((peer) => (
          <GroupRow
            key={`${peer.name}-${peer.addresses?.join(",") ?? ""}`}
            lead={<NetworkMark name="computer" />}
            title={p.id(peer.name)}
            sub={peer.os}
            end={
              <StateChip tone={peer.online ? "good" : "muted"}>
                {peer.online ? t("peerOnline") : t("peerOffline")}
              </StateChip>
            }
          />
        ))}
      </Group>
    </details>
  );
}

function LocalGroup(props: { method: NetworkMethod }) {
  const m = props.method;
  const d = m.detail;
  const listen =
    d &&
    typeof d === "object" &&
    "listen" in d &&
    typeof d.listen === "string" &&
    "scheme" in d &&
    typeof d.scheme === "string"
      ? t("listens", { listen: d.listen, scheme: d.scheme })
      : undefined;
  const description =
    m.state === "reachable"
      ? t("reachable")
      : m.state === "loopback" && !m.problem
        ? t("loopback")
        : undefined;
  return (
    <SettingGroup title={m.label} actions={<StatusChip status={localStatus(m)} />}>
      {(listen || description) && (
        <div class="setting-piece network-identity">
          <NetworkMark name="wifi" />
          <span>
            {listen && <span class="setting-name">{listen}</span>}
            {description && <span class="setting-description">{description}</span>}
          </span>
        </div>
      )}
      <Problems method={m} />
      {!!m.addresses?.length && <Addresses addresses={m.addresses} />}
      <LinkRow
        name={t("networkSettings")}
        about={t("networkSettingsAbout")}
        label={t("open")}
        href="#/settings/network"
      />
    </SettingGroup>
  );
}

function shareText(share: NetworkShare, url: string | undefined): string {
  if (share.state === "on" && url) return t("sharedAt", { url });
  if (share.state === "trouble" && url) return t("shareTrouble", { url });
  return t("shareOff");
}

function ShareRow(props: {
  method: NetworkMethod;
  share: NetworkShare;
  machine?: string;
  changed: (m?: NetworkMethod) => void;
}) {
  const p = usePrivacy();
  const { api, unauthorized } = useKit();
  const m = props.method;
  const share = props.share;
  const url = p.text(share.url, [props.machine]);
  const note = useId();
  const { ask, dialog } = useWarningDialog();
  const [busy, setBusy] = useState<"on" | "off">();
  const [error, setError] = useState<NetworkProblem>();
  const shared = share.state !== "off";
  const blocked = !shared && m.state !== "running";
  const send = async (on: boolean) => {
    if (busy || blocked) return;
    if (!on) {
      const yes = await ask({
        title: t("stopTitle"),
        body: [url ? t("stopBody", { url }) : t("stopBodyNoUrl")],
        yes: t("stopYes"),
        no: t("stopNo"),
      });
      if (!yes) return;
    }
    setBusy(on ? "on" : "off");
    setError(undefined);
    const r = on ? await api.share(m.id) : await api.unshare(m.id);
    setBusy(undefined);
    if (r.status === 401) return unauthorized();
    if (r.body && r.status >= 200 && r.status < 300) return props.changed(r.body);
    const e = r.error;
    const message = problem(r);
    if (message !== undefined) {
      const fix = e && "fix" in e && typeof e.fix === "string" ? e.fix : undefined;
      setError({ code: e?.code ?? "share_failed", message, fix });
    }
    props.changed();
  };
  return (
    <>
      <div class="setting-piece remote-share">
        <div class="remote-share-head">
          <fieldset disabled={blocked || busy !== undefined} aria-describedby={note}>
            <Switch label={t("share")} checked={shared} onChange={send} />
          </fieldset>
          <StatusChip status={shareStatus(share)} />
        </div>
        <div class="remote-share-detail" id={note} aria-live="polite">
          <span class="setting-description">
            {busy === "on" ? t("sharing") : busy === "off" ? t("stopping") : shareText(share, url)}
            {blocked && <span class="remote-share-blocked">{t("shareNeedsTailscale")}</span>}
          </span>
          {!busy && share.state === "on" && share.url && url && (
            <CopyButton value={share.url} name={t("copy", { url })} />
          )}
        </div>
      </div>
      {share.problem && (
        <div class="setting-piece">
          <ProblemNote problem={share.problem} tone="danger" />
        </div>
      )}
      {error && (
        <div class="setting-piece">
          <ProblemNote problem={error} tone="danger" />
        </div>
      )}
      {dialog}
    </>
  );
}

function TailscaleGroup(props: {
  method: NetworkMethod;
  changed: (m?: NetworkMethod) => void;
  options?: RemoteAccessOptions;
}) {
  const p = usePrivacy();
  const m = props.method;
  const d = m.detail;
  const detail = d && typeof d === "object" ? d : {};
  const tailnet = "tailnet" in detail && typeof detail.tailnet === "string" ? detail.tailnet : undefined;
  const self = "self" in detail ? detail.self : undefined;
  const machine =
    self && typeof self === "object" && "name" in self && typeof self.name === "string"
      ? self.name
      : undefined;
  const login = "login_url" in detail && typeof detail.login_url === "string" ? detail.login_url : undefined;
  const running = m.state === "running";
  const where =
    tailnet && machine ? t("onTailnet", { tailnet: p.text(tailnet), machine: p.id(machine) }) : t("running");
  const others = (m.addresses ?? []).filter((a) => m.share?.state !== "on" || a.url !== m.share.url);
  return (
    <SettingGroup title={m.label} actions={<StatusChip status={tailscaleStatus(m)} />}>
      {running && (
        <div class="setting-piece network-identity">
          <NetworkMark name="share" />
          <span class="setting-name">{where}</span>
        </div>
      )}
      <Problems method={m} />
      {props.options?.tailscaleSetup?.(() => props.changed())}
      {!props.options?.tailscaleSetup && login && (
        <div class="setting-piece">
          <LinkButton size="small" variant="primary" href={login} target="_blank" rel="noreferrer">
            {t("signIn")}
          </LinkButton>
        </div>
      )}
      {m.share && <ShareRow method={m} share={m.share} machine={machine} changed={props.changed} />}
      {running && (others.length > 0 || m.share?.state !== "on") && (
        <Addresses addresses={others} machine={machine} />
      )}
      {running && <Peers method={m} />}
    </SettingGroup>
  );
}

function MethodGroup(props: { method: NetworkMethod }) {
  if (props.method.id === "local") return <LocalGroup method={props.method} />;
  return (
    <SettingGroup title={props.method.label}>
      <Problems method={props.method} />
      <Addresses addresses={props.method.addresses} />
    </SettingGroup>
  );
}

export function RemoteAccessPage(props: { options?: RemoteAccessOptions }) {
  const { api } = useKit();
  const load = useLoad("network", api.network);
  const [answered, setAnswered] = useState<{ over?: NetworkStatus; status: NetworkStatus }>();
  usePoll(load.reload, POLL_MS, !load.loading);
  const status = answered && answered.over === load.data ? answered.status : load.data;
  const methods = status?.methods ?? [];
  const tailscale = methods.find((method) => method.id === "tailscale");
  const changed = (m?: NetworkMethod) => {
    if (!m) return load.reload();
    const base = status ?? { methods: [] };
    setAnswered({ over: load.data, status: { methods: base.methods.map((x) => (x.id === m.id ? m : x)) } });
    load.reload();
  };
  return (
    <>
      <PageHead title={t("title")} />
      <SettingsColumn class="remote-access">
        {!status ? (
          load.phase === "failed" ? (
            <StatePane
              kind="failed"
              title={t("failed")}
              details={load.error}
              primary={{ label: t("tryAgain"), onClick: load.reload }}
            />
          ) : (
            <SkeletonRows label={t("loading")} rows={2} />
          )
        ) : (
          <>
            {load.phase === "failed" && <Notice tone="warn">{t("refreshFailed")}</Notice>}
            {tailscale && <TailscaleGroup method={tailscale} changed={changed} options={props.options} />}
            {methods
              .filter((m) => m.id !== "tailscale")
              .map((m) => (
                <MethodGroup key={m.id} method={m} />
              ))}
          </>
        )}
      </SettingsColumn>
    </>
  );
}

export const remoteAccessPage = (options?: RemoteAccessOptions): PageDef => ({
  id: "remote-access",
  title: t("title"),
  render: () => <RemoteAccessPage options={options} />,
});
