import { useCallback, useEffect, useMemo, useRef, useState } from "preact/hooks";
import { type Account, type AccountChange, problem, runningExtensions } from "../api";
import type { Reply } from "../host";
import { splitHash } from "../nav";
import {
  expireWindows,
  StaleNotice,
  StatePane,
  tryAgainWord,
  useFix,
  useNaming,
  useNow,
  useQuotaMembership,
  useShownAfter,
  useWindows,
} from "../parts";
import { accountIdentities, usePrivacy } from "../privacy";
import type { ReadName } from "../reads";
import { usePageRefresh, useTurnedSource } from "../refresh";
import { strings } from "../strings";
import { BUSY_SHOWS_AFTER_MS, type Loaded, PageHead, useCoreEvents, useKit, useLoad } from "../ui";
import { linesOf, sectionsOf } from "./accounts.helpers";
import { UNDO_TURN_MS } from "./accountsUndo";
import { type Asked, AskMore, modelChoices, RouteAsk, useRoute } from "./routeAsk";
import { RoutePicture } from "./routePicture";
import { type Placing, paidStep } from "./routePicture.helpers";
import { Fallbacks } from "./routingFallbacks";
import { SettingsColumn } from "./settingGroup";
import { SettingsSchemaContext } from "./settingsSchema";
import { KeepConversations, StrategyChoice } from "./strategyChoice";
import { pageTitle } from "./titles";
import { ruleSentence } from "./whoMayUse";
import { callerOfKey, callersOf, changeOf, livingRule, type UseRule } from "./whoMayUse.helpers";

