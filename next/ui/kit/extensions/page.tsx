import { useLayoutEffect, useRef, useState } from "preact/hooks";
import type { Api, UIExtension, UIPage } from "../api";
import type { PrivacyState } from "../privacy";
import { strings } from "../strings";
import { THEME_VERSION } from "../theme/contract";
import type { Resolved } from "../theme/engine";
import type { ThemeState } from "../theme/state";
import { Button, Notice, PageHead, useKit } from "../ui";
import { type Channel, isHello, type Outcome, pickVersion, serve } from "./channel";
import { pageProblem } from "./site";

const t = strings("extensionPage", {
  cannotShow: "Cannot show this extension page: {problem}. Check core's extension-pages settings and reload.",
  closedNotice: "The page loaded another document, so the panel closed its connection to it.",
  loadAgain: "Reload",
});

export function themeSnapshot(r: Resolved, privacy: boolean) {
  return {
    theme_version: THEME_VERSION,
    appearance: r.appearance,
    layout: { ...r.layout },
    tokens: { ...r.tokens },
    privacy,
  };
}

export function subscribePresentation(themes: ThemeState, privacy: PrivacyState, fn: () => void): () => void {
  const offTheme = themes.subscribe(fn);
  const offPrivacy = privacy.subscribe(fn);
  return () => {
    offTheme();
    offPrivacy();
  };
}

export async function settingsOutcome(
  call: ReturnType<Api["settings"]>,
  unauthorized: () => void,
): Promise<Outcome> {
  const r = await call;
  if (r.status === 200 && r.body) return { result: { values: r.body.values, set: r.body.set } };
  if (r.status === 401) unauthorized();
  if (r.status === 422) return { error: { code: "invalid_config", message: r.error?.message ?? "refused" } };
  return {
    error: {
      code: "unavailable",
      message: r.status === 0 ? "core could not be reached" : `core answered ${r.status}`,
    },
  };
}

export async function pieceOutcome(
  call: ReturnType<Api["piece"]>,
  unauthorized: () => void,
): Promise<Outcome> {
  const r = await call;
  if (r.status === 200 && r.body) return { result: r.body };
  if (r.status === 401) unauthorized();
  if (r.status === 404)
    return { error: { code: "not_found", message: "the package declares no such piece" } };
  return {
    error: {
      code: "unavailable",
      message: r.status === 0 ? "core could not be reached" : `core answered ${r.status}`,
    },
  };
}

type Phase = "loading" | "connected" | "closed";

export interface ExtensionPageProps {
  ext: UIExtension;
  page: UIPage;
  pagesOrigin?: string;
  pagesError?: string;
}

export function ExtensionPage(props: ExtensionPageProps) {
  const { api, themes, privacy, unauthorized } = useKit();
  const { ext, page } = props;
  const frame = useRef<HTMLIFrameElement>(null);
  const [mount, setMount] = useState(0);
  const [phase, setPhase] = useState<Phase>("loading");
  const problem = props.pagesError ?? pageProblem(page.url, props.pagesOrigin, location.hostname);

  const permissions = ext.permissions.join(" ");
  // A layout effect: the listener is there before the frame's document can say hello.
  useLayoutEffect(() => {
    if (problem) return;
    let channel: Channel | undefined;
    let hello = false;
    let loads = 0;
    setPhase("loading");

    const close = () => {
      channel?.close();
      channel = undefined;
    };
    const onMessage = (e: MessageEvent) => {
      const win = frame.current?.contentWindow;
      if (!win || e.source !== win || e.origin !== "null" || !isHello(e.data)) return;
      if (hello || loads > 1) return;
      hello = true;
      if (pickVersion(e.data) === undefined) {
        win.postMessage({ pluxy: "host", type: "refused", reason: "no channel version in common" }, "*");
        return;
      }
      const ports = new MessageChannel();
      channel = serve(
        ports.port1,
        { extension: ext.id, permissions: permissions ? permissions.split(" ") : [] },
        {
          theme: () => themeSnapshot(themes.resolved, privacy.on),
          configGet: () => settingsOutcome(api.settings(ext.id), unauthorized),
          configSet: (values) => settingsOutcome(api.changeSettings(ext.id, values), unauthorized),
          dataGet: (piece) => pieceOutcome(api.piece(ext.id, piece), unauthorized),
        },
      );
      // The page's origin is opaque, so the target is "*".
      win.postMessage(
        {
          pluxy: "host",
          v: 0,
          type: "welcome",
          extension: ext.id,
          page: page.id,
          theme: themeSnapshot(themes.resolved, privacy.on),
        },
        "*",
        [ports.port2],
      );
      setPhase("connected");
    };
    const onLoad = () => {
      loads++;
      if (loads > 1) {
        close();
        setPhase("closed");
      }
    };
    window.addEventListener("message", onMessage);
    const el = frame.current;
    el?.addEventListener("load", onLoad);
    const unsubscribe = subscribePresentation(themes, privacy, () =>
      channel?.event("theme", themeSnapshot(themes.resolved, privacy.on)),
    );
    return () => {
      window.removeEventListener("message", onMessage);
      el?.removeEventListener("load", onLoad);
      unsubscribe();
      close();
    };
  }, [mount, problem, ext.id, permissions, page.id, page.url, api, themes, privacy, unauthorized]);

  return (
    <>
      <PageHead title={page.title} />
      {problem ? (
        <Notice tone="warn">{t("cannotShow", { problem })}</Notice>
      ) : (
        <>
          {phase === "closed" && (
            <div class="actions">
              <Notice tone="warn">{t("closedNotice")}</Notice>
              <Button variant="primary" onClick={() => setMount((n) => n + 1)}>
                {t("loadAgain")}
              </Button>
            </div>
          )}
          <iframe
            key={`${mount} ${page.url}`}
            ref={frame}
            class="extension-frame"
            data-part="extension-frame"
            title={page.title}
            src={page.url}
            sandbox="allow-scripts"
            referrerpolicy="no-referrer"
            allow=""
          />
        </>
      )}
    </>
  );
}
