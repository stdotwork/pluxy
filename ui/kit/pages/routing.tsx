import { useCallback, useEffect, useMemo, useRef, useState } from "preact/hooks";
import { type Account, problem, runningExtensions } from "../api";
import type { Reply } from "../host";
import {
  expireWindows,
  StaleNotice,
  StatePane,
  tryAgainWord,
  useFix,
  useNaming,
  useNow,
  useShownAfter,
  useWindows,
} from "../parts";
import { accountIdentities, usePrivacy } from "../privacy";
import type { ReadName } from "../reads";
import { usePageRefresh, useTurnedSource } from "../refresh";
import type { PageDef } from "../shell";
import { strings } from "../strings";
import { BUSY_SHOWS_AFTER_MS, type Loaded, Notice, PageHead, useKit } from "../ui";
import { sectionsOf } from "./accounts.helpers";
import { Fallbacks } from "./routingFallbacks";
import { AccountOrder } from "./routingOrder";
import { RoutePreview } from "./routingPreview";
import { SettingsColumn } from "./settingGroup";
import { useInUse, useLately, useTurns } from "./turns";

const t = strings("routing", {
  title: "Order & fallbacks",
  tab: "Order & fallbacks",
  loading: "Loading the order…",
  failed: "Could not read the order.",
  orderHeading: "Account order",
  loadingOrder: "Loading the order…",
});

const place = (a: Account, to: { priority?: number; weight?: number | null }): Account => ({
  ...a,
  ...(to.priority !== undefined ? { priority: to.priority } : {}),
  ...(to.weight !== undefined ? { weight: to.weight ?? undefined } : {}),
});

function RoutingSkeleton() {
  const shown = useShownAfter(BUSY_SHOWS_AFTER_MS);
  if (!shown) return null;
  return (
    <div class="routing-skeleton" aria-hidden="true">
      <div class="routing-skeleton-main">
        <i class="skeleton-provider" />
        <i class="skeleton-fallbacks" />
      </div>
    </div>
  );
}

type TimedState<T> = { loading: boolean; at?: number; reads: number } & (
  | { phase: "loading"; data?: undefined; error?: undefined }
  | { phase: "ready"; data?: T; error?: undefined }
  | { phase: "failed"; data?: T; error: string }
);

type TimedLoad<T> = Loaded<T> & { at?: number; reads: number };

function useTimedLoad<T>(what: ReadName, load: () => Promise<Reply<T>>): TimedLoad<T> {
  const { unauthorized } = useKit();
  const [state, setState] = useState<TimedState<T>>({ phase: "loading", loading: true, reads: 0 });
  const { turn, next, settle } = useTurnedSource(what, state.at);
  const loadRef = useRef(load);
  loadRef.current = load;
  useEffect(() => {
    let live = true;
    setState((s) => ({ ...s, loading: true }));
    loadRef.current().then(
      (r) => {
        if (!live) return;
        if (r.status === 401) return unauthorized();
        const error = problem(r);
        setState((s) =>
          error === undefined
            ? { phase: "ready", data: r.body, loading: false, at: Date.now(), reads: s.reads + 1 }
            : { phase: "failed", data: s.data, error, loading: false, at: s.at, reads: s.reads },
        );
        settle(turn, error === undefined);
      },
      (err) => {
        if (!live) return;
        const error = err instanceof Error ? err.message : String(err);
        setState((s) => ({ phase: "failed", data: s.data, error, loading: false, at: s.at, reads: s.reads }));
        settle(turn, false);
      },
    );
    return () => {
      live = false;
    };
  }, [turn, unauthorized, settle]);
  const reload = useCallback(() => void next(), [next]);
  return { ...state, what, reload };
}

