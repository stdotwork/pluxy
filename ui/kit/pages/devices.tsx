import { useEffect, useRef, useState } from "preact/hooks";
import { runningExtensions } from "../api";
import type { DeviceRemoved, DevicesReply, HomeComputers, JoinCode, LinkStatus } from "../api/devices";
import { Button, SegmentedControl, StateChip } from "../base";
import { Info } from "../base/info";
import { forgetLinkForm, linkFormAsked } from "../homeLink";
import { Icon } from "../icons";
import { Kept } from "../kept";
import { accountHref, StatePane } from "../parts";
import { usePrivacy } from "../privacy";
import { usePageRefresh } from "../refresh";
import { scrollParent } from "../scroll";
import { rich, strings } from "../strings";
import { clockText, parseTime } from "../time";
import { ConfirmButton, Notice, PageHead, Time, useCoreEvents, useKit, useLoad } from "../ui";
import { AddComputer, LinkHowTo, WithoutCode } from "./addComputer";
import {
  type ComputerFilter,
  type DevicesAddress,
  HERE,
  HOME,
  isOwnRow,
  type Network,
  networkOf,
  passes,
  pickedProvider,
} from "./computers";
import { accessSummary } from "./deviceAccess";
import { DeviceGroups } from "./deviceGroups";
import { EndedNotice, HomePanel, HomeTrouble, LinkToHome, NotToldNotice, Waiting } from "./deviceLink";
import { ComputerPanel, Day, ProviderPanel, Running } from "./devicePanel";
import { Meta, useRun } from "./deviceParts";
import { MissingProviders } from "./deviceProviders";
import { DeviceSharing } from "./deviceSharing";
import { isHome, type LentRow, linkAddress, linkingNow, sharingRows } from "./devices.helpers";
import { ComputerList, listComputers } from "./devicesList";
import { DevicesMap } from "./devicesMap";
import { useDevicesVisit } from "./devicesVisit";
import { DeviceUpdates, UpdatePermission, UpdateScope } from "./deviceUpdates";
import { GuestAccess } from "./guestAccess";
import { groupAccounts } from "./home.helpers";
import { BecomeHome, HomeCare, MoveHome, type NextCode, SignInAgain, StillHere } from "./homeFlow";
import { count } from "./hourly";
import { LinkedEmpty } from "./linkedEmpty";
import { LinkRequests } from "./linkRequests";
import { SettingGroup } from "./settingGroup";
import { pageTitle } from "./titles";
import { useApprovals } from "./useApprovals";
import { type DevicesView, linkSession, useDevices, useSiblings, useTraffic } from "./useComputers";

const t = strings("devices", {
  moveToNew: "Use the new home",
  keepHome: "Keep this home",
  keepQuestion:
    "Is this the only home? If another computer is renewing these sign-ins, continuing here can sign you out on both.",
  intro:
    "Your home keeps the sign-ins and lends them to your other computers. Each computer sends its requests straight to the providers.",
  how: "How it works",
  view: "Device view",
  map: "Map",
  list: "List",
  sharing: "Sharing",
  backSharing: "Back to sharing",
  backList: "Back to the list",
  backMap: "Back to the map",
  introLinked:
    "Your home keeps the sign-ins and lends them to this computer. Your tools here send their requests straight to the providers.",
  onlineOf: "{online} of {count} computers online",
  stale: "Connection status unavailable. Showing the last known computers.",
  runningNow: "{count} running now",
  recent: { one: "{total} recent request", other: "{total} recent requests" },
  since: { one: "{total} request since {time}", other: "{total} requests since {time}" },
  unavailable: "Activity unavailable",
  unknown: "{count} unknown",
  connecting: "{count} connecting",
  atHome: "Recorded by this home for itself and its linked computers.",
  combined: "This computer can count requests from before linking. Other counts come from home.",
  hereOnly: "Activity shows this computer only.",
  homeOnly: "Your home reports on the other computers. Activity on this computer is unavailable.",
  incomplete: "Some computers have no activity data.",
  lastUpdate: "Last update from home {time}.",
  checkAgain: "Refresh to check for an update.",
  catchesUp: "Offline computers may have more requests to report.",
  offline: "{count} offline",
  never: "{count} not connected yet",
  attention: { one: "1 needs attention", other: "{count} need attention" },
  failures: { one: "1 computer with failures", other: "{count} computers with failures" },
  other: "Do you already use pluxy on another computer?",
  loading: "Reading devices…",
  failed: "Could not read this pluxy's devices",
  tryAgain: "Try again",
  becomeDevice: "Use its accounts here",
  becomeDeviceAbout:
    "No need to sign in again. This computer sends requests straight to providers and usage records to your home.",
  addComputer: "Add a computer",
  guests: "Guest access",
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
  removed: "Unlinked {name} here.",
  offlineRemoved:
    "Unlinked {name} here. It was offline and may keep using shared accounts until it contacts this home.",
  replaceKeys:
    "{name} was lent keys that keep working after it is gone. Replace them where they were made, so only you hold them:",
  dismiss: "Dismiss",
  limited: "Your home gives this computer only chosen accounts, so it does not show it your other computers.",
  olderHome: "Update pluxy on your home to see your other computers here too.",
  noAccounts: "No provider yet. Add an account in {accounts} to see your tools' requests go to it.",
  accountsPlace: "Accounts",
});

