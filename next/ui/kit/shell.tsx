import { Fragment, type VNode } from "preact";
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from "preact/hooks";
import { api } from "./api";
import { CommandMenu, canRefresh } from "./command";
import { isApple, openKeys, opensMenu } from "./commands";
import { DESTINATIONS, destinationHome, type PageDef, place } from "./destinations";
import { ExtensionPage, type ExtensionPageProps } from "./extensions/page";
import { Focus, FocusBarContext, FocusedContext, FocusGround } from "./focus";
import { destinationLabel, Frame, type FrameLink, type FrameStatus } from "./frame";
import type { Host, Reply } from "./host";
import { Icon } from "./icons";
import { expireWindows } from "./parts/hooks";
import { PrivacyContext, type PrivacyState, privacyMasks, usePrivacyOn } from "./privacy";
import { rich, strings } from "./strings";
import type { ThemeState } from "./theme/state";
import { Button, type Kit, KitContext, Notice } from "./ui";

export type { Destination, PageDef, TopicSection } from "./destinations";

const t = strings("shell", {
  signInTitle: "Sign in to pluxy",
  signInHint: "Sign in with pluxy's management key.",
  signInWhere:
    "It is kept in pluxy's config file, on the computer pluxy runs on. There, run {command} to print it; {help} shows where the file is.",
  key: "Management key",
  remember: "Remember on this device",
  signIn: "Sign in",
  refused: "Core refused the management key. Sign in again.",
  safeAddress: "If custom CSS hides the panel, add ?safe to the URL to disable it.",
  namesHidden: "Names hidden",
  showNames: "Show names again",
});

export type LeaveGuard = (go: () => void) => boolean;

const leaveGuards = new Set<LeaveGuard>();

export function guardLeave(guard: LeaveGuard): () => void {
  leaveGuards.add(guard);
  return () => leaveGuards.delete(guard);
}

export const SETUP_PAGE = "setup";

export const SETUP_GATE_WAIT_MS = 3000;

