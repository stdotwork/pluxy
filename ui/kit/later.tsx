import type { ComponentType, VNode } from "preact";
import { useContext, useEffect, useLayoutEffect, useRef, useState } from "preact/hooks";
import { StatePane } from "./parts/statePane";
import { strings } from "./strings";
import { KitContext } from "./ui";

const t = strings("later", {
  loading: "Opening the page…",
  failed: "This page could not be opened",
  why: "pluxy may have been updated or stopped since this window was opened. Refreshing the window fixes the first.",
  reload: "Refresh pluxy",
  partFailed: "Part of this page is missing",
  partWhy: "pluxy may have been updated since this window was opened. Refresh the window to see it.",
});

export interface Later<M> {
  load(): Promise<M>;
  now(): M | undefined;
}

let styles: Promise<unknown> = Promise.resolve();

export function waitForStyles(ready: Promise<unknown>) {
  styles = ready;
}

export function later<M>(ask: () => Promise<M>): Later<M> {
  let have: M | undefined;
  let asked: Promise<M> | undefined;
  return {
    now: () => have,
    load() {
      asked ??= Promise.all([ask(), styles]).then(
        ([module]) => {
          have = module;
          return module;
        },
        (why) => {
          asked = undefined;
          throw why;
        },
      );
      return asked;
    },
  };
}

function useLater<M>(from: Later<M>): { module?: M; failed: boolean } {
  const [module, setModule] = useState(from.now);
  const [failed, setFailed] = useState(false);
  useEffect(() => {
    if (module) return;
    let live = true;
    from.load().then(
      (loaded) => live && setModule(() => loaded),
      () => live && setFailed(true),
    );
    return () => {
      live = false;
    };
  }, [from, module]);
  return { module, failed };
}

function focusInDialog(): HTMLElement | null {
  const at = typeof document === "undefined" ? null : document.activeElement;
  return at instanceof HTMLElement && at.closest('[aria-modal="true"]') ? at : null;
}

function LaterPage<M, P extends object>(props: {
  from: Later<M>;
  pick: (module: M) => ComponentType<P>;
  given: P;
}) {
  const { module, failed } = useLater(props.from);
  const inDialog = useRef<HTMLElement | null | undefined>(undefined);
  if (module && inDialog.current === undefined) inDialog.current = focusInDialog();
  useLayoutEffect(() => {
    if (module && inDialog.current?.isConnected) inDialog.current.focus();
    if (module) inDialog.current = null;
  }, [module]);
  if (module) {
    const Page = props.pick(module);
    return <Page {...props.given} />;
  }
  if (!failed) return <StatePane kind="loading" title={t("loading")} />;
  return (
    <StatePane
      kind="failed"
      title={t("failed")}
      primary={{ label: t("reload"), onClick: () => location.reload() }}
    >
      {t("why")}
    </StatePane>
  );
}

export const shownLater = <M, P extends object>(
  from: Later<M>,
  pick: (module: M) => ComponentType<P>,
  given: P,
): VNode => <LaterPage from={from} pick={pick} given={given} />;

let said = false;

export function appearsLater<M, P extends object>(from: Later<M>, pick: (module: M) => ComponentType<P>) {
  return function AppearsLater(props: P) {
    const { module, failed } = useLater(from);
    const toasts = useContext(KitContext)?.toasts;
    useEffect(() => {
      if (!failed || said) return;
      said = true;
      toasts?.show({ kind: "note", tone: "warn", title: t("partFailed"), body: t("partWhy") });
    }, [failed, toasts]);
    if (!module) return null;
    const Part = pick(module);
    return <Part {...props} />;
  };
}

const IDLE_WAIT_MS = 2_000;

const idle = () =>
  new Promise<void>((resolve) => {
    if (typeof requestIdleCallback === "function")
      requestIdleCallback(() => resolve(), { timeout: IDLE_WAIT_MS });
    else setTimeout(resolve, 200);
  });

export async function loadQuietly(all: readonly Pick<Later<unknown>, "load">[]): Promise<void> {
  for (const one of all) {
    await idle();
    await one.load().catch(() => {});
  }
}