export function DevicesPage() {
  usePageRefresh();
  const p = usePrivacy();
  const { toasts, api } = useKit();
  const state = useDevices();
  const { traffic, loading: loadingTraffic } = useTraffic(
    state.phase === "ready" ? state.data?.devices.devices : undefined,
  );
  const accounts = useLoad("accounts", api.accounts);
  const stale = state.phase === "failed";
  const previewFailed = stale || accounts.phase === "failed";
  const previewLoading = state.loading || accounts.loading;
  const [recovering, setRecovering] = useState(false);
  useEffect(() => {
    if (previewFailed || !previewLoading) setRecovering(previewFailed);
  }, [previewFailed, previewLoading]);
  useCoreEvents(["account.changed"], () => accounts.reload());
  const status = useLoad("status", api.status);
  const { address, go, close, returning } = useDevicesVisit(state.data?.link, p.on);
  const [formAsked] = useState(() => linkFormAsked(location.hash));
  const [removed, setRemoved] = useState<DeviceRemoved>();
  const [notTold, setNotTold] = useState<string>();
  const [guests, setGuests] = useState(false);
  const [adding, setAdding] = useState<Partial<NextCode>>();
  const [flow, setFlow] = useState<"move" | "restore" | "become">();
  const addButton = useRef<HTMLButtonElement>(null);
  const showList = address.view === "list";
  const restore = useRef(true);
  const canShare = state.data?.link.state === "none" && state.data.devices.devices.length > 0;
  const showSharing = canShare && address.view === "sharing";
  const showMap = !showList && !showSharing;
  const focusList = useRef(false);
  const previousPick = useRef<string | undefined>(undefined);
  const map = useRef<HTMLDivElement>(null);
  const opening = useRun(state.reload);
  useEffect(() => {
    if (/^#\/?settings\/devices/.test(location.hash))
      history.replaceState(history.state, "", location.hash.replace(/settings\/devices/, "devices"));
    if (formAsked) forgetLinkForm();
  }, [formAsked]);

  const saved = state.data;
  const approvals = useApprovals(saved?.devices.requests, accounts.data?.accounts);
  const view =
    stale && saved?.link.state === "linked"
      ? {
          ...saved,
          link: {
            ...saved.link,
            connection: undefined,
            since: undefined,
            usage_pending: undefined,
            routing_sync: undefined,
          },
        }
      : saved;
  const linked = view?.link.state === "linked";
  const session = view && linkSession(view.link);
  const siblings = useSiblings(session, view?.link.connection);
  const link = view?.link.state;
  const was = useRef<LinkStatus["state"] | undefined>(undefined);
  const focused = document.activeElement;
  const inPane = focused?.closest?.(".dpane");
  useEffect(() => {
    const last = previousPick.current;
    const pane = map.current?.parentElement?.querySelector<HTMLElement>(":scope > .dpane");
    const waitingForRows =
      (showSharing && !accounts.data && accounts.loading) ||
      (showList &&
        !traffic &&
        loadingTraffic &&
        (address.filter === "failed" || address.filter === "running"));
    if (pane || !waitingForRows) previousPick.current = pane ? address.pick : undefined;
    if (focusList.current && showList) {
      focusList.current = false;
      map.current?.querySelector<HTMLElement>(".dlist-head h2")?.focus();
    }
    const before = was.current;
    was.current = link;
    const fromAccount =
      showSharing && address.accountTop !== undefined && map.current?.getClientRects().length;
    if (pane && !fromAccount && last !== address.pick && !pane.contains(document.activeElement)) {
      pane.focus({ preventScroll: true });
      if (!showMap) pane.scrollIntoView?.({ block: "nearest" });
    }
    const node = (at: string) => map.current?.querySelector<HTMLElement>(at);
    const active = document.activeElement;
    if (restore.current && view && !waitingForRows) {
      restore.current = false;
      const free = active === document.body || active?.tagName === "H1";
      if (returning && free && !showMap && (fromAccount || (!last && !address.pick))) {
        const top = address.accountTop;
        const target =
          node(top === undefined ? ".dlist input[type=search]" : ".dshare header a") ??
          node(".dshare [role=combobox]");
        if (target) {
          target.focus({ preventScroll: true });
          if (top !== undefined) scrollParent(target)?.scrollBy(0, target.getBoundingClientRect().top - top);
          target.scrollIntoView({ block: "nearest" });
          if (top !== undefined) go({}, "replace");
          return;
        }
      }
    }
    if (active !== document.body || waitingForRows) return;
    if (linked && before !== undefined && before !== link) return node(`[data-node="${HOME}"]`)?.focus();
    if (!showMap && last && !address.pick) {
      const row = node(`[data-computer="${CSS.escape(last)}"]`);
      return (row ?? node(".dlist-head h2"))?.focus();
    }
    if (!focused || focused.isConnected) return;
    if (pane && inPane) return pane.focus({ preventScroll: true });
    if (!showMap) return node(".dlist-head h2")?.focus();
    const button = addButton.current?.getClientRects().length ? addButton.current : undefined;
    (button ?? node('[data-node="add"]') ?? node('[tabindex="0"]'))?.focus();
  });
  const network =
    view &&
    networkOf(
      {
        ...view,
        staleDevices: stale,
        traffic,
        siblings,
        accounts: accounts.data?.accounts,
        version: status.data?.version,
      },
      p,
    );
  const list =
    showList && network ? listComputers(network.computers, address.filter, address.find, p) : undefined;
  let ready: number | undefined;
  if (
    address.pick === HOME &&
    accounts.phase === "ready" &&
    status.phase === "ready" &&
    accounts.data &&
    status.data
  )
    ready = status.data.safe_mode
      ? 0
      : groupAccounts(accounts.data.accounts ?? [], runningExtensions(status.data)).counts.serving;
  const { accessRows, accountRows } = sharingRows(view?.devices.accounts, accounts.data?.accounts);
  const requests = view && !stale && accounts.phase === "ready" && (
    <LinkRequests
      devices={view.devices}
      approvals={approvals}
      rows={accountRows}
      reload={state.reload}
      follow={!adding}
    />
  );
  const fromHome = network?.providers.flatMap((n) => n.accounts).filter((row) => !isOwnRow(row)) ?? [];
  const waiting = view?.link.state === "waiting";
  const alone = network?.computers.length === 1;
  const retry = !!view?.link.attempt?.ended_at;
  const join = view && alone && !waiting && (
    <Alone
      key="join"
      link={view.link}
      formAsked={formAsked}
      takeLostFocus={was.current === "waiting"}
      reload={state.reload}
    />
  );
  const linking = view !== undefined && linkingNow(view.link);

  const beside =
    adding !== undefined ||
    (!stale &&
      address.pick === undefined &&
      view !== undefined &&
      view.devices.requests.length + (view.devices.codes?.length ?? 0) + (view.devices.linking.open ? 1 : 0) >
        0);

  const pick = (id: string | undefined) => {
    if (!id) return close();
    go({ pick: id }, address.pick ? "replace" : "push");
  };
  const show = (filter: ComputerFilter) => {
    const matches = network?.computers.filter((c) => passes(c, filter));
    if (filter !== "all" && matches?.length === 1) return pick(matches[0]?.id);
    focusList.current = true;
    go({ view: "list", pick: undefined, filter, find: "" }, address.pick ? "replace" : "push");
  };
  const switchView = (view: DevicesAddress["view"], sharing = address.sharing) =>
    go(
      {
        view,
        sharing,
        pick:
          pickedProvider(address.pick) || (view === "sharing" && address.pick === HERE)
            ? undefined
            : address.pick,
      },
      "replace",
    );
  const add = () => {
    if (!view) return;
    if (view.devices.codes) setAdding({});
    else void opening.run(() => api.openLinking());
  };
  const onRemoved = (r: DeviceRemoved) => {
    go({ pick: undefined }, "replace");
    if (!r.device.online || r.keys?.length) return setRemoved(r);
    setRemoved(undefined);
    toasts?.show({ kind: "note", tone: "good", title: t("removed", { name: p.id(r.device.name) }) });
  };

  return (
    <UpdateScope devices={view?.devices.devices} computers={network?.computers} rows={list?.rows}>
      <PageHead
        title={pageTitle("devices")}
        actions={
          view && !stale && !linked && !waiting && !linking ? (
            <>
              <Button onClick={() => setGuests(true)}>{t("guests")}</Button>
              <Button variant="primary" icon="plus" buttonRef={addButton} onClick={add}>
                {t("addComputer")}
              </Button>
            </>
          ) : undefined
        }
      />
      {(guests || address.guest) && view && !linked && (
        <GuestAccess
          title={t("guests")}
          devices={view.devices}
          accounts={accounts.data?.accounts ?? []}
          returnTo={address.guest}
          onUsage={(guest) => go({ guest }, "replace")}
          close={() => {
            setGuests(false);
            if (address.guest) go({ guest: undefined }, "replace");
          }}
        />
      )}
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
            {!stale && !linked && view.devices.renewal_pause && (
              <section class="devices-away" role="alert">
                <div class="devices-away-text">
                  <h2>
                    {p.text(
                      view.devices.renewal_pause,
                      view.devices.devices.map((d) => d.name),
                    )}
                  </h2>
                </div>
                <div class="actions">
                  <Button variant="primary" onClick={() => setFlow("move")}>
                    {t("moveToNew")}
                  </Button>
                  <ConfirmButton question={t("keepQuestion")} onConfirm={() => opening.run(api.keepHome)}>
                    {t("keepHome")}
                  </ConfirmButton>
                </div>
              </section>
            )}
            {view.link.ended && view.link.state === "none" && !isHome(view.devices) && (
              <EndedNotice ended={view.link.ended} />
            )}
            {waiting && <Waiting link={view.link} reload={state.reload} />}
            {linked && (
              <HomeTrouble
                key={session}
                link={view.link}
                reload={state.reload}
                makeHome={() => setFlow("become")}
              />
            )}
            {linked && <StillHere link={view.link} />}
            {!linked && !adding && <SignInAgain />}
            {linked && address.pick !== HERE && <LacksHere network={network} reload={state.reload} />}
            {retry && join}
            <div class="devices-row" data-beside={beside ? "" : undefined}>
              <div class="devices-split dsplit" data-open={address.pick !== undefined ? "" : undefined}>
                <div
                  class="devices-overview dsplit-main"
                  ref={map}
                  onFocusOut={(e) => {
                    const main = e.currentTarget;
                    if (e.relatedTarget || main.getClientRects().length) return;
                    main.parentElement?.querySelector<HTMLElement>(":scope > .dpane")?.focus();
                  }}
                >
                  <div class="devices-toolbar">
                    <div data-part="devices-figures">
                      <Overview network={network} linked={linked} show={showMap ? show : undefined} />
                      {!stale && !alone && (
                        <ActivityScope computers={network.computers} link={view.link} siblings={siblings} />
                      )}
                    </div>
                    {(!alone || showList) && (
                      <SegmentedControl
                        label={t("view")}
                        value={showMap ? "map" : address.view}
                        choices={[
                          { value: "map", label: t("map"), mark: "devices" },
                          { value: "list", label: t("list"), mark: "list" },
                          ...(canShare
                            ? [{ value: "sharing", label: t("sharing"), mark: "share" } as const]
                            : []),
                        ]}
                        onChange={switchView}
                      />
                    )}
                  </div>
                  <div class="device-shortcuts">
                    {showMap && <MapActions network={network} show={show} />}
                  </div>
                  {stale ? null : linked ? (
                    <UpdatePermission link={view.link} reload={state.reload} />
                  ) : (
                    !showList && (
                      <DeviceUpdates computers={network.computers} reload={state.reload} pick={pick} />
                    )
                  )}
                  {showSharing ? (
                    <Kept by={[view, stale, previewFailed, accounts.data, p, address]}>
                      {() => (
                        <DeviceSharing
                          accounts={accounts.data?.accounts}
                          devices={view.devices}
                          computers={network.computers}
                          stale={previewFailed}
                          view={address.sharing}
                          show={(sharing, accountTop) => go({ sharing, accountTop }, "replace")}
                          pick={address.pick}
                          onPick={pick}
                        />
                      )}
                    </Kept>
                  ) : list ? (
                    <ComputerList
                      list={list}
                      reload={!linked && !stale ? state.reload : undefined}
                      pick={address.pick}
                      show={(change) => {
                        const selected = network.computers.find((c) => c.id === address.pick);
                        const keep =
                          selected &&
                          passes(selected, change.filter ?? address.filter, change.find ?? address.find, p);
                        if (keep) go(change, "replace");
                        else close(change);
                      }}
                      onPick={pick}
                    />
                  ) : (
                    <DevicesMap
                      network={network}
                      pick={address.pick}
                      onPick={pick}
                      onMore={() => show("all")}
                      onAdd={!stale && !linked && !waiting && !linking ? add : undefined}
                      alone={alone}
                    />
                  )}
                  {linked && accounts.phase === "ready" && accounts.data?.accounts.length === 0 && (
                    <LinkedEmpty link={view.link} caption />
                  )}
                  {!linked && !showSharing && network.providers.length === 0 && accounts.data && (
                    <p class="dnet-caption">
                      {rich(t("noAccounts"), { accounts: <a href="#/accounts">{t("accountsPlace")}</a> })}
                    </p>
                  )}
                  {siblings?.why === "limited" && <p class="dnet-caption">{t("limited")}</p>}
                  {siblings?.why === "older_home" && <p class="dnet-caption">{t("olderHome")}</p>}
                  {!linked && (
                    <DeviceGroups
                      revisions={view.devices.group_revisions}
                      checkAccess={view.devices.group_access_revisions}
                      retryPreview={
                        previewFailed
                          ? () => {
                              state.reload();
                              accounts.reload();
                            }
                          : recovering && previewLoading
                            ? "pending"
                            : undefined
                      }
                      computers={network.computers}
                      rows={accessRows}
                      reload={state.reload}
                    />
                  )}
                </div>
                <Picked
                  sharing={
                    showSharing && !previewFailed && address.sharing.comparePage === undefined
                      ? address.sharing.account
                      : undefined
                  }
                  rows={accessRows}
                  back={t(showSharing ? "backSharing" : showList ? "backList" : "backMap")}
                  onSharing={(account) => switchView("sharing", { account, filter: "all", search: "" })}
                  key={`${address.pick}:${session}`}
                  ready={ready}
                  pick={address.pick}
                  network={network}
                  view={view}
                  version={status.data?.version}
                  reload={state.reload}
                  removed={onRemoved}
                  notTold={setNotTold}
                  makeHome={() => setFlow("become")}
                  onPick={pick}
                />
              </div>
              {adding ? (
                <AddComputer
                  devices={view.devices}
                  rows={accountRows}
                  os={view.link.os}
                  reload={state.reload}
                  close={() => setAdding(undefined)}
                  start={adding.start}
                  how={adding.how}
                  title={adding.title}
                >
                  {requests}
                </AddComputer>
              ) : (
                !stale && (
                  <div class="devices-side devices-incoming">
                    {requests}
                    <LinkingGroup devices={view.devices} reload={state.reload} />
                  </div>
                )
              )}
            </div>
            {!retry && join}
            {!stale && !linked && !waiting && (
              <HomeCare
                signIns={accountRows.length}
                folder={view.devices.sign_ins_folder}
                alone={alone}
                open={setFlow}
              />
            )}
          </>
        )}
        {view && flow === "move" && (
          <MoveHome
            link={view.link}
            devices={view.devices}
            signIns={accountRows.length}
            reload={state.reload}
            close={() => setFlow(undefined)}
          />
        )}
        {view && (flow === "become" || flow === "restore") && (
          <BecomeHome
            link={view.link}
            devices={view.devices}
            fromHome={fromHome}
            others={siblings?.computers.length ? siblings.computers.filter((c) => !c.home).length : undefined}
            reload={state.reload}
            close={() => setFlow(undefined)}
            next={setAdding}
          />
        )}
      </div>
    </UpdateScope>
  );
}

