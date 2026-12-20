import { useCallback, useEffect, useMemo, useRef, useState } from "preact/hooks";
import { type Account, problem, runningExtensions } from "../api";
import type { Reply } from "../host";
import {
  expireWindows,
  type Outcome,
  RefreshButton,
  StaleNotice,
  StatePane,
  tryAgainWord,
  useShownAfter,
  useWindows,
} from "../parts";
import { accountIdentities, usePrivacy } from "../privacy";
import type { PageDef } from "../shell";
import { strings } from "../strings";
import { fullTime, relativeTime } from "../time";
import { BUSY_SHOWS_AFTER_MS, type Loaded, Notice, PageHead, useKit } from "../ui";
import { Fallbacks } from "./routingFallbacks";
import { AccountOrder } from "./routingOrder";
import { RoutePreview } from "./routingPreview";
import { SettingsColumn } from "./settingGroup";

const t = strings("routing", {
  title: "Order & fallbacks",
  tab: "Order & fallbacks",
  updated: "Updated {when}",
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

function useNow(every = 15_000) {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    const timer = setInterval(() => setNow(Date.now()), every);
    return () => clearInterval(timer);
  }, [every]);
  return now;
}

function Freshness(props: { at?: number }) {
  const now = useNow();
  if (props.at === undefined) return null;
  const current = Math.max(now, Date.now(), props.at);
  return (
    <span class="routing-fresh" title={fullTime(new Date(props.at))}>
      {t("updated", { when: relativeTime(new Date(props.at), current) })}
    </span>
  );
}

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

function useTimedLoad<T>(load: () => Promise<Reply<T>>): TimedLoad<T> {
  const { unauthorized } = useKit();
  const [state, setState] = useState<TimedState<T>>({ phase: "loading", loading: true, reads: 0 });
  const [n, setN] = useState(0);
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
      },
      (err) => {
        if (!live) return;
        const error = err instanceof Error ? err.message : String(err);
        setState((s) => ({ phase: "failed", data: s.data, error, loading: false, at: s.at, reads: s.reads }));
      },
    );
    return () => {
      live = false;
    };
  }, [n, unauthorized]);
  return { ...state, reload: useCallback(() => setN((x) => x + 1), []) };
}

export function RoutingPage() {
  const { api, unauthorized } = useKit();
  const p = usePrivacy();
  const accounts = useTimedLoad(api.accounts);
  const settings = useTimedLoad(api.coreSettings);
  const chains = useTimedLoad(api.chains);
  const models = useTimedLoad(api.servedModels);
  const config = useTimedLoad(api.config);
  const status = useTimedLoad(api.status);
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

  const allLoads = [accounts, settings, chains, models, config, status];
  const primaryTimes = [accounts, settings, chains]
    .map((l) => l.at)
    .filter((at): at is number => at !== undefined);
  const allTimes = allLoads.map((l) => l.at).filter((at): at is number => at !== undefined);
  const lastAt = primaryTimes.length > 0 ? Math.min(...allTimes) : undefined;

  const list = useMemo(
    () =>
      accounts.data?.accounts.map((a) =>
        placed.over === accounts.data && placed.by[a.id] ? place(a, placed.by[a.id] ?? {}) : a,
      ) ?? [],
    [accounts.data, placed],
  );
  const running = useMemo(() => runningExtensions(status.data), [status.data]);
  const windows = useWindows(accounts.data ? list : undefined, running, refreshed);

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
  const fixed = async (reply: Promise<Reply<unknown>>): Promise<Outcome> => {
    const r = await reply;
    if (problem(r) === undefined) accounts.reload();
    return r;
  };
  const turnOn = (id: string) => fixed(api.setDisabled(id, false));
  const clearCooldown = (id: string) => fixed(api.resetCooldown(id));

  const reloadAll = () => {
    expireWindows();
    setRefreshed((n) => n + 1);
    for (const load of [accounts, settings, chains, models, config, status]) load.reload();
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
      <PageHead
        title={t("title")}
        actions={
          <>
            <Freshness at={lastAt} />
            <RefreshButton onClick={reloadAll} />
          </>
        }
      />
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
          {stale && <StaleNotice at={stale.at} error={stale.error} onRetry={reloadAll} />}
          <div class="routing-main">
            {accounts.data !== undefined && (
              <RoutePreview
                accounts={list}
                windows={windows}
                models={models.data?.models}
                chains={chains.data?.chains}
                version={`${accounts.reads}:${chains.reads}:${settings.reads}:${status.reads}`}
              />
            )}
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
                  windows={windows}
                  running={running}
                  weighted={weighted}
                  busy={saving > 0}
                  quietAllFixes={editorOpen}
                  change={change}
                  onTurnOn={turnOn}
                  onClearCooldown={clearCooldown}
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
