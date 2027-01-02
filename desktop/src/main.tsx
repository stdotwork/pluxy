import { listen } from "@tauri-apps/api/event";
import { render } from "preact";
import { useCallback, useEffect, useMemo, useRef, useState } from "preact/hooks";
import { api, type SetupClient } from "../../ui/kit/api";
import type { Reply } from "../../ui/kit/host";
import { corePages } from "../../ui/kit/pages/core";
import { forgetWindows } from "../../ui/kit/parts/hooks";
import { PrivacyContext, PrivacyState, privacyMasks, usePrivacyOn } from "../../ui/kit/privacy";
import { type PageDef, Shell } from "../../ui/kit/shell";
import { ThemeState } from "../../ui/kit/theme/state";
import { KitContext } from "../../ui/kit/ui";
import atelier from "../../ui/themes/atelier.json";
import defaultTheme from "../../ui/themes/default.json";
import midnight from "../../ui/themes/midnight.json";
import paper from "../../ui/themes/paper.json";
import terminal from "../../ui/themes/terminal.json";
import { agentPages, listsTools, setupOffersNeeded } from "./agentPages";
import { useReportAppearance } from "./appearance";
import { readExtraTools } from "./clientPage";
import { ConnectionPage } from "./connection";
import { displayAddress, hostOf, WHERE } from "./connectionCopy";
import { CoreSwitcher, HomeReport } from "./coreSwitcher";
import { type DeviceCatalog, type DeviceRegistry, device, newest } from "./device";
import { DevicePage, devicePage } from "./devicePage";
import { FirstLaunch, NotRunning } from "./firstLaunch";
import { connectionMenu, connectionStatus, viewsOf } from "./frameStatus";
import {
  appHost,
  backgroundGet,
  type Connection,
  connectionGet,
  privacyGet,
  privacySet,
  refreshKind,
  reply,
  usable,
} from "./host";
import { launcherPage } from "./launcherPage";
import { NativeExtensionPage } from "./nativePage";
import { RemoveRow } from "./removal";
import {
  createKeepRunningStore,
  createStartupStore,
  KeepRunningRow,
  KeepRunningStoreContext,
  StartupStoreContext,
} from "./startup";
import { TailscaleSetup } from "./tailscaleSetup";
import { toolHooks } from "./toolHooks";
import { type ReleaseView, updatesPage } from "./updates";
import { UPDATES, VersionActions } from "./versionActions";
import { AppRows, ClosePrompt } from "./window";

const appVersion = () => reply<ReleaseView>("release_get").then((r) => r.body?.app.installed ?? undefined);

function devicePages(catalog?: DeviceCatalog): PageDef[] {
  if (!catalog || catalog.safe_mode) return [];
  return catalog.packages
    .filter((p) => p.enabled)
    .flatMap((p) =>
      p.active.pages.map((page) => ({
        id: `device/${p.id}/${page.id}`,
        title: page.title,
        group: p.id,
        render: () => (
          <NativeExtensionPage
            device
            ext={{
              id: p.id,
              version: p.active.version,
              permissions: [],
              pages: p.active.pages,
              config: false,
            }}
            page={page}
          />
        ),
      })),
    );
}

