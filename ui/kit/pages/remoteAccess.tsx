import type { ComponentChildren } from "preact";
import { useState } from "preact/hooks";
import type { HomeAddress } from "../api/devices";
import type {
  LocalDetail,
  NetworkMethod,
  NetworkProblem,
  NetworkShare,
  NetworkStatus,
  TailscaleDetail,
} from "../api/network";
import { StateChip } from "../base";
import type { Reply } from "../host";
import { SettingRow, StatePane } from "../parts";
import type { PageDef } from "../shell";
import { rich, strings } from "../strings";
import { Notice, PageHead, Switch, useKit, useLoad, usePoll } from "../ui";
import { CopyButton } from "./copyButton";
import { SettingGroup, SettingsColumn } from "./settingGroup";
import { LinkRow, useWarningDialog } from "./settingRows";

const t = strings("remoteAccess", {
  title: "Remote access",
  intro: "How your other computers reach this pluxy. To let one use its accounts, link it in {devices}.",
  devices: "Devices",
  loading: "Reading how other computers reach pluxy…",
  failed: "Could not read how other computers reach pluxy",
  tryAgain: "Try again",
  reach: "Reach",
  reachable:
    "From another computer on your network, try an address from the list. A firewall or your network settings may block the connection.",
  loopback: "pluxy listens only on this computer, so no other computer can reach it this way.",
  listens: "pluxy listens on {listen} over {scheme}.",
  fix: "To fix: {fix}",
  addresses: "pluxy's addresses through it",
  noAddresses: "None yet.",
  copy: "Copy {url}",
  tailnet: "Tailnet",
  homeNetwork: "Home network",
  otherNetwork: "Other",
  networkSettings: "Network settings",
  networkSettingsAbout: "The address and port pluxy listens on, and HTTPS.",
  open: "Open",
  onTailnet: "On tailnet {tailnet} as {machine}.",
  running: "Tailscale is running on this computer.",
  signIn: "Sign in to Tailscale",
  share: "Share on your tailnet",
  shareOff:
    "Your other machines on the tailnet reach pluxy at an address Tailscale gives it, while pluxy itself keeps listening only on this computer. It stays shared, also after a restart, until you turn it off here.",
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
  peersOnline: {
    one: "{count} of {total} online: {names}",
    other: "{count} of {total} online: {names}",
  },
  peersNoneOnline: "None of {total} online.",
  noPeers: "No other machines yet.",
});

const POLL_MS = 5000;

export interface RemoteAccessOptions {
  tailscaleSetup?: (refresh: () => void) => ComponentChildren;
}

const kindName = (kind: HomeAddress["kind"]): string =>
  kind === "tailnet" ? t("tailnet") : kind === "home" ? t("homeNetwork") : t("otherNetwork");

function detailOf<T>(m: NetworkMethod): T | undefined {
  return m.detail && typeof m.detail === "object" ? (m.detail as T) : undefined;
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
  return (
    <div class="setting-piece remote-problems">
      {problem && <ProblemNote problem={problem} tone="warn" />}
      {(notes ?? []).map((n) => (
        <ProblemNote key={n.code} problem={n} tone="warn" />
      ))}
    </div>
  );
}

