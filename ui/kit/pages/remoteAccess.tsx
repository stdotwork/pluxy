import type { ComponentChildren } from "preact";
import { useState } from "preact/hooks";
import { problem } from "../api";
import type { HomeAddress } from "../api/devices";
import type { LocalDetail, NetworkMethod, NetworkProblem, NetworkShare, NetworkStatus } from "../api/network";
import { Group, GroupRow, LinkButton, SkeletonRows, StateChip, type Tone } from "../base";
import { Icon } from "../icons";
import { SettingRow, StatePane } from "../parts";
import { usePrivacy } from "../privacy";
import { strings } from "../strings";
import { type Loaded, Notice, Switch, useKit, useLoad, usePoll } from "../ui";
import { CopyButton } from "./copyButton";
import { SettingGroup } from "./settingGroup";
import { useWarningDialog } from "./settingRows";

const t = strings("remoteAccess", {
  loading: "Reading how other computers reach pluxy…",
  failed: "Could not read how other computers reach pluxy",
  tryAgain: "Try again",
  fix: "To fix: {fix}",
  addresses: "Addresses",
  setupTailscale: "How to set up Tailscale",
  noAddresses: "None yet.",
  tryAddress: "Use one of these on the other computer. If none answers, a firewall may be in the way.",
  copy: "Copy {url}",
  tailnet: "Tailnet",
  homeNetwork: "Local network",
  otherNetwork: "Other",
  unavailable: "Status unavailable",
  connected: "Connected",
  notInstalled: "Not installed",
  notRunning: "Not running",
  signedOut: "Sign-in needed",
  needsApproval: "Approval needed",
  starting: "Starting…",
  noAccess: "Access needed",
  otherUser: "In use by another user",
  onTailnet: "On tailnet {tailnet} as {machine}.",
  running: "Tailscale is running on this computer.",
  signIn: "Sign in to Tailscale",
  share: "Share on your tailnet",
  shareOff:
    "Reach pluxy from your own devices anywhere, over Tailscale, at a private HTTPS address. It stays on after a restart.",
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

export interface AccessOptions {
  tailscaleSetup?: (refresh: () => void) => ComponentChildren;
}

const kindName = (kind: HomeAddress["kind"]): string =>
  kind === "tailnet" ? t("tailnet") : kind === "home" ? t("homeNetwork") : t("otherNetwork");

type Status = { tone: Tone; label: string };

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
  const help = problem?.code === "not_installed" ? t("setupTailscale") : undefined;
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

function Addresses(props: { addresses: HomeAddress[] | null; about?: string; machine?: string }) {
  const p = usePrivacy();
  const addresses = props.addresses ?? [];
  return (
    <div class="setting-piece remote-addresses">
      <h3 class="setting-name">{t("addresses")}</h3>
      {props.about && <span class="setting-description">{props.about}</span>}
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

export function LocalReach(props: { method: NetworkMethod }) {
  const { problem, ...rest } = props.method;
  const method = problem?.code === "loopback" ? rest : props.method;
  return (
    <>
      <Problems method={method} />
      {!!method.addresses?.length && <Addresses addresses={method.addresses} about={t("tryAddress")} />}
    </>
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
      <SettingRow
        name={t("share")}
        description={busy === "on" ? t("sharing") : busy === "off" ? t("stopping") : shareText(share, url)}
        disabled={blocked ? t("shareNeedsTailscale") : undefined}
        saving={busy !== undefined}
      >
        {!busy && share.state === "on" && share.url && url && (
          <CopyButton value={share.url} name={t("copy", { url })} />
        )}
        <Switch label={t("share")} checked={shared} onChange={send} />
      </SettingRow>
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
  options?: AccessOptions;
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

export function OtherMethods(props: {
  load: Loaded<NetworkStatus>;
  status?: NetworkStatus;
  changed: (m?: NetworkMethod) => void;
  options?: AccessOptions;
}) {
  const { load, status, changed, options } = props;
  if (!status)
    return load.phase === "failed" ? (
      <StatePane
        kind="failed"
        title={t("failed")}
        details={load.error}
        primary={{ label: t("tryAgain"), onClick: load.reload }}
      />
    ) : (
      <SkeletonRows label={t("loading")} rows={2} />
    );
  return (
    <>
      {load.phase === "failed" && <Notice tone="warn">{t("refreshFailed")}</Notice>}
      {status.methods
        .filter((m) => m.id !== "local")
        .map((m) =>
          m.id === "tailscale" ? (
            <TailscaleGroup key={m.id} method={m} changed={changed} options={options} />
          ) : (
            <SettingGroup key={m.id} title={m.label}>
              <Problems method={m} />
              <Addresses addresses={m.addresses} />
            </SettingGroup>
          ),
        )}
    </>
  );
}