function LacksHere(props: { network: Network; reload: () => void }) {
  const here = props.network.computers.find((c) => c.id === HERE);
  if (!here) return null;
  return <MissingProviders name={here.shown} problem={here.problem} online reload={props.reload} />;
}

function MapActions(props: { network: Network; show: (filter: ComputerFilter) => void }) {
  const computers = props.network.computers;
  return (["offline", "never", "attention", "failed"] as const).map((filter) => {
    const matches = computers.filter((c) => passes(c, filter));
    if (!matches.length) return null;
    return (
      <Button key={filter} size="small" onClick={() => props.show(filter)}>
        {t(filter === "failed" ? "failures" : filter, { count: matches.length })}
        {matches.length === 1 && <span> · {matches[0]?.shown}</span>}
        <Icon name="chevron" size={13} />
      </Button>
    );
  });
}

function ActivityScope(props: {
  computers: Network["computers"];
  link: LinkStatus;
  siblings?: HomeComputers;
}) {
  const { computers, link, siblings } = props;
  const linked = link.state === "linked";
  const local = computers.some((c) => c.here && c.traffic);
  const others = computers.some((c) => !c.here && c.traffic);
  if (linked && !others) {
    const checkAgain = link.connection === "online" && siblings?.why === "away";
    if (!local && !siblings?.at && !checkAgain) return null;
    return (
      <p class="dnet-caption">
        {local && t("hereOnly")}{" "}
        {siblings?.at && rich(t("lastUpdate"), { time: <Time value={siblings.at} /> })}{" "}
        {checkAgain && t("checkAgain")}
      </p>
    );
  }
  if (!local && !others) return null;
  const missing = computers.some((c) => !c.traffic && (!linked || !c.here));
  const offline = computers.some((c) => c.state === "offline");
  return (
    <p class="dnet-caption">
      {t(!linked ? "atHome" : local ? "combined" : "homeOnly")} {missing && t("incomplete")}{" "}
      {offline && t("catchesUp")}
    </p>
  );
}

