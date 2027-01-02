import { type ComponentChildren, Fragment, type VNode } from "preact";
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from "preact/hooks";
import { api } from "./api";
import type { Command as ExtensionCommand } from "./api/extensions";
import { AppFrame, FlowFrame, type FrameHead, type PageWidth } from "./appFrame";
import { useDeviceSummary, useNeedsYou } from "./attention";
import { Button, ToastStack, Toasts } from "./base";
import type { Command } from "./commands";
import { type Mismatch, needsNewerPluxy, type Surface } from "./compat";
import type { PageDef } from "./destinations";
import { createEventHub, PAGE_EVENTS } from "./events";
import { ExtensionPage, type ExtensionPageProps } from "./extensions/page";
import { Focus, FocusBarContext, FocusedContext, FocusGround } from "./focus";
import { homeLinkStatus, useHomeLink } from "./homeLink";
import { type Host, markCurrentHost, type Reply } from "./host";
import { HostedContext } from "./hosted";
import { Icon } from "./icons";
import { isApple, openKeys, opensMenu, opensShortcuts, refreshesPage } from "./keys";
import { appearsLater, later } from "./later";
import { programOrigin } from "./loopback";
import {
  buildNav,
  extensionPagesLabel,
  GO_WAIT_MS,
  goAddress,
  goHint,
  goStep,
  isTyping,
  movedAddress,
  type Nav,
  type Route,
  routeKey,
  routeOf,
  routePage,
  SETUP_PAGE,
  settingsLabel,
  splitHash,
} from "./nav";
import {
  type CoreNotification,
  createNotificationFeed,
  desktopAlerts,
  hiddenNotificationToast,
  NOTIFICATION_EVENT,
  notificationToast,
  showDesktopAlert,
} from "./notifications";
import { CopyButton } from "./pages/copyButton";
import { clearDeviceSearches } from "./pages/deviceSearch";
import { SettingGroup, SettingsColumn } from "./pages/settingGroup";
import { SetupReturn } from "./pages/setupReturn";
import { pageTitle } from "./pages/titles";
import { SettingRow } from "./parts";
import { answeredAgain, answeringToast } from "./parts/outages";
import { backOnToast, turnedBackOn } from "./parts/turnOff";
import {
  knownNames,
  maskIdentifier,
  PrivacyContext,
  type PrivacyState,
  privacyMasks,
  usePrivacyOn,
} from "./privacy";
import type { PulseTarget } from "./pulse";
import { createRefreshHub } from "./refresh";
import { withSharedReads } from "./sharedReads";
import type { CoreStatus, NavBadge, NavLink, Switcher } from "./sidebar";
import { rich, strings } from "./strings";
import type { ThemeState } from "./theme/state";
import { ComputerContext, type Kit, KitContext, Notice } from "./ui";
import { useMismatch, VersionNotice } from "./versionNotice";

export type { PageDef } from "./destinations";
export { SETUP_PAGE } from "./nav";
export type { CoreStatus } from "./sidebar";

export const overlays = later(() => import("./overlays"));
const Search = appearsLater(overlays, (m) => m.Search);
const Settings = appearsLater(overlays, (m) => m.Settings);
const Shortcuts = appearsLater(overlays, (m) => m.Shortcuts);
const CommandRun = appearsLater(overlays, (m) => m.CommandRun);

const t = strings("shell", {
  signInTitle: "Sign in to pluxy",
  signInWhere:
    "On the computer pluxy runs on, {open} opens this page signed in. From another computer, {command} there makes a new key.",
  key: "Management key",
  remember: "Remember on this device",
  signIn: "Sign in",
  refused: "This session has ended. Sign in again with the current management key.",
  viewerTitle: "This pluxy runs on another computer",
  viewerLead: "From this device you can use it in your coding tools.",
  viewerAddress: "Address to give your tools",
  viewerCopy: "Copy {address}",
  viewerClientKey:
    "Your tools also need a client key. Whoever runs pluxy can make one in pluxy on that computer.",
  viewerManage: "Managing pluxy is done on the computer it runs on.",
  viewerOwner: "I run pluxy on that computer",
  safeAddress: "Page blank or unreadable? Add ?safe to the end of the address.",
  yourHome: "Your home",
  linkedComputer: "Linked computer",
  onHome: "your home",
  onLinked: "your linked computer",
  tabHome: "Home",
  tabDevice: "Device",
  namesHidden: "Names hidden",
  showNames: "Show names again",
  views: "{place} views",
  back: "Back to {place}",
  closeSetup: "Close setup",
  setupGroup: "Setup",
  setupAgain: "Run setup again",
  setupAgainAbout: "Walks through adding accounts and connecting coding tools, one step at a time.",
  setupOpen: "Run setup",
  fromExtension: "From {name}",
  asking: { one: "{count} computer wants to link", other: "{count} computers want to link" },
  needsYou: { one: "{count} thing needs you", other: "{count} things need you" },
});