export function RoutingPage() {
  usePageRefresh();
  const { api, unauthorized } = useKit();
  const p = usePrivacy();
  const accounts = useTimedLoad("accounts", api.accounts);
  const settings = useTimedLoad("settings", api.coreSettings);
  const chains = useTimedLoad("chains", api.chains);
  const models = useTimedLoad("models", api.servedModels);
  const config = useTimedLoad("settingsFile", api.config);
  const status = useTimedLoad("status", api.status);
  const packages = useTimedLoad("packages", api.packages);
  const week = useTimedLoad("week", () => api.usage("since=7d"));
  const [error, setError] = useState<string>();
  const [yaml, setYaml] = useState(false);
  const [editorOpen, setEditorOpen] = useState(false);
  const [refreshed, setRefreshed] = useState(0);
  const [placed, setPlaced] = useState<{
    over: unknown;
    by: Record<string, { priority?: number; weight?: number | null }>;
  }>({
    over: undefined,
    by: {},
  });
  const [saving, setSaving] = useState(0);
  const read = useRef(accounts.data);
  read.current = accounts.data;
  const allLoads = [accounts, settings, chains, models, config, status, packages];

  const list = useMemo(
    () =>
      accounts.data?.accounts.map((a) =>
        placed.over === accounts.data && placed.by[a.id] ? place(a, placed.by[a.id] ?? {}) : a,
      ) ?? [],
    [accounts.data, placed],
  );
  const running = useMemo(() => runningExtensions(status.data), [status.data]);
  const windows = useWindows(accounts.data ? list : undefined, running, refreshed);

  const naming = useNaming(list);
  const turns = useTurns(week.data?.models, accounts.data && list);
  const inUse = useInUse(list.length > 0, useLately());
  const now = useNow();
  const sections = sectionsOf({
    accounts: list,
    windows,
    running,
    statusFailed: status.phase === "failed" && status.data === undefined,
    chains: chains.data?.chains,
    packages: packages.data?.packages,
    now,
    mask: (_, a) => naming.of(a),
    turns,
    inUse: inUse.has,
  });

  const queue = useRef<Promise<unknown>>(Promise.resolve());
  const save = async (id: string, patch: { priority?: number; weight?: number | null }) => {
    setError(undefined);
    try {
      const reply = await api.changeAccountRouting(id, patch);
      if (reply.status === 401) return unauthorized();
      const why = problem(reply);
      if (why !== undefined) return setError(why);
      setPlaced((now) => {
        const by = now.over === read.current ? now.by : {};
        return { over: read.current, by: { ...by, [id]: { ...by[id], ...patch } } };
      });
    } finally {
      setSaving((n) => n - 1);
      accounts.reload();
    }
  };
  const change = (id: string, patch: { priority?: number; weight?: number | null }) => {
    setSaving((n) => n + 1);
    const done = queue.current.then(() => save(id, patch));
    queue.current = done.catch(() => {});
    return done;
  };
  const fix = useFix(() => {
    accounts.reload();
    status.reload();
    packages.reload();
  });

  const reloadAll = () => {
    expireWindows();
    setRefreshed((n) => n + 1);
    for (const load of [...allLoads, week]) load.reload();
  };

  const all = [accounts, settings, chains];
  const nothingYet = all.every((l) => l.phase === "loading");
  const nothingRead = all.every((l) => l.phase === "failed" && l.data === undefined);
  const staleReads = allLoads.filter((l) => l.phase === "failed" && l.data !== undefined);
  const staleTimes = staleReads.map((l) => l.at).filter((at): at is number => at !== undefined);
  const stale =
    staleReads.length > 0
      ? {
          at: staleTimes.length > 0 ? Math.min(...staleTimes) : undefined,
          error: staleReads[0]?.error,
        }
      : undefined;
  const weighted = settings.data?.routing.strategy === "weighted";
  return (
    <>
      <PageHead title={t("title")} />
      {nothingYet ? (
        <>
          <StatePane kind="loading" title={t("loading")} rows={0} />
          <RoutingSkeleton />
        </>
      ) : nothingRead ? (
        <StatePane
          kind="failed"
          title={t("failed")}
          details={accounts.error}
          primary={{ label: tryAgainWord(), onClick: reloadAll }}
        />
      ) : (
        <SettingsColumn width="full" class="routing-page">
          {stale && <StaleNotice of={staleReads} at={stale.at} error={stale.error} onRetry={reloadAll} />}
          <div class="routing-main" data-stale={stale ? "" : undefined}>
            <section class="routing-order" aria-labelledby="routing-order-h">
              <header class="routing-section-head">
                <h2 id="routing-order-h">{t("orderHeading")}</h2>
              </header>
              {error && <Notice tone="danger">{p.text(error, list.flatMap(accountIdentities))}</Notice>}
              {accounts.phase === "loading" ? (
                <StatePane kind="loading" title={t("loadingOrder")} />
              ) : accounts.data === undefined ? (
                <StatePane
                  kind="failed"
                  title={t("failed")}
                  details={accounts.error}
                  primary={{ label: tryAgainWord(), onClick: reloadAll }}
                />
              ) : (
                <AccountOrder
                  accounts={list}
                  sections={sections}
                  now={now}
                  weighted={weighted}
                  busy={saving > 0}
                  quietAllFixes={editorOpen}
                  change={change}
                  run={fix}
                />
              )}
            </section>
            <Fallbacks
              chains={chains}
              accounts={list}
              models={models.data?.models}
              running={running}
              yaml={yaml || config.data?.format === "yaml"}
              onYaml={() => setYaml(true)}
              onOpenChange={setEditorOpen}
              onRetry={reloadAll}
            />
            {accounts.data !== undefined && (
              <RoutePreview
                accounts={list}
                windows={windows}
                models={models.data?.models}
                chains={chains.data?.chains}
                version={`${accounts.reads}:${chains.reads}:${settings.reads}:${status.reads}`}
              />
            )}
          </div>
        </SettingsColumn>
      )}
    </>
  );
}

export const routingPage = (): PageDef => ({
  id: "routing",
  label: t("tab"),
  title: t("title"),
  render: () => <RoutingPage />,
});