function App(props: { initial: Connection; privacy: PrivacyState }) {
  const { privacy } = props;
  const masks = privacyMasks(usePrivacyOn(privacy));
  const [conn, setConn] = useState(props.initial);
  const [details, setShown] = useState(props.initial);
  const [unreachable, setUnreachable] = useState(false);
  const shown = useMemo(() => (unreachable ? { ...details, unreachable } : details), [details, unreachable]);
  const [generation, setGeneration] = useState(0);
  const latest = useRef(props.initial);
  const startup = useMemo(() => createStartupStore(), []);
  const keepRunning = useMemo(() => createKeepRunningStore(), []);
  const changed = useCallback((c: Connection) => {
    forgetWindows();
    latest.current = c;
    setConn(c);
    setUnreachable(false);
    setShown(c);
    setGeneration((n) => n + 1);
  }, []);
  const refreshed = useCallback(
    (c: Connection) => {
      const kind = refreshKind(latest.current, c);
      if (kind === "remount") {
        changed(c);
        return;
      }
      setShown(c);
      if (kind === "show-and-host") {
        latest.current = c;
        setConn(c);
      }
    },
    [changed],
  );
  const host = useMemo(
    () => appHost(conn, changed, refreshed, () => latest.current === conn, setUnreachable),
    [conn, changed, refreshed],
  );
  const [keepsRunning, setKeepsRunning] = useState(false);
  useEffect(() => {
    if (conn.mode !== "managed") return;
    let live = true;
    backgroundGet().then(
      (v) => live && setKeepsRunning(v.state !== "hidden"),
      () => live && setKeepsRunning(true),
    );
    return () => {
      live = false;
    };
  }, [conn.mode]);
  const [catalog, setCatalog] = useState<DeviceCatalog>();
  const [unread, setUnread] = useState(false);
  const [applyDevice] = useState(() =>
    newest<Reply<DeviceCatalog>>((r) => {
      if (r.body) setCatalog(r.body);
      setUnread(!r.body);
    }),
  );
  const loadDevice = useCallback(() => applyDevice(device.list()), [applyDevice]);
  useEffect(() => {
    const off = listen("pluxy-device", loadDevice);
    off.then(loadDevice, loadDevice);
    return () => {
      off.then(
        (f) => f(),
        () => {},
      );
    };
  }, [loadDevice]);
  const [offers, setOffers] = useState<DeviceRegistry[]>();
  const offersNeeded = setupOffersNeeded(conn);
  const loadOffers = useCallback(() => {
    if (!offersNeeded) return;
    device.registries().then((r) => setOffers(r.body ?? []));
  }, [offersNeeded]);
  useEffect(loadOffers, [loadOffers]);
  const [onTools, setOnTools] = useState(() => listsTools(location.hash));
  useEffect(() => {
    const here = () => setOnTools(listsTools(location.hash));
    window.addEventListener("hashchange", here);
    return () => window.removeEventListener("hashchange", here);
  }, []);
  useEffect(() => {
    const refresh = () => connectionGet().then(refreshed, () => {});
    const off = listen("pluxy-connection", refresh);
    if (props.initial.keyring_pending || props.initial.starting) off.then(refresh, refresh);
    return () => {
      off.then(
        (f) => f(),
        () => {},
      );
    };
  }, [refreshed]);
  const themes = useMemo(
    () => new ThemeState(host, document, [defaultTheme, atelier, midnight, terminal, paper]),
    [host],
  );
  useReportAppearance(themes);
  const agents = useMemo(() => agentPages(), []);
  const [extraTools, setExtraTools] = useState<SetupClient[]>();
  const [applyExtra] = useState(() => newest<SetupClient[]>(setExtraTools));
  const remote = conn.mode === "remote";
  const loadExtra = useCallback(() => {
    if (remote || !conn.signed_in) return;
    const kit = api(host);
    applyExtra(
      kit
        .setup()
        .then(
          (r) => r.body?.found.clients,
          () => undefined,
        )
        .then((found) => readExtraTools(catalog, found))
        .then((rows) => rows.map((r) => r.client)),
    );
  }, [remote, conn.signed_in, host, catalog, applyExtra]);
  useEffect(() => {
    if (onTools) loadExtra();
  }, [onTools, loadExtra]);
  const onRefresh = useCallback(() => {
    loadExtra();
    loadOffers();
  }, [loadExtra, loadOffers]);
  const pages: PageDef[] = useMemo(() => {
    const { tools, setup, tool } = toolHooks({
      conn,
      agents,
      view: { catalog, unread, offers },
      extraTools,
      loadDevice,
      keepRunning: conn.mode === "managed" ? () => <KeepRunningRow /> : undefined,
      onRefresh,
    });
    return [
      ...corePages({
        access:
          conn.mode === "remote"
            ? undefined
            : { tailscaleSetup: (refresh) => <TailscaleSetup refresh={refresh} /> },
        about: { appVersion },
        managedVersions: conn.mode === "managed" ? UPDATES : undefined,
        general: {
          startRow: conn.mode !== "managed" ? undefined : keepsRunning ? () => <KeepRunningRow /> : null,
          signOut: false,
          appRows: () => (
            <>
              <AppRows connection={shown} />
              <RemoveRow />
            </>
          ),
        },
        setup,
        tools,
        tool,
      }),
      ...(conn.mode === "remote" ? agents : []),
      {
        id: "connection",
        title: WHERE.title,
        render: () => <ConnectionPage connection={shown} onChange={changed} />,
      },
      updatesPage(shown),
      devicePage(loadDevice),
      launcherPage(),
      ...devicePages(catalog),
    ];
  }, [conn, shown, catalog, unread, offers, extraTools, loadDevice, onRefresh, agents, keepsRunning]);

  if (!usable(conn) || conn.keyring_pending) {
    const kit = {
      host,
      api: api(host),
      themes,
      privacy,
      unauthorized: () => {},
      extensionsChanged: () => {},
    };
    if (!conn.mode)
      return (
        <KitContext.Provider value={kit}>
          <FirstLaunch connection={shown} onChange={changed} />
        </KitContext.Provider>
      );
    const name = conn.mode === "remote" && hostOf(conn.target, masks);
    return (
      <KitContext.Provider value={kit}>
        <StartupStoreContext.Provider value={startup}>
          <KeepRunningStoreContext.Provider value={keepRunning}>
            <PrivacyContext.Provider value={masks}>
              <NotRunning
                connection={shown}
                onChange={changed}
                themes={themes}
                brand={name ? `pluxy · ${name}` : "pluxy"}
                safeMode={catalog?.safe_mode}
                device={<DevicePage onChanged={loadDevice} />}
              />
            </PrivacyContext.Provider>
          </KeepRunningStoreContext.Provider>
        </StartupStoreContext.Provider>
      </KitContext.Provider>
    );
  }
  return (
    <StartupStoreContext.Provider value={startup}>
      <KeepRunningStoreContext.Provider value={keepRunning}>
        <Shell
          key={generation}
          host={host}
          themes={themes}
          privacy={privacy}
          pages={pages}
          status={connectionStatus(shown, masks)}
          settingsHost={
            shown.mode === "managed" ? undefined : displayAddress(shown.target, masks)?.settingsHost
          }
          switcher={(link) => (
            <CoreSwitcher
              connection={shown}
              items={connectionMenu(shown, changed)}
              views={viewsOf(shown, link, changed)}
            />
          )}
          homeReport={(link, route, label) => (
            <HomeReport connection={shown} link={link} route={route} label={label} changed={changed} />
          )}
          surface="app"
          versionActions={(mismatch) => <VersionActions connection={shown} mismatch={mismatch} />}
          extensionPages
          extensionPage={NativeExtensionPage}
        />
      </KeepRunningStoreContext.Provider>
    </StartupStoreContext.Provider>
  );
}

Promise.all([connectionGet(), privacyGet().catch(() => true)]).then(
  ([c, on]) =>
    render(
      <>
        <App initial={c} privacy={new PrivacyState(on, privacySet)} />
        <ClosePrompt />
      </>,
      document.body,
    ),
  (e) => {
    document.body.textContent = `Could not read connection settings: ${e}. Restart the app and try again.`;
  },
);
