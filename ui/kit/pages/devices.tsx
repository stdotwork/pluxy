import type { ComponentChildren } from "preact";
import { useEffect, useRef, useState } from "preact/hooks";
import type { DeviceRemoved, DevicesReply, JoinCode, LinkRequest, LinkStatus } from "../api/devices";
import { Button, StateChip } from "../base";
import { Info } from "../base/info";
import { forgetLinkForm, linkFormAsked } from "../homeLink";
import { Icon } from "../icons";
import { accountHref, StatePane } from "../parts";
import { usePrivacy } from "../privacy";
import { usePageRefresh } from "../refresh";
import type { PageDef } from "../shell";
import { rich, strings } from "../strings";
import { ConfirmButton, Notice, PageHead, Time, useCoreEvents, useKit, useLoad } from "../ui";
import { AddComputer, LinkHowTo, WithoutCode } from "./addComputer";
import {
  type DevicesAddress,
  devicesAddress,
  devicesHash,
  HERE,
  HOME,
  isOwnRow,
  MOST_ON_MAP,
  type Network,
  networkOf,
  pickedProvider,
} from "./computers";
import { Section } from "./detailPane";
import { AccountChoice, accessSummary, accessTitle } from "./deviceAccess";
import {
  EndedNotice,
  HomePanel,
  HomeTrouble,
  LinkToHome,
  MakeHomeRow,
  NotToldNotice,
  Waiting,
} from "./deviceLink";
import { ComputerPanel, ProviderPanel } from "./devicePanel";
import { MissingProviders } from "./deviceProviders";
import { type LentRow, linkAddress, linkingNow, osName } from "./devices.helpers";
import { ComputerList } from "./devicesList";
import { count, DevicesMap } from "./devicesMap";
import { SettingGroup } from "./settingGroup";
import { type DevicesView, useDevices, useTraffic } from "./useComputers";

const t = strings("devices", {
  title: "Devices",
  intro:
    "Your home keeps the sign-ins and lends them to your other computers. Each computer sends its requests straight to the providers.",
  how: "How it works",
  introLinked:
    "Your home keeps the sign-ins and lends them to this computer. Your tools here send their requests straight to the providers.",
  onlineOf: "{online} of {count} computers online",
  runningNow: "{count} running now",
  lastDay: "{count} requests in the last 24 hours",
  legend:
    "The thicker a line, the more requests in the last 24 hours. A dot moving along it is a request running now.",
  other: "Do you already use pluxy on another computer?",
  loading: "Reading devices…",
  failed: "Could not read this pluxy's devices",
  tryAgain: "Try again",
  becomeDevice: "Link this pluxy to your home",
  becomeDeviceAbout: "Use accounts from another computer and sign in only there.",
  addComputer: "Add a computer",
  linking: "Linking",
  taking: "Taking link requests",
  closes: "Closes {time}",
  stop: "Stop",
  stopWithCodes: { one: "Stop and end the join code", other: "Stop and end {count} join codes" },
  joinCode: { one: "Join code for one computer", other: "Join code for {count} computers" },
  notUsed: "Not used yet",
  joined: "{joined} joined",
  ends: "Ends {time}",
  revoke: "Revoke",
  revokeQuestion: "Revoke this join code? It links no more computers. Those it linked stay linked.",
  waiting: "Waiting for you",
  sameWords: "Approve only if {name} shows the same three words:",
  request: "Link request from {name}",
  from: "from {address}",
  expires: "Expires {time}",
  replaces: "Approving it unlinks {name}, which linked from the same pluxy before.",
  approve: "Approve",
  decline: "Decline",
  pluxyVersion: "pluxy {version}",
  removed: "{name} is unlinked.",
  replaceKeys:
    "{name} was lent keys that keep working after it is gone. Replace them where they were made, so only you hold them:",
  dismiss: "Dismiss",
  noAccounts: "No provider yet. Add an account in {accounts} to see your tools' requests go to it.",
  accountsPlace: "Accounts",
});