const t = strings("routing", {
  loading: "Loading the order…",
  failed: "Could not read the order.",
  orderHeading: "Account order",
  noAccounts: "No accounts yet.",
  noAccountsText: "Add an account first. Then this page shows which one pluxy uses first, and why.",
  add: "+ Add an account",
  noModels: "Your accounts offer no models yet.",
  noModelsText: "Turn on an account, or sign in to it again, and its models show up here.",
  openAccounts: "Open Accounts",
  routing: "Working out the order…",
  routeFailed: "Could not work out the order.",
  moved: "Moved {name}",
  undone: "The order is back as it was",
  notMoved: "Could not change the order",
  partial: "Only part of the order changed",
  notRuled: "Could not change who may use it",
  ruled: "{name}: {who}",
  everyTool: "every tool may use it",
  unruled: "Who may use it is as it was",
  paid: "Fallback added for {model}",
  notPaid: "Could not add the fallback",
  advanced: "Advanced rules",
  advancedAbout: "retries, timeouts, and what tools are told",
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

const ACCOUNT_EVENTS = ["account.changed", "package.changed", "config.changed", "core.started"];

function askedInAddress(): string {
  if (typeof location === "undefined") return "";
  return new URLSearchParams(splitHash(location.hash).query).get("model") ?? "";
}

export function RoutingPage() {
  const { api, toasts, unauthorized } = useKit();
  const p = usePrivacy();
  const accounts = useTimedLoad("accounts", api.accounts);
  const settings = useTimedLoad("settings", api.coreSettings);
  const chains = useTimedLoad("chains", api.chains);
  const models = useTimedLoad("models", api.servedModels);
  const config = useTimedLoad("settingsFile", api.config);
  const status = useTimedLoad("status", api.status);
  const packages = useTimedLoad("packages", api.packages);
  const week = useTimedLoad("week", () => api.usage("since=7d"));
  const keys = useTimedLoad("keys", api.clientKeys);
  const schema = useLoad("settings", api.settingsSchema);
  const [yaml, setYaml] = useState(false);
  const [wanted, setWanted] = useState<{ model: string }>();
  const [refreshed, setRefreshed] = useState(0);
  const [saving, setSaving] = useState(0);
  const [asked, ask] = useState<Asked>(() => ({
    tool: "",
    model: askedInAddress(),
    account: "",
    session: "",
  }));
  const allLoads = [accounts, settings, chains, models, config, status, packages];

  useCoreEvents(ACCOUNT_EVENTS, accounts.reload);

  const list = useMemo(() => accounts.data?.accounts ?? [], [accounts.data]);
  useQuotaMembership(accounts.phase === "ready" ? accounts.data?.accounts : undefined);
  const running = useMemo(() => runningExtensions(status.data), [status.data]);
  const windows = useWindows(accounts.data ? list : undefined, running, refreshed);
  const naming = useNaming(list);
  const now = useNow();
  const lines = new Map(
    linesOf(
      sectionsOf({
        accounts: list,
        windows,
        running,
        statusFailed: status.phase === "failed" && status.data === undefined,
        safeMode: status.data?.safe_mode,
        chains: chains.data?.chains,
        packages: packages.data?.packages,
        now,
        mask: (_, a) => naming.of(a),
      }),
    ).map((l) => [l.account.id, l]),
  );

  const choices = modelChoices({
    served: models.data?.models,
    used: week.data?.models,
    chains: chains.data?.chains,
  });
  const first = week.phase === "loading" ? undefined : choices[0]?.id;
  useEffect(() => {
    if (first) ask((a) => (a.model ? a : { ...a, model: first }));
  }, [first]);
  const callers = useMemo(() => callersOf(keys.data?.keys ?? []), [keys.data]);
  const caller = asked.tool ? callerOfKey(callers, asked.tool) : undefined;
  const {
    result,
    error: routeError,
    reload: routeAgain,
  } = useRoute(
    asked,
    caller ? asked.tool : "",
    `${accounts.reads}:${chains.reads}:${settings.reads}:${status.reads}`,
  );
  const plan = result?.plan;

  const identities = list.flatMap(accountIdentities);
  const failed = (title: string, why: string) => {
    toasts?.show({ kind: "note", tone: "bad", title, body: p.text(why, identities) });
  };
  const queue = useRef<Promise<unknown>>(Promise.resolve());
  const saved = <T,>(work: () => Promise<T>): Promise<T> => {
    setSaving((n) => n + 1);
    const done = queue.current.then(work).finally(() => {
      setSaving((n) => n - 1);
      accounts.reload();
    });
    queue.current = done.catch(() => {});
    return done;
  };
  type Move = { account: Account; priority: number };
  const afterMove = useRef(new WeakMap<Account, Move>());
  const update = async (account: Account, change: AccountChange, fail: (why: string) => void) => {
    const reply = await api.setAccount(account.id, {
      ...change,
      settings_revision: account.settings_revision,
    });
    if (reply.status === 401) {
      unauthorized();
      return;
    }
    const why = problem(reply);
    if (why !== undefined) {
      fail(why);
      return;
    }
    return reply.body?.account ?? account;
  };
  const setPriorities = (changes: Move[], moved?: string): Promise<void> =>
    saved(async () => {
      const restore: Move[] = [];
      let reason: string | undefined;
      for (const { account, priority } of changes) {
        const updated = await update(account, { priority }, (why) => {
          reason = why;
        });
        if (!updated) {
          if (!reason) return;
          if (!restore.length || !moved) return failed(t(restore.length ? "partial" : "notMoved"), reason);
          break;
        }
        const back = { account: updated, priority: account.priority ?? 0 };
        afterMove.current.set(account, back);
        restore.push(back);
      }
      if (!moved) {
        toasts?.show({ kind: "note", tone: "good", title: t("undone") });
        return;
      }
      toasts?.show({
        kind: "undo",
        about: "order",
        stays: UNDO_TURN_MS,
        title: reason ? t("partial") : t("moved", { name: naming.byId(moved) }),
        body: p.text(reason, identities),
        undo: () => void setPriorities(restore),
      });
    });
  const place = async (changes: Placing[], moved: string) => {
    const writes: Move[] = [];
    for (const { id, priority } of changes) {
      const account = lines.get(id)?.account;
      if (!account) return;
      writes.push({ account, priority });
    }
    await setPriorities(writes, moved);
  };
  const setWeight = (account: Account, weight: number | null) =>
    saved(async () => {
      const move = afterMove.current.get(account);
      const updated = await update(move?.account ?? account, { weight }, (why) => failed(t("notMoved"), why));
      if (move && updated) move.account = updated;
    });
  const setRule = (account: Account, rule: UseRule) =>
    saved(() => update(account, changeOf(rule), (why) => failed(t("notRuled"), why)));
  const rule = async (id: string, next: UseRule) => {
    const account = list.find((a) => a.id === id);
    if (!account) return;
    const before = livingRule(account);
    const updated = await setRule(account, next);
    if (!updated) return;
    toasts?.show({
      kind: "undo",
      about: "order",
      stays: UNDO_TURN_MS,
      title: t("ruled", {
        name: naming.of(account),
        who: ruleSentence(next, callers, p.id) ?? t("everyTool"),
      }),
      undo: () =>
        void setRule(updated, before).then(
          (done) => done && toasts.show({ kind: "note", tone: "good", title: t("unruled") }),
        ),
    });
  };
  const usePaid = async (model: string, provider: string) => {
    const reply = await api.saveChain(model, paidStep(model, provider), chains.data?.etag);
    if (reply.status === 401) return unauthorized();
    if (reply.status === 409) return setYaml(true);
    const why = problem(reply);
    if (why !== undefined) failed(t("notPaid"), why);
    else toasts?.show({ kind: "note", tone: "good", title: t("paid", { model }) });
    chains.reload();
  };
  const fix = useFix(() => {
    accounts.reload();
    status.reload();
    packages.reload();
  });

  const reloadAll = () => {
    expireWindows();
    setRefreshed((n) => n + 1);
    for (const load of [...allLoads, week, keys]) load.reload();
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
  usePageRefresh({ stale: stale !== undefined || routeError !== undefined });
  const isYaml = yaml || config.data?.format === "yaml";
  const routing = settings.data?.routing;
  const picture = () => {
    if (accounts.phase === "loading") return <StatePane kind="loading" title={t("loading")} />;
    if (accounts.data === undefined)
      return (
        <StatePane
          kind="failed"
          title={t("failed")}
          details={accounts.error}
          primary={{ label: tryAgainWord(), onClick: reloadAll }}
        />
      );
    if (list.length === 0)
      return (
        <StatePane kind="empty" title={t("noAccounts")} primary={{ label: t("add"), href: "#/add-account" }}>
          {t("noAccountsText")}
        </StatePane>
      );
    if (!asked.model && choices.length === 0 && models.phase !== "loading" && week.phase !== "loading")
      return (
        <StatePane
          kind="empty"
          title={t("noModels")}
          primary={{ label: t("openAccounts"), href: "#/accounts" }}
        >
          {t("noModelsText")}
        </StatePane>
      );
    return (
      <>
        <RouteAsk
          asked={asked}
          ask={ask}
          tools={week.data?.keys}
          used={week.data?.models}
          served={models.data?.models}
          chains={chains.data?.chains}
          keys={keys.data?.keys}
        />
        {routeError !== undefined && result && (
          <StaleNotice of={[{ what: "route" }]} at={result.at} error={routeError} onRetry={routeAgain} />
        )}
        {routeError !== undefined && !plan && (
          <StatePane
            kind="failed"
            title={t("routeFailed")}
            details={routeError}
            primary={{ label: tryAgainWord(), onClick: routeAgain }}
          />
        )}
        {plan ? (
          <RoutePicture
            plan={plan}
            accounts={list}
            lines={lines}
            naming={naming}
            now={now}
            busy={saving > 0}
            stale={routeError !== undefined}
            waitMs={routing?.max_wait_ms ?? 0}
            tellsReset={routing?.quota_response_mode === "usage-limit"}
            fallbacks={!isYaml && !chains.data?.home && chains.data !== undefined}
            place={place}
            setWeight={setWeight}
            usePaid={usePaid}
            callers={callers}
            caller={caller}
            rule={rule}
            editFallback={(model) => setWanted({ model })}
            run={fix}
          />
        ) : (
          routeError === undefined && <StatePane kind="loading" title={t("routing")} rows={3} />
        )}
        <AskMore asked={asked} ask={ask} accounts={list} naming={naming} />
      </>
    );
  };
  return (
    <SettingsSchemaContext.Provider value={schema.data?.settings}>
      <PageHead title={pageTitle("routing")} />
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
            <section
              class="routing-picture card"
              data-part="route-picture"
              aria-labelledby="routing-picture-h"
            >
              <h2 id="routing-picture-h" class="sr-only">
                {t("orderHeading")}
              </h2>
              {picture()}
            </section>
            {settings.data && (
              <aside class="routing-side">
                <StrategyChoice
                  settings={settings.data}
                  format={config.data?.format}
                  reload={settings.reload}
                />
                <KeepConversations
                  settings={settings.data}
                  format={config.data?.format}
                  reload={settings.reload}
                />
                <p class="routing-advanced">
                  <a href="#/routing-rules">{t("advanced")}</a>
                  <span>{t("advancedAbout")}</span>
                </p>
              </aside>
            )}
            <Fallbacks
              chains={chains}
              accounts={list}
              models={models.data?.models}
              running={running}
              yaml={isYaml}
              onYaml={() => setYaml(true)}
              wanted={wanted}
              onRetry={reloadAll}
            />
          </div>
        </SettingsColumn>
      )}
    </SettingsSchemaContext.Provider>
  );
}