function Overview(props: { network: Network; linked: boolean; show?: (filter: ComputerFilter) => void }) {
  const { computers } = props.network;
  const online = computers.filter((c) => c.state === "online").length;
  const unknown = computers.filter((c) => c.state === "unknown").length;
  if (unknown === computers.length)
    return (
      <div class="devices-figures" role="status">
        {t("stale")}
      </div>
    );
  const connecting = computers.filter((c) => c.state === "connecting").length;
  const running = computers.reduce((sum, c) => sum + (c.traffic?.running.length ?? 0), 0);
  const runningNow = rich(t("runningNow"), { count: <strong class="devices-count">{running}</strong> });
  const history = computers.filter((c) => c.traffic);
  const start = history[0]?.trafficSince;
  const since = history.every((c) => c.trafficSince === start) && parseTime(start);
  const requests = computers.reduce((sum, c) => sum + (c.traffic?.requests ?? 0), 0);
  return (
    <div class="devices-figures">
      {computers.length > 1 && (
        <span>
          {rich(t("onlineOf"), {
            online: <strong class="devices-count">{online}</strong>,
            count: computers.length,
          })}
        </span>
      )}
      {unknown > 0 && <span>{t("unknown", { count: unknown })}</span>}
      {connecting > 0 && <span>{t("connecting", { count: connecting })}</span>}
      {history.length ? (
        <>
          <span data-running={running > 0 ? "" : undefined}>
            {running && props.show ? (
              <button class="device-running" type="button" onClick={() => props.show?.("running")}>
                {runningNow}
                <Icon name="chevron" size={13} />
              </button>
            ) : (
              runningNow
            )}
          </span>
          <span>
            {rich(t(since ? "since" : "recent", { count: requests }), {
              time: since && clockText(since, Date.now()),
              total: <strong class="devices-count">{count(requests)}</strong>,
            })}
          </span>
        </>
      ) : (
        <span>{t("unavailable")}</span>
      )}
      <Info label={t("how")}>{t(props.linked ? "introLinked" : "intro")}</Info>
    </div>
  );
}