export function DevicesPage() {
  usePageRefresh();
  const p = usePrivacy();
  const { toasts, api } = useKit();
  const state = useDevices();
  const traffic = useTraffic();
  const accounts = useLoad("accounts", api.accounts);
  useCoreEvents(["account.changed"], () => accounts.reload());
  const status = useLoad("status", api.status);
  const [address, setAddress] = useState(() => devicesAddress(location.hash));
  const [formAsked] = useState(() => linkFormAsked(location.hash));
  const [removed, setRemoved] = useState<DeviceRemoved>();
  const [notTold, setNotTold] = useState<string>();
  const [adding, setAdding] = useState(false);
  const addButton = useRef<HTMLButtonElement>(null);
  const list = useRef<HTMLDivElement>(null);
  const map = useRef<HTMLDivElement>(null);
  const opening = useRun(state.reload);
  useEffect(() => {
    if (/^#\/?settings\/devices/.test(location.hash))
      history.replaceState(null, "", location.hash.replace(/settings\/devices/, "devices"));
    if (formAsked) forgetLinkForm();
    const read = () => {
      if (/^#\/?devices([/?]|$)/.test(location.hash)) setAddress(devicesAddress(location.hash));
    };
    window.addEventListener("hashchange", read);
    return () => window.removeEventListener("hashchange", read);
  }, [formAsked]);

  const view = state.data;
  const linked = view?.link.state === "linked";
  const link = view?.link.state;
  const was = useRef<LinkStatus["state"] | undefined>(undefined);
  const focused = document.activeElement;
  useEffect(() => {
    const before = was.current;
    was.current = link;
    if (document.activeElement !== document.body) return;
    const node = (at: string) => map.current?.querySelector<HTMLElement>(at);
    if (linked && before !== undefined && before !== link) return node(`[data-node="${HOME}"]`)?.focus();
    if (!focused || focused.isConnected) return;
    const button = addButton.current?.getClientRects().length ? addButton.current : undefined;
    (button ?? node('[data-node="add"]') ?? node('[tabindex="0"]'))?.focus();
  });
  const network =
    view &&
    networkOf(
      {
        ...view,
        traffic,
        accounts: accounts.data?.accounts,
        version: status.data?.version,
      },
      p,
    );
  const accountRows = network ? ownAccounts(network).filter((r) => r.account?.source === "login") : [];
  const waiting = view?.link.state === "waiting";
  const alone = network?.computers.length === 1;
  const linking = view !== undefined && linkingNow(view.link);

  const go = (next: Partial<DevicesAddress>, how: "push" | "replace") => {
    const to = { ...address, ...next };
    setAddress(to);
    if (how === "push") location.hash = devicesHash(to);
    else history.replaceState(history.state, "", devicesHash(to));
  };
  const pick = (id: string | undefined) => go({ pick: id }, id === undefined ? "replace" : "push");
  const add = () => {
    if (!view) return;
    if (view.devices.codes) setAdding(true);
    else void opening.run(() => api.openLinking());
  };
  const onRemoved = (r: DeviceRemoved) => {
    go({ pick: undefined }, "replace");
    if (r.keys && r.keys.length > 0) return setRemoved(r);
    setRemoved(undefined);
    toasts?.show({ kind: "note", tone: "good", title: t("removed", { name: p.id(r.device.name) }) });
  };

  return (
    <>
      <PageHead
        title={t("title")}
        actions={
          view && !linked && !waiting && !linking ? (
            <Button variant="primary" icon="plus" buttonRef={addButton} onClick={add}>
              {t("addComputer")}
            </Button>
          ) : undefined
        }
      />
      <div class="devices">
        {removed && <RemovedNotice removed={removed} dismiss={() => setRemoved(undefined)} />}
        {notTold && (
          <NotToldNotice home={notTold} dismiss={() => setNotTold(undefined)} dismissLabel={t("dismiss")} />
        )}
        {opening.error && <Notice tone="danger">{opening.error}</Notice>}
        {!view || !network ? (
          <div class="devices-card">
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
          <>
            {view.link.ended && view.link.state === "none" && <EndedNotice ended={view.link.ended} />}
            {!adding && <RequestList devices={view.devices} rows={accountRows} reload={state.reload} />}
            <LinkingGroup devices={view.devices} reload={state.reload} />
            {waiting && <Waiting link={view.link} reload={state.reload} />}
            {linked && <HomeTrouble link={view.link} reload={state.reload} notTold={setNotTold} />}
            {linked && address.pick !== HERE && <LacksHere network={network} reload={state.reload} />}
            <div class="devices-split dsplit" data-open={address.pick !== undefined ? "" : undefined}>
              <div class="devices-overview dsplit-main" ref={map}>
                <Overview network={network} linked={linked} />
                <DevicesMap
                  network={network}
                  pick={address.pick}
                  onPick={pick}
                  onMore={() => {
                    go({ pick: undefined }, "replace");
                    list.current?.scrollIntoView?.({ block: "start" });
                    list.current?.querySelector<HTMLElement>("h2")?.focus({ preventScroll: true });
                  }}
                  onAdd={!linked && !waiting && !linking ? add : undefined}
                  alone={alone}
                />
                {network.providers.length === 0 && accounts.data ? (
                  <p class="dnet-caption">
                    {rich(t("noAccounts"), { accounts: <a href="#/accounts">{t("accountsPlace")}</a> })}
                  </p>
                ) : (
                  <p class="dnet-caption">{t("legend")}</p>
                )}
                {network.computers.length > MOST_ON_MAP && (
                  <div ref={list}>
                    <ComputerList
                      computers={network.computers}
                      filter={address.filter}
                      find={address.find}
                      pick={address.pick}
                      show={(change) => go(change, "replace")}
                      onPick={pick}
                    />
                  </div>
                )}
              </div>
              <Picked
                key={address.pick}
                pick={address.pick}
                network={network}
                view={view}
                since={traffic?.since}
                version={status.data?.version}
                reload={state.reload}
                removed={onRemoved}
                notTold={setNotTold}
                onPick={pick}
              />
            </div>
            {alone && !waiting && (
              <Alone
                link={view.link}
                formAsked={formAsked}
                takeLostFocus={was.current === "waiting"}
                reload={state.reload}
                notTold={setNotTold}
              />
            )}
          </>
        )}
        {view && adding && (
          <AddComputer
            devices={view.devices}
            rows={accountRows}
            os={view.link.os}
            reload={state.reload}
            close={() => setAdding(false)}
          >
            <RequestList devices={view.devices} rows={accountRows} reload={state.reload} />
          </AddComputer>
        )}
      </div>
    </>
  );
}

function LacksHere(props: { network: Network; reload: () => void }) {
  const here = props.network.computers.find((c) => c.id === HERE);
  if (!here) return null;
  return <MissingProviders name={here.shown} problem={here.problem} online reload={props.reload} />;
}

function Overview(props: { network: Network; linked: boolean }) {
  const { computers } = props.network;
  const online = computers.filter((c) => c.state === "online").length;
  const running = computers.reduce((sum, c) => sum + (c.traffic?.running.length ?? 0), 0);
  const requests = computers.reduce((sum, c) => sum + (c.traffic?.requests ?? 0), 0);
  return (
    <div class="devices-figures" data-part="devices-figures">
      {computers.length > 1 && (
        <span>
          {rich(t("onlineOf"), {
            online: <strong class="devices-count">{online}</strong>,
            count: computers.length,
          })}
        </span>
      )}
      <span data-running={running > 0 ? "" : undefined}>
        {rich(t("runningNow"), { count: <strong class="devices-count">{running}</strong> })}
      </span>
      <span>{rich(t("lastDay"), { count: <strong class="devices-count">{count(requests)}</strong> })}</span>
      <Info label={t("how")}>{t(props.linked ? "introLinked" : "intro")}</Info>
    </div>
  );
}

const ownAccounts = (network: Network): LentRow[] =>
  network.providers.flatMap((n) => n.accounts).filter(isOwnRow);

function Picked(props: {
  pick?: string;
  network: Network;
  view: DevicesView;
  since?: string;
  version?: string;
  reload: () => void;
  removed: (r: DeviceRemoved) => void;
  notTold: (home: string) => void;
  onPick: (id: string | undefined) => void;
}) {
  const { network, view } = props;
  const close = () => props.onPick(undefined);
  const provider = pickedProvider(props.pick);
  const node = network.providers.find((n) => n.id === provider);
  if (node) return <ProviderPanel node={node} network={network} pick={props.onPick} close={close} />;
  const computer = network.computers.find((c) => c.id === props.pick);
  if (!computer) return null;
  if (computer.id === HOME)
    return (
      <HomePanel
        computer={computer}
        link={view.link}
        reload={props.reload}
        notTold={props.notTold}
        close={close}
      />
    );
  return (
    <ComputerPanel
      computer={computer}
      network={network}
      rows={ownAccounts(network).filter((r) => r.lent)}
      homeVersion={view.link.state === "linked" ? view.link.home?.version : props.version}
      since={props.since}
      hereFilter={view.link.core_id}
      reload={props.reload}
      removed={props.removed}
      close={close}
    />
  );
}

function Alone(props: {
  link: LinkStatus;
  formAsked: boolean;
  takeLostFocus: boolean;
  reload: () => void;
  notTold: (home: string) => void;
}) {
  return (
    <div class="devices-alone">
      <SettingGroup title={t("other")}>
        <LinkToHome
          startOpen={props.formAsked}
          takeLostFocus={props.takeLostFocus}
          name={t("becomeDevice")}
          about={t("becomeDeviceAbout")}
          link={props.link}
          reload={props.reload}
        />
      </SettingGroup>
      <MakeHomeRow reload={props.reload} notTold={props.notTold} />
    </div>
  );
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

function LinkingGroup(props: { devices: DevicesReply; reload: () => void }) {
  const { api, host } = useKit();
  const { error, run } = useRun(props.reload);
  const linking = props.devices.linking;
  const codes = props.devices.codes ?? [];
  const address = linkAddress(host.address, props.devices);
  if (!linking.open && codes.length === 0) return null;
  return (
    <SettingGroup title={t("linking")}>
      {linking.open && linking.until && (
        <div class="setting-piece devices-open">
          <div class="devices-open-head">
            <StateChip tone="good">{t("taking")}</StateChip>
            <span class="devices-muted">{rich(t("closes"), { time: <Time value={linking.until} /> })}</span>
            <span class="devices-spacer" />
            <Button onClick={() => run(() => api.closeLinking())}>
              {codes.length > 0 ? t("stopWithCodes", { count: codes.length }) : t("stop")}
            </Button>
          </div>
          {codes.length > 0 ? (
            <WithoutCode address={address} reload={props.reload} />
          ) : (
            <LinkHowTo address={address} reload={props.reload} />
          )}
          {error && <Notice tone="danger">{error}</Notice>}
        </div>
      )}
      {codes.map((code) => (
        <JoinCodeRow key={code.id} code={code} reload={props.reload} />
      ))}
    </SettingGroup>
  );
}

function JoinCodeRow(props: { code: JoinCode; reload: () => void }) {
  const { api } = useKit();
  const { error, run } = useRun(props.reload);
  const { code } = props;
  return (
    <div class="setting-piece devices-device">
      <div class="devices-device-main">
        <div class="devices-device-head">
          <Icon name="key" />
          <span class="devices-name">{t("joinCode", { count: code.computers })}</span>
        </div>
        <Meta
          parts={[
            ["joined", code.joined === 0 ? t("notUsed") : t("joined", { joined: code.joined })],
            ["ends", rich(t("ends"), { time: <Time value={code.expires_at} /> })],
            ["accounts", accessSummary(code.limited_to)],
            ["id", <code class="mono">{code.id}</code>],
          ]}
        />
        {error && <Notice tone="danger">{error}</Notice>}
      </div>
      <div class="devices-actions">
        <ConfirmButton
          question={t("revokeQuestion")}
          onConfirm={() => run(() => api.revokeJoinCode(code.id))}
        >
          {t("revoke")}
        </ConfirmButton>
      </div>
    </div>
  );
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

function RequestList(props: { devices: DevicesReply; rows: readonly LentRow[]; reload: () => void }) {
  const { devices, requests } = props.devices;
  if (requests.length === 0) return null;
  return (
    <SettingGroup title={t("waiting")}>
      {requests.map((r) => (
        <RequestRow
          key={r.id}
          request={r}
          limit={devices.find((d) => d.id === r.core_id)?.limited_to}
          rows={props.rows}
          reload={props.reload}
        />
      ))}
    </SettingGroup>
  );
}

function RequestRow(props: {
  request: LinkRequest;
  limit?: string[];
  rows: readonly LentRow[];
  reload: () => void;
}) {
  const { api } = useKit();
  const p = usePrivacy();
  const { request: r, rows } = props;
  const [picked, setPicked] = useState<string[] | null>();
  const known = new Set([...rows.map((row) => row.id), ...(props.limit ?? [])]);
  const chosen = picked?.filter((id) => known.has(id)) ?? picked;
  const name = p.id(r.name);
  const { error, run } = useRun(props.reload);
  return (
    <article class="setting-piece devices-request" aria-label={t("request", { name })}>
      <div class="devices-request-main">
        <span class="devices-name">{name}</span>
        <Meta
          parts={[
            ["os", osName(r.os)],
            ["version", r.version && t("pluxyVersion", { version: r.version })],
            ["address", r.address && t("from", { address: p.text(r.address, [r.name]) })],
            ["expires", rich(t("expires"), { time: <Time value={r.expires_at} /> })],
          ]}
        />
        <span>{t("sameWords", { name })}</span>
        <span class="devices-match">{r.match}</span>
        {r.replaces && <Notice tone="warn">{t("replaces", { name: p.id(r.replaces) })}</Notice>}
        {rows.length > 0 && (
          <Section title={accessTitle()}>
            <AccountChoice
              rows={rows}
              limit={chosen === undefined ? props.limit : (chosen ?? undefined)}
              busy={false}
              onChange={setPicked}
            />
          </Section>
        )}
        {error && <Notice tone="danger">{error}</Notice>}
      </div>
      <div class="devices-actions">
        <Button variant="primary" onClick={() => run(() => api.approveRequest(r.id, chosen))}>
          {t("approve")}
        </Button>
        <Button onClick={() => run(() => api.declineRequest(r.id))}>{t("decline")}</Button>
      </div>
    </article>
  );
}

function RemovedNotice(props: { removed: DeviceRemoved; dismiss: () => void }) {
  const p = usePrivacy();
  const keys = props.removed.keys ?? [];
  return (
    <div class="notice devices-removed" data-tone="warn" role="alert">
      <div class="devices-removed-text">
        <span>{t("replaceKeys", { name: p.id(props.removed.device.name) })}</span>
        <ul class="devices-keys">
          {keys.map((k) => (
            <li key={k.id}>
              <a href={accountHref(k.id)}>{p.id(k.name || k.id)}</a>
              {k.why && <span class="devices-muted"> · {p.text(k.why, [k.name, k.id])}</span>}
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

export const devicesPage = (): PageDef => ({
  id: "devices",
  title: t("title"),
  render: () => <DevicesPage />,
});