export type LeaveGuard = (go: () => void) => boolean;

const leaveGuards = new Set<LeaveGuard>();

export function guardLeave(guard: LeaveGuard): () => void {
  leaveGuards.add(guard);
  return () => leaveGuards.delete(guard);
}

export const SETUP_GATE_WAIT_MS = 3000;

export const PANEL_ANIMATIONS_PREF = "panel-animations";

export function setupGate(
  reply: Reply<{ first_run: boolean }>,
  hash: string,
): { offered: boolean; open: boolean } {
  if (reply.status === 404) return { offered: false, open: false };
  return { offered: true, open: reply.body?.first_run === true && hash.replace(/^#\/?/, "") === "" };
}

function followMoved(): string {
  const to = movedAddress(location.hash);
  if (to !== undefined) history.replaceState(history.state, "", to);
  return location.hash;
}

const isOutside = (hash: string): boolean => {
  const [first] = splitHash(hash).path.split("/");
  return first !== "settings" && first !== SETUP_PAGE;
};

export function currentId(pages: PageDef[], hash = location.hash): string {
  const route = routeOf(buildNav(pages), hash);
  return route ? routePage(route).id : "";
}

export type ExtensionPageView = (props: ExtensionPageProps) => VNode;

function useExtensionPages(on: boolean, kit: Kit, version: number, View: ExtensionPageView): PageDef[] {
  const [defs, setDefs] = useState<PageDef[]>([]);
  useEffect(() => {
    if (!on) {
      setDefs([]);
      return;
    }
    let live = true;
    kit.api.ui().then((r) => {
      if (!live) return;
      if (r.status === 401) return kit.unauthorized();
      const ui = r.body;
      if (!ui) return;
      setDefs(
        ui.extensions.flatMap((ext) =>
          ext.pages.map((page) => ({
            id: `ext/${ext.id}/${page.id}`,
            title: page.title,
            group: ext.id,
            render: () => (
              <View ext={ext} page={page} pagesOrigin={ui.pages_origin} pagesError={ui.pages_error} />
            ),
          })),
        ),
      );
    });
    return () => {
      live = false;
    };
  }, [on, kit, version, View]);
  return defs;
}

export function SignIn(props: { host: Host; onDone: () => void; reason?: string; safeAddress?: boolean }) {
  const [key, setKey] = useState("");
  const [remember, setRemember] = useState(false);
  const [error, setError] = useState(props.reason);
  const [busy, setBusy] = useState(false);
  const [refusal, setRefusal] = useState<string>();
  const { host } = props;
  useEffect(() => {
    let live = true;
    host.managementRefusal?.().then((why) => {
      if (live) setRefusal(why);
    });
    return () => {
      live = false;
    };
  }, [host]);
  const where = (
    <p data-part="signin-where">
      {rich(t("signInWhere"), {
        open: <code class="mono">pluxy panel</code>,
        command: <code class="mono">pluxy key rotate-management --show-key</code>,
      })}
    </p>
  );
  const form = (head?: ComponentChildren) => (
    <form
      class="signin-form"
      onSubmit={async (e) => {
        e.preventDefault();
        setBusy(true);
        const why = await host.signIn(key, remember);
        setBusy(false);
        if (why) setError(why);
        else props.onDone();
      }}
    >
      {head}
      <label class="field" data-part="field">
        <span class="label">{t("key")}</span>
        <span class="signin-key">
          <Icon name="key" size={16} />
          <input
            data-slot="input"
            type="password"
            autocomplete="current-password"
            required
            value={key}
            onInput={(e) => setKey(e.currentTarget.value)}
          />
        </span>
      </label>
      <label class="check">
        <input type="checkbox" checked={remember} onChange={(e) => setRemember(e.currentTarget.checked)} />
        <span>{t("remember")}</span>
      </label>
      {error && <Notice tone="danger">{error}</Notice>}
      <Button type="submit" variant="primary" disabled={busy || key === ""}>
        {t("signIn")}
      </Button>
    </form>
  );
  const safeAddress = props.safeAddress && <p class="hint">{t("safeAddress")}</p>;
  if (refusal !== undefined) {
    const address = host.address;
    return (
      <Focus part="main" below={safeAddress || undefined}>
        <div class="focus-head" data-part="signin-viewer">
          <span class="signin-hero" aria-hidden="true">
            <Icon name="server" size={20} />
          </span>
          <h1 data-part="page-title">{t("viewerTitle")}</h1>
          <p class="focus-lead">{t("viewerLead")}</p>
        </div>
        {address && (
          <div class="signin-address" data-part="signin-address">
            <span class="label">{t("viewerAddress")}</span>
            <span class="signin-address-value">
              <span class="mono">{address}</span>
              <CopyButton value={address} name={t("viewerCopy", { address })} />
            </span>
          </div>
        )}
        <p>{t("viewerClientKey")}</p>
        <p>{t("viewerManage")}</p>
        <details class="signin-owner" data-part="signin-owner" open={props.reason !== undefined}>
          <summary>{t("viewerOwner")}</summary>
          <div class="signin-owner-body">
            {!error && <p>{refusal}</p>}
            {form()}
            {where}
          </div>
        </details>
      </Focus>
    );
  }
  return (
    <Focus
      part="main"
      below={
        <>
          {where}
          {safeAddress}
        </>
      }
    >
      {form(
        <div class="focus-head">
          <span class="signin-hero" aria-hidden="true">
            <Icon name="lock" size={20} />
          </span>
          <h1 data-part="page-title">{t("signInTitle")}</h1>
        </div>,
      )}
    </Focus>
  );
}

export function NamesHiddenButton(props: { privacy: PrivacyState }) {
  const hidden = usePrivacyOn(props.privacy);
  if (!hidden) return null;
  return (
    <button
      type="button"
      class="strip-button privacy"
      data-part="privacy-toggle"
      aria-pressed="true"
      title={t("showNames")}
      onClick={() => props.privacy.set(false)}
    >
      <Icon name="eyeOff" />
      <span>{t("namesHidden")}</span>
    </button>
  );
}

export function placeLinks(nav: Nav, current?: string, badges: Record<string, NavBadge> = {}): NavLink[] {
  return nav.places.map((p) => ({
    id: p.place,
    label: p.label,
    icon: p.icon,
    href: `#/${p.address}`,
    current: p.place === current,
    tip: goHint(p.place),
    badge: badges[p.place],
  }));
}

export function needsYouBadge(count: number | undefined): Record<string, NavBadge> {
  if (!count) return {};
  return { accounts: { count, tone: "attention", label: t("needsYou", { count }) } };
}

const READING_PAGES: ReadonlySet<string> = new Set(["tools", "models", "routing-rules"]);

export function askingBadge(count: number): Record<string, NavBadge> {
  if (count === 0) return {};
  return { devices: { count, tone: "attention", label: t("asking", { count }) } };
}

export function widthOf(route: Route): PageWidth {
  switch (route.kind) {
    case "under":
    case "flow":
      return "reading";
    case "place":
      return READING_PAGES.has(routePage(route).id) ? "reading" : "wide";
    case "extension":
    case "settings":
      return "wide";
    default: {
      const _exhaustive: never = route;
      return _exhaustive;
    }
  }
}

function extensionLinks(nav: Nav, current?: string): NavLink[] {
  return nav.extensions.map((e) => ({
    id: e.page.id,
    label: e.label,
    icon: "extensions",
    mark: e.from.charAt(0).toUpperCase(),
    href: `#/${e.address}`,
    current: e.page.id === current,
    tip: t("fromExtension", { name: e.from }),
  }));
}

function SetupAgain(props: { unavailable?: string }) {
  return (
    <SettingsColumn>
      <SettingGroup title={t("setupGroup")}>
        <SettingRow name={t("setupAgain")} description={t("setupAgainAbout")} disabled={props.unavailable}>
          <Button
            size="small"
            onClick={() => {
              location.hash = `#/${SETUP_PAGE}`;
            }}
          >
            {t("setupOpen")}
          </Button>
        </SettingRow>
      </SettingGroup>
    </SettingsColumn>
  );
}

function frameHead(route: Route, privacy: PrivacyState): FrameHead {
  const end = <NamesHiddenButton privacy={privacy} />;
  switch (route.kind) {
    case "place": {
      const { place, view } = route;
      const views = place.views;
      return {
        title: place.label,
        icon: place.icon,
        fixedTitle: true,
        view: view && view.address !== place.address ? view.label : undefined,
        end,
        tabs:
          views.length > 1
            ? {
                label: t("views", { place: place.label }),
                choices: views.map((v) => ({ value: v.address, label: v.label })),
                value: view?.address ?? place.address,
                onChange: (next) => {
                  location.hash = `#/${next}`;
                },
              }
            : undefined,
      };
    }
    case "under":
      return {
        title: route.page.title,
        icon: route.place.icon,
        crumbs: [
          {
            label: route.place.label,
            href: `#/${route.place.address}`,
            name: t("back", { place: route.place.label }),
          },
        ],
        end,
      };
    case "extension":
      return { title: route.entry.page.title, icon: "extensions", end };
    case "flow":
      return { title: route.page.title, end };
    case "settings":
      return { title: route.section.label, end };
    default: {
      const _exhaustive: never = route;
      return _exhaustive;
    }
  }
}

function visibleDeviceName(name: string, hidden: boolean): string {
  return !hidden && /^[\p{L}\p{N}\p{M} _.'’()-]{1,64}$/u.test(name) ? name : "";
}

function titleOf(route: Route): string {
  switch (route.kind) {
    case "place":
      return route.view && route.view.address !== route.place.address ? route.view.label : route.place.label;
    case "settings":
      return route.view.id !== "" ? route.view.label : route.section.label;
    case "under":
    case "flow":
      return route.page.title;
    case "extension":
      return route.entry.page.title;
    default: {
      const _exhaustive: never = route;
      return _exhaustive;
    }
  }
}

function usePageKeys(on: boolean, nav: Nav, refresh: () => boolean) {
  const goWaitEnds = useRef(0);
  useEffect(
    () => () => {
      goWaitEnds.current = 0;
    },
    [on, refresh],
  );
  useEffect(() => {
    if (!on) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.defaultPrevented || e.repeat || e.isComposing || isTyping(e.target)) {
        goWaitEnds.current = 0;
        return;
      }
      if (document.querySelector('dialog[open], [data-part="command"]')) {
        goWaitEnds.current = 0;
        return;
      }
      const now = performance.now();
      const step = goStep(now < goWaitEnds.current, e);
      goWaitEnds.current = step.kind === "wait" ? now + GO_WAIT_MS : 0;
      if (step.kind === "ignore" && refreshesPage(e) && refresh()) e.preventDefault();
      if (step.kind === "go") {
        const to = goAddress(nav, step.to);
        if (to === undefined) return;
        e.preventDefault();
        location.hash = `#/${to}`;
      }
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, [on, nav, refresh]);
}

export function Shell(props: {
  host: Host;
  themes: ThemeState;
  privacy: PrivacyState;
  pages: PageDef[];
  brand?: string;
  extensionPages?: boolean;
  extensionPage?: ExtensionPageView;
  safeAddress?: boolean;
  status?: CoreStatus;
  settingsHost?: string;
  switcher?: Switcher;
  homeReport?: (link: CoreStatus, route: string, label: string) => ComponentChildren;
  surface?: Surface;
  versionActions?: (mismatch: Mismatch) => ComponentChildren;
  signInReason?: string;
}) {
  const { themes, privacy } = props;
  const privacyOn = usePrivacyOn(privacy);
  useEffect(() => privacy.subscribe(clearDeviceSearches), [privacy]);
  useEffect(() => {
    document.documentElement.dataset.privacy = privacyOn ? "on" : "off";
  }, [privacyOn]);
  const [signedIn, setSignedIn] = useState(props.host.signedIn());
  const host = useMemo<Host>(() => {
    const shared = withSharedReads(props.host);
    return {
      ...shared,
      signOut() {
        shared.signOut();
        setSignedIn(false);
      },
    };
  }, [props.host]);
  useEffect(() => markCurrentHost(host), [host]);
  useEffect(() => {
    document.documentElement.dataset.panelAnimations =
      host.prefs.get(PANEL_ANIMATIONS_PREF) === "on" ? "on" : "off";
  }, [host]);
  const [reason, setReason] = useState(props.signInReason);
  const [uiVersion, setUiVersion] = useState(0);
  const [toasts] = useState(() => new Toasts());
  const events = useMemo(() => createEventHub(host, PAGE_EVENTS), [host]);
  const link = useHomeLink(host, events, signedIn);
  const homeLink = useMemo(() => homeLinkStatus(link, privacyMasks(privacyOn)), [link, privacyOn]);
  const home = homeLink?.home?.name;
  const masks = useMemo(() => privacyMasks(privacyOn, home), [privacyOn, home]);
  const management = useMemo(() => api(host), [host]);

  const unauthorized = useCallback(() => {
    host.signOut();
    setReason(t("refused"));
    setSignedIn(false);
  }, [host]);
  useEffect(
    () => (signedIn ? host.onSessionEnded?.(unauthorized) : undefined),
    [signedIn, host, unauthorized],
  );
  const extensionsChanged = useCallback(() => {
    setUiVersion((n) => n + 1);
    void themes.refresh();
  }, [themes]);
  useEffect(
    () => (signedIn ? events.subscribe(["package.changed"], () => extensionsChanged()) : undefined),
    [signedIn, events, extensionsChanged],
  );
  useEffect(() => {
    if (!signedIn) return;
    return events.subscribe(["account.changed"], (signal) => {
      const name = signal.kind === "event" ? turnedBackOn(signal.event.data) : undefined;
      if (name !== undefined) toasts.show(backOnToast(privacy.on ? maskIdentifier(name) : name));
    });
  }, [signedIn, events, toasts, privacy]);
  useEffect(() => {
    if (!signedIn) return;
    return events.subscribe(["outage.changed"], (signal) => {
      const provider = signal.kind === "event" ? answeredAgain(signal.event.data) : undefined;
      if (provider !== undefined) toasts.show(answeringToast(provider));
    });
  }, [signedIn, events, toasts]);
  useEffect(() => {
    if (!signedIn) return;
    const show = async (n: CoreNotification) => {
      if (
        n.alert &&
        host.prefs.get(desktopAlerts) === "yes" &&
        typeof Notification !== "undefined" &&
        Notification.permission === "granted"
      ) {
        try {
          showDesktopAlert(n.title, n.id);
        } catch {
          host.prefs.set(desktopAlerts, null);
        }
      }
      if (!privacy.on) return toasts.show(notificationToast(n));
      const names = await knownNames(management).catch(() => undefined);
      toasts.show(hiddenNotificationToast(n, names));
    };
    const feed = createNotificationFeed({ host, show: (n) => void show(n) });
    const unsubscribe = events.subscribe([NOTIFICATION_EVENT], feed.handle);
    return () => {
      unsubscribe();
      feed.stop();
    };
  }, [signedIn, host, events, toasts, privacy, management]);
  const [gate, setGate] = useState<{ answered: boolean; first?: boolean }>({ answered: false });
  const [gateLate, setGateLate] = useState(false);
  const [hash, setShownHash] = useState(followMoved);
  const focusedAtMove = useRef<Element | null>(null);
  const setHash = useCallback((next: string) => {
    focusedAtMove.current = document.activeElement;
    setShownHash(next);
  }, []);
  const setupFirstRun = useCallback((first: boolean) => {
    setGate((g) => (g.answered && g.first === first ? g : { answered: true, first }));
    setHash(location.hash);
  }, []);
  const [setupLeft, setSetupLeft] = useState(false);
  const setupDone = useRef(false);
  const setupFinished = useCallback(() => {
    setupDone.current = true;
    setSetupLeft(false);
  }, []);
  const setupWorks = useCallback(() => {
    setupFinished();
    if (gate.first !== true) return;
    setGate({ answered: true, first: false });
    void api(host).finishSetup();
  }, [gate.first, host, setupFinished]);
  useEffect(() => (signedIn ? themes.connect(unauthorized) : undefined), [signedIn, themes, unauthorized]);
  const mismatch = useMismatch(host, signedIn);
  const kit = useMemo(
    () => ({
      host,
      api: api(host),
      themes,
      privacy,
      unauthorized,
      extensionsChanged,
      setupFirstRun,
      setupFinished,
      toasts,
      events,
      ...(mismatch ? { mismatch } : {}),
    }),
    [
      host,
      themes,
      privacy,
      unauthorized,
      extensionsChanged,
      setupFirstRun,
      setupFinished,
      toasts,
      events,
      mismatch,
    ],
  );
  const extPages = useExtensionPages(
    signedIn && props.extensionPages === true,
    kit,
    uiVersion,
    props.extensionPage ?? ExtensionPage,
  );
  const hasSetup = props.pages.some((p) => p.id === SETUP_PAGE);
  const [setupOffered, setSetupOffered] = useState(true);
  useEffect(() => {
    if (!signedIn || !hasSetup) return;
    let live = true;
    let timedOut = false;
    setGate({ answered: false });
    setGateLate(false);
    const late = setTimeout(() => {
      timedOut = true;
      setGateLate(true);
    }, SETUP_GATE_WAIT_MS);
    kit.api.setup().then((r) => {
      if (!live) return;
      clearTimeout(late);
      if (r.status === 401) return setGate({ answered: true });
      const gate = setupGate(r, location.hash);
      setSetupOffered(gate.offered);
      setGate({ answered: true, first: r.body?.first_run === true });
      if (gate.open && !timedOut) {
        location.replace(`#/${SETUP_PAGE}`);
        setHash(location.hash);
      }
    });
    return () => {
      live = false;
      clearTimeout(late);
    };
  }, [signedIn, hasSetup, kit]);
  const pages = useMemo(
    () => [...props.pages.filter((p) => setupOffered || p.id !== SETUP_PAGE), ...extPages],
    [props.pages, extPages, setupOffered],
  );
  const nav = useMemo(() => buildNav(pages), [pages]);

  const outside = useRef<string>("#/home");
  const settled = useRef(location.href);
  useEffect(() => {
    const onHash = (e?: HashChangeEvent) => {
      if (e) {
        const go = () => location.assign(e.newURL);
        for (const guard of leaveGuards) {
          if (guard(go)) {
            history.replaceState(null, "", settled.current);
            return;
          }
        }
      }
      followMoved();
      settled.current = location.href;
      const left = e?.oldURL ? new URL(e.oldURL).hash : "";
      if (left !== "" && isOutside(left)) outside.current = left;
      setHash(location.hash);
    };
    onHash();
    window.addEventListener("hashchange", onHash);
    return () => window.removeEventListener("hashchange", onHash);
  }, []);

  const route = useMemo(() => routeOf(nav, hash), [nav, hash]);
  if (route && route.kind !== "settings" && route.kind !== "flow") outside.current = hash || "#/home";
  const fromSetup = useRef(false);
  if (route && route.kind !== "settings") fromSetup.current = route.kind === "flow";
  const behind = useMemo(
    () => (route?.kind === "settings" ? routeOf(nav, outside.current) : route),
    [route, nav],
  );
  const page = route ? routePage(route) : undefined;
  const pageId = page?.id ?? "";

  const unnamed = hash.replace(/^#\/?/, "") === "";
  const ground = hasSetup && setupOffered && !gate.answered && !gateLate && unnamed;
  const flow = route?.kind === "flow";
  const focusedSetup = flow && gate.first === true;
  const framed = !ground && !flow;
  const needsYou = useNeedsYou(management, events, signedIn && framed);
  const { asking, hasDevices } = useDeviceSummary(management, events, signedIn && framed);
  const brand = props.brand ?? "pluxy";
  const shownTitle = route ? titleOf(route) : "";
  const title = route && signedIn ? `${shownTitle} · ${brand}` : brand;
  const linked = link?.state === "linked";
  const device = linked ? visibleDeviceName(link.name, privacyOn) : "";
  const computer = linked ? device || t("tabDevice") : hasDevices ? t("tabHome") : "";
  const coreId = link?.core_id;
  const onlineHome = link?.connection === "online" ? homeLink : undefined;
  const homeAway = link?.connection === "offline" || link?.connection === "connecting";
  const { homeReport } = props;
  const identity = useMemo(() => {
    if (linked) {
      const label = t("linkedComputer");
      const action =
        onlineHome && homeReport && ((route: string, text: string) => homeReport(onlineHome, route, text));
      const reports =
        coreId && onlineHome?.home ? { device: coreId, panel: onlineHome.home.panel, action } : undefined;
      return {
        linked,
        reports,
        homeAway,
        label: device ? `${label} · ${device}` : label,
        where: device || t("onLinked"),
      };
    }
    return hasDevices ? { linked, label: t("yourHome"), where: t("onHome") } : undefined;
  }, [linked, device, hasDevices, coreId, onlineHome, homeAway, homeReport]);
  const tabPage = route?.kind === "extension" ? pageTitle("extensions") : shownTitle;
  const tabTitle =
    !signedIn || !route || props.surface === "app"
      ? title
      : [tabPage, computer, brand].filter(Boolean).join(" · ");
  const lastPage = useRef("");
  useEffect(() => {
    if (pageId === SETUP_PAGE) {
      setupDone.current = false;
      setSetupLeft(false);
    } else if (lastPage.current === SETUP_PAGE && !setupDone.current) setSetupLeft(true);
    lastPage.current = pageId;
  }, [pageId]);
  useLayoutEffect(() => {
    document.documentElement.dataset.page = signedIn ? pageId : "signin";
    document.title = tabTitle;
  }, [pageId, signedIn, tabTitle]);

  const rootRef = useRef<HTMLDivElement>(null);
  const [announced, setAnnounced] = useState("");
  const shownKey = useRef<string | undefined>(undefined);
  const shownPage = useRef<string | undefined>(undefined);
  const key = route ? routeKey(route) : "";
  useEffect(() => {
    const first = shownKey.current === undefined;
    const moved = shownKey.current !== key;
    const changed = shownPage.current !== pageId;
    shownKey.current = key;
    shownPage.current = pageId;
    if (!signedIn || first || !changed) return;
    const at = document.activeElement;
    const placed = at !== null && at !== document.body && at !== focusedAtMove.current && at.isConnected;
    if (moved && !placed) {
      const root = rootRef.current;
      const heading =
        root?.querySelector<HTMLElement>('[data-part="settings"] h1') ??
        root?.querySelector<HTMLElement>("h1");
      heading?.focus({ preventScroll: true });
    }
    setAnnounced(title);
  }, [key, pageId, signedIn, title]);

  const [menu, setMenu] = useState<"keyboard" | "pointer">();
  const [running, setRunning] = useState<ExtensionCommand>();
  useLayoutEffect(() => {
    if (!signedIn || !framed) {
      setRunning(undefined);
      return setMenu(undefined);
    }
    const onKey = (e: KeyboardEvent) => {
      if (e.defaultPrevented || e.repeat || !opensMenu(e)) return;
      if (document.querySelector('dialog[open], [data-part="dialog"], [data-part="command"]')) return;
      e.preventDefault();
      setMenu("keyboard");
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, [signedIn, framed]);
  const [pageRefresh] = useState(createRefreshHub);
  const [settingsRefresh] = useState(createRefreshHub);
  const shownRefresh = route?.kind === "settings" ? settingsRefresh : pageRefresh;
  const refreshPage = useCallback(() => {
    if (!shownRefresh.state().offered) return false;
    void shownRefresh.refresh();
    return true;
  }, [shownRefresh]);
  usePageKeys(signedIn && framed && menu === undefined, nav, refreshPage);
  const [shortcuts, setShortcuts] = useState(false);
  useEffect(() => {
    if (!signedIn || !framed) return setShortcuts(false);
    const onKey = (e: KeyboardEvent) => {
      if (!opensShortcuts(e)) return;
      if (e.defaultPrevented || e.repeat || e.isComposing || isTyping(e.target)) return;
      if (document.querySelector('dialog[open], [data-part="dialog"], [data-part="command"]')) return;
      e.preventDefault();
      setShortcuts(true);
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, [signedIn, framed]);

  const [target, setTarget] = useState<PulseTarget>();
  const targets = useRef(0);
  const go = useCallback((c: Command) => {
    targets.current++;
    setTarget(c.target ? { title: c.target, n: targets.current } : undefined);
    if (c.href) location.hash = c.href.slice(1);
  }, []);

  if (!signedIn) {
    return (
      <div class="shell" data-part="shell">
        <SignIn
          host={host}
          reason={reason}
          safeAddress={props.safeAddress}
          onDone={() => {
            setReason(undefined);
            setSignedIn(true);
          }}
        />
      </div>
    );
  }

  if (ground) {
    return (
      <div class="shell" data-part="shell">
        <FocusGround />
      </div>
    );
  }

  const providers = (children: ComponentChildren) => (
    <KitContext.Provider value={kit}>
      <PrivacyContext.Provider value={masks}>
        <ComputerContext.Provider value={identity}>{children}</ComputerContext.Provider>
        <ToastStack store={toasts} />
      </PrivacyContext.Provider>
    </KitContext.Provider>
  );

  const flowPage = flow && page && (
    <HostedContext.Provider value={{ query: "", settingsHost: props.settingsHost }}>
      {page.render()}
    </HostedContext.Provider>
  );

  if (focusedSetup && flowPage) {
    return providers(
      <FocusedContext.Provider value={true}>
        <FocusBarContext.Provider value={<NamesHiddenButton privacy={privacy} />}>
          <div class="shell" data-part="shell" ref={rootRef}>
            {flowPage}
            <p class="sr-only" aria-live="polite">
              {announced}
            </p>
          </div>
        </FocusBarContext.Provider>
      </FocusedContext.Provider>,
    );
  }

  if (flowPage) {
    return providers(
      <FlowFrame
        brand={brand}
        rootRef={rootRef}
        announced={announced}
        end={
          <>
            <NamesHiddenButton privacy={privacy} />
            <a class="flow-close" href={outside.current} aria-label={t("closeSetup")} title={t("closeSetup")}>
              <Icon name="close" size={14} />
            </a>
          </>
        }
      >
        {flowPage}
      </FlowFrame>,
    );
  }

  const setupReturn = hasSetup && setupOffered && pageId !== SETUP_PAGE && (gate.first === true || setupLeft);
  const shown = behind ?? route;
  const shownPageDef = shown ? routePage(shown) : undefined;
  const currentPlace = shown?.kind === "place" || shown?.kind === "under" ? shown.place.place : undefined;
  const settingsOpen = route?.kind === "settings" ? route : undefined;
  const head: FrameHead = shown ? frameHead(shown, privacy) : { title: "" };

  return providers(
    <>
      <AppFrame
        themes={themes}
        brand={brand}
        home={`#/${nav.places[0]?.address ?? ""}`}
        switcher={props.switcher}
        search={{ open: setMenu, keys: openKeys(), shortcut: isApple() ? "Meta+K" : "Control+K" }}
        places={placeLinks(nav, currentPlace, { ...needsYouBadge(needsYou), ...askingBadge(asking) })}
        extensions={extensionLinks(nav, shown?.kind === "extension" ? shown.entry.page.id : undefined)}
        extensionsLabel={extensionPagesLabel()}
        status={props.status}
        link={homeLink}
        notice={
          <>
            {mismatch && (
              <VersionNotice
                mismatch={mismatch}
                surface={props.surface ?? "page"}
                actions={props.versionActions?.(mismatch)}
              />
            )}
            {setupReturn && (
              <SetupReturn
                href={`#/${SETUP_PAGE}`}
                left={setupLeft && pageId !== "home"}
                quiet={pageId === "home"}
                onWorking={setupWorks}
              />
            )}
          </>
        }
        settings={
          nav.sections[0]
            ? {
                id: "settings",
                label: settingsLabel(),
                icon: "settings",
                href: `#/${nav.sections[0].address}`,
                current: settingsOpen !== undefined,
                tip: goHint("settings"),
              }
            : undefined
        }
        head={head}
        page={shownPageDef?.id ?? ""}
        width={shown ? widthOf(shown) : undefined}
        refresh={pageRefresh}
        target={settingsOpen ? undefined : target}
        rootRef={rootRef}
        announced={announced}
        overlay={
          settingsOpen && (
            <Settings
              key="settings"
              nav={nav}
              route={settingsOpen}
              target={target}
              onGo={go}
              onClose={() => {
                location.hash = fromSetup.current ? `#/${SETUP_PAGE}` : outside.current;
              }}
              extra={
                settingsOpen.section.id === "general" ? (
                  nav.setup ? (
                    <SetupAgain />
                  ) : !setupOffered && mismatch?.older === "pluxy" ? (
                    <SetupAgain unavailable={needsNewerPluxy()} />
                  ) : undefined
                ) : undefined
              }
              settingsHost={props.settingsHost}
              end={<NamesHiddenButton privacy={privacy} />}
              refresh={settingsRefresh}
            >
              <Fragment key={`${settingsOpen.section.id}/${settingsOpen.view.id}`}>
                {settingsOpen.view.page.render()}
              </Fragment>
            </Settings>
          )
        }
      >
        {shownPageDef && <Fragment key={shownPageDef.id}>{shownPageDef.render()}</Fragment>}
      </AppFrame>
      {menu && (
        <Search
          by={menu}
          nav={nav}
          page={pageId}
          address={programOrigin(host.address)}
          onRefresh={shownRefresh.state().offered ? refreshPage : undefined}
          onGo={go}
          onRunCommand={setRunning}
          onShortcuts={() => setShortcuts(true)}
          onClose={() => setMenu(undefined)}
        />
      )}
      {shortcuts && <Shortcuts nav={nav} onClose={() => setShortcuts(false)} />}
      {running && <CommandRun command={running} onClose={() => setRunning(undefined)} />}
    </>,
  );
}