function Picked(props: {
  sharing?: string;
  onSharing: (id: string) => void;
  rows: LentRow[];
  back: string;
  pick?: string;
  network: Network;
  view: DevicesView;
  ready?: number;
  version?: string;
  reload: () => void;
  removed: (r: DeviceRemoved) => void;
  notTold: (home: string) => void;
  makeHome: () => void;
  onPick: (id: string | undefined) => void;
}) {
  const { network, view } = props;
  const close = () => props.onPick(undefined);
  const provider = pickedProvider(props.pick);
  const node = network.providers.find((n) => n.id === provider);
  if (node)
    return (
      <ProviderPanel
        node={node}
        onSharing={props.onSharing}
        back={props.back}
        network={network}
        hereFilter={view.link.core_id}
        pick={props.onPick}
        close={close}
      />
    );
  const computer = network.computers.find((c) => c.id === props.pick);
  if (!computer) return null;
  if (computer.id === HOME)
    return (
      <HomePanel
        ready={props.ready}
        back={props.back}
        computer={computer}
        link={view.link}
        reload={props.reload}
        notTold={props.notTold}
        makeHome={props.makeHome}
        close={close}
      >
        {computer.traffic && (
          <>
            <Running computer={computer} told />
            <Day computer={computer} />
          </>
        )}
      </HomePanel>
    );
  return (
    <ComputerPanel
      sharing={
        props.sharing && computer.device
          ? props.rows.find((r) => r.id === props.sharing && r.account?.source === "login")
          : undefined
      }
      back={props.back}
      computer={computer}
      network={network}
      rows={props.rows}
      homeVersion={view.link.state === "linked" ? view.link.home?.version : props.version}
      hereFilter={view.link.core_id}
      pick={props.onPick}
      reload={props.reload}
      removed={props.removed}
      close={close}
    />
  );
}