function Addresses(props: { addresses: HomeAddress[] | null }) {
  const addresses = props.addresses ?? [];
  return (
    <div class="setting-piece remote-addresses">
      <span class="setting-name">{t("addresses")}</span>
      {addresses.length === 0 ? (
        <span class="setting-description">{t("noAddresses")}</span>
      ) : (
        <ul>
          {addresses.map((a) => (
            <li key={a.url}>
              <StateChip tone="info">{kindName(a.kind)}</StateChip>
              <code class="mono">{a.url}</code>
              <CopyButton value={a.url} name={t("copy", { url: a.url })} />
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}

function Peers(props: { method: NetworkMethod }) {
  const peers = props.method.peers ?? [];
  const online = peers.filter((p) => p.online);
  const description =
    peers.length === 0
      ? t("noPeers")
      : online.length === 0
        ? t("peersNoneOnline", { total: peers.length })
        : t("peersOnline", {
            count: online.length,
            total: peers.length,
            names: online.map((p) => p.name).join(", "),
          });
  return (
    <SettingRow name={t("peers")} description={description}>
      {null}
    </SettingRow>
  );
}

function LocalGroup(props: { method: NetworkMethod }) {
  const m = props.method;
  const detail = detailOf<LocalDetail>(m);
  const state =
    m.state === "reachable"
      ? t("reachable")
      : m.state === "loopback" && !m.problem
        ? t("loopback")
        : undefined;
  return (
    <SettingGroup title={m.label}>
      <SettingRow
        name={t("reach")}
        description={state}
        note={detail?.listen ? t("listens", { listen: detail.listen, scheme: detail.scheme }) : undefined}
      >
        {null}
      </SettingRow>
      <Problems method={m} />
      <Addresses addresses={m.addresses} />
      <LinkRow
        name={t("networkSettings")}
        about={t("networkSettingsAbout")}
        label={t("open")}
        href="#/settings/network"
      />
    </SettingGroup>
  );
}

function shareText(share: NetworkShare): string {
  if (share.state === "on" && share.url) return t("sharedAt", { url: share.url });
  if (share.state === "trouble" && share.url) return t("shareTrouble", { url: share.url });
  return t("shareOff");
}

function ShareRow(props: { method: NetworkMethod; changed: (m?: NetworkMethod) => void }) {
  const { api, unauthorized } = useKit();
  const m = props.method;
  const share = m.share as NetworkShare;
  const { ask, dialog } = useWarningDialog();
  const [busy, setBusy] = useState<"on" | "off">();
  const [error, setError] = useState<NetworkProblem>();
  const shared = share.state !== "off";
  const running = m.state === "running";
  const send = async (on: boolean) => {
    if (!on) {
      const yes = await ask({
        title: t("stopTitle"),
        body: [share.url ? t("stopBody", { url: share.url }) : t("stopBodyNoUrl")],
        yes: t("stopYes"),
        no: t("stopNo"),
      });
      if (!yes) return;
    }
    setBusy(on ? "on" : "off");
    setError(undefined);
    const r: Reply<NetworkMethod> = on ? await api.share(m.id) : await api.unshare(m.id);
    setBusy(undefined);
    if (r.status === 401) return unauthorized();
    if (r.body && r.status < 300) return props.changed(r.body);
    setError(r.error ? { code: r.error.code, message: r.error.message, fix: fixOf(r) } : undefined);
    props.changed();
  };
  return (
    <>
      <SettingRow
        name={t("share")}
        description={shareText(share)}
        note={busy === "on" ? t("sharing") : busy === "off" ? t("stopping") : undefined}
        noteAction={
          !busy && share.state === "on" && share.url ? (
            <CopyButton value={share.url} name={t("copy", { url: share.url })} />
          ) : undefined
        }
        saving={busy !== undefined}
        disabled={!shared && !running ? t("shareNeedsTailscale") : undefined}
      >
        <Switch label={t("share")} checked={busy ? busy === "on" : shared} onChange={send} />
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

function fixOf(r: Reply<unknown>): string | undefined {
  const e = r.error as { fix?: unknown } | undefined;
  return typeof e?.fix === "string" ? e.fix : undefined;
}

function TailscaleGroup(props: {
  method: NetworkMethod;
  changed: (m?: NetworkMethod) => void;
  options?: RemoteAccessOptions;
}) {
  const m = props.method;
  const detail = detailOf<TailscaleDetail>(m);
  const running = m.state === "running";
  const where =
    running && detail?.tailnet && detail.self?.name
      ? t("onTailnet", { tailnet: detail.tailnet, machine: detail.self.name })
      : running
        ? t("running")
        : undefined;
  return (
    <SettingGroup title={m.label}>
      {where && (
        <SettingRow name={t("reach")} description={where}>
          {null}
        </SettingRow>
      )}
      <Problems method={m} />
      {props.options?.tailscaleSetup?.(() => props.changed())}
      {!props.options?.tailscaleSetup && detail?.login_url && (
        <div class="setting-piece">
          <a class="btn" data-part="button" href={detail.login_url} target="_blank" rel="noreferrer">
            {t("signIn")}
          </a>
        </div>
      )}
      {m.share && <ShareRow method={m} changed={props.changed} />}
      {running && <Addresses addresses={m.addresses} />}
      {running && <Peers method={m} />}
    </SettingGroup>
  );
}

function MethodGroup(props: {
  method: NetworkMethod;
  changed: (m?: NetworkMethod) => void;
  options?: RemoteAccessOptions;
}) {
  if (props.method.id === "local") return <LocalGroup method={props.method} />;
  if (props.method.id === "tailscale")
    return <TailscaleGroup method={props.method} changed={props.changed} options={props.options} />;
  return (
    <SettingGroup title={props.method.label}>
      <Problems method={props.method} />
      <Addresses addresses={props.method.addresses} />
    </SettingGroup>
  );
}

export function RemoteAccessPage(props: { options?: RemoteAccessOptions }) {
  const { api } = useKit();
  const load = useLoad(api.network);
  const [answered, setAnswered] = useState<{ over?: NetworkStatus; status: NetworkStatus }>();
  usePoll(load.reload, POLL_MS);
  const status = answered && answered.over === load.data ? answered.status : load.data;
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
        <p class="setting-group-about">
          {rich(t("intro"), { devices: <a href="#/settings/devices">{t("devices")}</a> })}
        </p>
        {!status ? (
          load.phase === "failed" ? (
            <StatePane
              kind="failed"
              title={t("failed")}
              details={load.error}
              primary={{ label: t("tryAgain"), onClick: load.reload }}
            />
          ) : (
            <StatePane kind="loading" title={t("loading")} />
          )
        ) : (
          status.methods.map((m) => (
            <MethodGroup key={m.id} method={m} changed={changed} options={props.options} />
          ))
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