export function setupGate(
  reply: Reply<{ first_run: boolean }>,
  hash: string,
): { offered: boolean; open: boolean } {
  if (reply.status === 404) return { offered: false, open: false };
  return { offered: true, open: reply.body?.first_run === true && hash.replace(/^#\/?/, "") === "" };
}

function matched(path: string, address: string): number {
  if (address.endsWith("/"))
    return path.length > address.length && path.startsWith(address) ? address.length : 0;
  return path === address || path.startsWith(`${address}/`) ? address.length : 0;
}

export function currentId(pages: PageDef[], hash = location.hash): string {
  const path = (hash.replace(/^#\/?/, "").split("?")[0] ?? "").replace(/\/$/, "");
  let best: PageDef | undefined;
  let length = 0;
  for (const p of pages) {
    for (const address of [p.id, ...(p.addresses ?? [])]) {
      const n = matched(path, address);
      if (n > length) {
        best = p;
        length = n;
      }
    }
  }
  if (best) return best.id;
  const named = DESTINATIONS.find((d) => d === path.split("/")[0]);
  const home = named && destinationHome(pages, named);
  return home?.id ?? pages[0]?.id ?? "";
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
            dest: "settings" as const,
            kind: "topic" as const,
            section: "extensions" as const,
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
  return (
    <Focus
      part="main"
      below={
        <>
          <p data-part="signin-where">
            {rich(t("signInWhere"), {
              command: <code class="mono">pluxy key management --show-key</code>,
              help: <code class="mono">pluxy help</code>,
            })}
          </p>
          {props.safeAddress && <p class="hint">{t("safeAddress")}</p>}
        </>
      }
    >
      <form
        class="signin-form"
        onSubmit={async (e) => {
          e.preventDefault();
          setBusy(true);
          const why = await props.host.signIn(key, remember);
          setBusy(false);
          if (why) setError(why);
          else props.onDone();
        }}
      >
        <div class="focus-head">
          <h1 data-part="page-title">{t("signInTitle")}</h1>
          <p class="focus-lead">{t("signInHint")}</p>
        </div>
        <label class="field" data-part="field">
          <span class="label">{t("key")}</span>
          <input
            data-slot="input"
            type="password"
            autocomplete="current-password"
            required
            value={key}
            onInput={(e) => setKey(e.currentTarget.value)}
          />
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

export function Shell(props: {
  host: Host;
  themes: ThemeState;
  privacy: PrivacyState;
  pages: PageDef[];
  brand?: string;
  extensionPages?: boolean;
  extensionPage?: ExtensionPageView;
  safeAddress?: boolean;
  status?: FrameStatus;
}) {
  const { themes, privacy } = props;
  const privacyOn = usePrivacyOn(privacy);
  const masks = useMemo(() => privacyMasks(privacyOn), [privacyOn]);
  useEffect(() => {
    document.documentElement.dataset.privacy = privacyOn ? "on" : "off";
  }, [privacyOn]);
  const [signedIn, setSignedIn] = useState(props.host.signedIn());
  const host = useMemo<Host>(
    () => ({
      ...props.host,
      signOut() {
        props.host.signOut();
        setSignedIn(false);
      },
    }),
    [props.host],
  );
  const [reason, setReason] = useState<string>();
  const [uiVersion, setUiVersion] = useState(0);

  const unauthorized = useCallback(() => {
    host.signOut();
    setReason(t("refused"));
    setSignedIn(false);
  }, [host]);
  const extensionsChanged = useCallback(() => setUiVersion((n) => n + 1), []);
  const [gate, setGate] = useState<{ answered: boolean; first?: boolean }>({ answered: false });
  const [gateLate, setGateLate] = useState(false);
  const pagesRef = useRef<PageDef[]>([]);
  const [page, setPage] = useState(() => currentId(props.pages));
  const setupFirstRun = useCallback((first: boolean) => {
    setGate((g) => (g.answered && g.first === first ? g : { answered: true, first }));
    setPage(currentId(pagesRef.current));
  }, []);
  useEffect(() => (signedIn ? themes.connect(unauthorized) : undefined), [signedIn, themes, unauthorized]);
  const kit = useMemo(
    () => ({ host, api: api(host), themes, privacy, unauthorized, extensionsChanged, setupFirstRun }),
    [host, themes, privacy, unauthorized, extensionsChanged, setupFirstRun],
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
        setPage(currentId(pagesRef.current));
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
  pagesRef.current = pages;

  useEffect(() => {
    const onHash = (e?: HashChangeEvent) => {
      if (e) {
        const go = () => location.assign(e.newURL);
        for (const guard of leaveGuards) {
          if (guard(go)) {
            history.replaceState(null, "", e.oldURL);
            return;
          }
        }
      }
      setPage(currentId(pages));
    };
    onHash();
    window.addEventListener("hashchange", onHash);
    return () => window.removeEventListener("hashchange", onHash);
  }, [pages]);

  const active = pages.find((p) => p.id === page);
  const unnamed = location.hash.replace(/^#\/?/, "") === "";
  const ground = hasSetup && setupOffered && !gate.answered && !gateLate && unnamed;
  const focusedSetup = page === SETUP_PAGE && gate.first === true && !!active;
  const framed = !ground && !focusedSetup;
  const brand = props.brand ?? "pluxy";
  const title = active && signedIn ? `${active.title} · ${brand}` : brand;
  useEffect(() => {
    document.documentElement.dataset.page = signedIn ? page : "signin";
    document.title = title;
  }, [page, signedIn, title]);

  const rootRef = useRef<HTMLDivElement>(null);
  const [announced, setAnnounced] = useState("");
  const announcedPage = useRef<string | undefined>(undefined);
  useEffect(() => {
    const first = announcedPage.current === undefined;
    const changed = announcedPage.current !== page;
    announcedPage.current = page;
    if (!signedIn || first || !changed) return;
    rootRef.current?.querySelector<HTMLElement>("h1")?.focus({ preventScroll: true });
    setAnnounced(title);
  }, [page, signedIn, title]);

  const [menu, setMenu] = useState<"keyboard" | "pointer">();
  useLayoutEffect(() => {
    if (!signedIn || !framed) return setMenu(undefined);
    const onKey = (e: KeyboardEvent) => {
      if (e.defaultPrevented || e.repeat || !opensMenu(e)) return;
      if (document.querySelector('dialog[open], [data-part="dialog"], [data-part="command"]')) return;
      e.preventDefault();
      setMenu("keyboard");
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, [signedIn, framed]);

  const [shownAgain, setShownAgain] = useState(0);
  const refreshPage = useCallback(() => {
    const again = () => {
      expireWindows();
      setShownAgain((n) => n + 1);
    };
    for (const guard of leaveGuards) if (guard(again)) return;
    again();
  }, []);

  const placed = useMemo(() => place(pages, page), [pages, page]);
  const destinations = useMemo(
    () =>
      DESTINATIONS.flatMap((id) => {
        const home = destinationHome(pages, id);
        return home ? [{ id, href: `#/${home.id}` }] : [];
      }),
    [pages],
  );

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

  if (focusedSetup && active) {
    return (
      <KitContext.Provider value={kit}>
        <PrivacyContext.Provider value={masks}>
          <FocusedContext.Provider value={true}>
            <FocusBarContext.Provider value={<NamesHiddenButton privacy={privacy} />}>
              <div class="shell" data-part="shell" ref={rootRef}>
                {active.render()}
                <p class="sr-only" aria-live="polite">
                  {announced}
                </p>
              </div>
            </FocusBarContext.Provider>
          </FocusedContext.Provider>
        </PrivacyContext.Provider>
      </KitContext.Provider>
    );
  }

  const link = (p: PageDef): FrameLink => ({
    label: p.label ?? p.title,
    href: `#/${p.id}`,
    current: p.id === placed?.current,
    tip: p.tip,
  });
  const above = (placed?.above ?? []).map((p) => ({
    label: destinationHome(pages, p.dest) === p ? destinationLabel(p.dest) : (p.label ?? p.title),
    href: `#/${p.id}`,
  }));

  return (
    <KitContext.Provider value={kit}>
      <PrivacyContext.Provider value={masks}>
        <Frame
          themes={themes}
          brand={brand}
          home={`#/${pages[0]?.id ?? ""}`}
          destinations={destinations}
          current={placed?.dest}
          status={props.status}
          title={active?.title ?? ""}
          above={above}
          tabs={placed?.tabs.map(link)}
          topics={placed?.topics.map((g) => ({ section: g.section, links: g.pages.map(link) }))}
          page={page}
          rootRef={rootRef}
          announced={announced}
          search={{ open: setMenu, keys: openKeys(), shortcut: isApple() ? "Meta+K" : "Control+K" }}
          headerEnd={<NamesHiddenButton privacy={privacy} />}
        >
          <Fragment key={shownAgain}>{active?.render()}</Fragment>
        </Frame>
        {menu && (
          <CommandMenu
            by={menu}
            pages={pages}
            page={page}
            address={host.address}
            onRefresh={canRefresh(page) ? refreshPage : undefined}
            onClose={() => setMenu(undefined)}
          />
        )}
      </PrivacyContext.Provider>
    </KitContext.Provider>
  );
}