function Alone(props: { link: LinkStatus; formAsked: boolean; takeLostFocus: boolean; reload: () => void }) {
  return (
    <div class="devices-alone">
      <SettingGroup title={t("other")}>
        <LinkToHome
          startOpen={props.formAsked || props.link.ended?.moved_to !== undefined}
          takeLostFocus={props.takeLostFocus}
          name={t("becomeDevice")}
          about={t("becomeDeviceAbout")}
          link={props.link}
          reload={props.reload}
        />
      </SettingGroup>
    </div>
  );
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

function RemovedNotice(props: { removed: DeviceRemoved; dismiss: () => void }) {
  const p = usePrivacy();
  const name = p.id(props.removed.device.name);
  const keys = props.removed.keys ?? [];
  return (
    <div class="notice devices-removed" data-tone="warn" role="alert">
      <div class="devices-removed-text">
        {!props.removed.device.online && <div>{t("offlineRemoved", { name })}</div>}
        {keys.length > 0 && (
          <>
            <span>{t("replaceKeys", { name })}</span>
            <ul class="devices-keys">
              {keys.map((k) => (
                <li key={k.id}>
                  <a href={accountHref(k.id)}>{p.id(k.name || k.id)}</a>
                  {k.why && <span class="devices-muted"> · {p.text(k.why, [k.name, k.id])}</span>}
                </li>
              ))}
            </ul>
          </>
        )}
      </div>
      <Button variant="ghost" onClick={props.dismiss}>
        {t("dismiss")}
      </Button>
    </div>
  );
}
