import { type ComponentChildren, Fragment } from "preact";
import { useCallback, useEffect, useMemo, useRef, useState } from "preact/hooks";
import { problem, runningExtensions } from "../api";
import { usePageFrame } from "../appFrame";
import { Button, Empty, LinkButton, PlanPill, Search, SegmentedControl, Select, StateChip } from "../base";
import { answerWithin, type Reply } from "../host";
import { Icon } from "../icons";
import {
  AccountLine,
  accountHref,
  FixButton,
  type LineSelect,
  MiniWindow,
  ProviderMark,
  plainLine,
  providerColour,
  type RunFix,
  StatePane,
  StatusLine,
  StatusMark,
  staleWords,
  tryAgainWord,
  useFix,
  useNaming,
  useShownAfter,
  useWindows,
} from "../parts";
import { type AccountStatus, routingFix } from "../parts/status";
import { accountIdentities, usePrivacy } from "../privacy";
import type { PageDef } from "../shell";
import { strings } from "../strings";
import { BUSY_SHOWS_AFTER_MS, Notice, PageHead, useCoreEvents, useKit, usePoll, useThemeState } from "../ui";
import {
  type Address,
  accountsAddress,
  accountsHash,
  arrange,
  type BatchAction,
  batchTargets,
  type Fact,
  factsLine,
  firstNeeding,
  type Line,
  linesOf,
  type PoolGroup,
  type Section,
  type Show,
  sectionsOf,
} from "./accounts.helpers";
import { ConfigDialog } from "./configDialog";
import { type Read, staleOf, usageQuery } from "./home.helpers";
import { READ_MS } from "./homeInFlight";
import { NotSignedIn, notSignedIn } from "./notSignedIn";

const t = strings("accounts", {
  title: "Accounts",
  tab: "All accounts",
  add: "Add an account",
  loading: "Loading accounts…",
  failed: "Could not read the accounts.",
  readLate: "pluxy did not answer in time.",
  emptyQuestion: "Which accounts do you pay for?",
  emptySentence:
    "Add a subscription or an API key. pluxy pools your accounts and moves on when one runs out.",
  find: "Find an account",
  view: "Show accounts as",
  viewList: "List",
  viewCards: "Cards",
  noMatch: 'No account matches "{search}".',
  clearSearch: "Clear search",
  noneShown: "No account is in this list now.",
  showAll: "Show all accounts",
  showOnly: "Show only these",
  sortBy: "Sort",
  sortOrder: "Order pluxy uses",
  sortName: "Name",
  sortNeeds: "Needs you first",
  select: "Select",
  selectAll: "Select all",
  clearSelection: "Clear",
  selectOne: "Select {name}",
  selected: { one: "{count} selected", other: "{count} selected" },
  selectedHidden: "{count} selected, {hidden} not shown",
  statusUnread: "Could not check which AI services are running.",
  weekUnread: "Could not read this week's requests.",
  actions: "Actions for the selected accounts",
  turnOn: "Turn on",
  turnOff: "Turn off",
  clearCooldown: "Try again now",
  remove: "Remove…",
  removeNow: "Remove",
  done: "Done",
  cancel: "Cancel",
  removeOne: "Remove {name}?",
  removeMany: { one: "Remove {count} account?", other: "Remove {count} accounts?" },
  removeText: "pluxy deletes its saved sign-in. To use it again, add it again.",
  hiddenMany: {
    one: "{count} of them is not shown.",
    other: "{count} of them are not shown.",
  },
  skipped: {
    one: "Skipped {count} account set in pluxy's settings file.",
    other: "Skipped {count} accounts set in pluxy's settings file.",
  },
  failure: "{name}: {error}",
  addTo: "Add an account for {provider}",
  windowLeft: "{window} left",
  resetsHead: "Resets",
  about: "About {title}",
  fromHome: "From your home",
  sectionServing: "{serving} of {total} serving",
});

export const ACCOUNTS_POLL_MS = 10_000;

const unreachable = (error: unknown): Reply<never> => ({
  status: 0,
  error: { code: "unreachable", message: error instanceof Error ? error.message : String(error) },
});

function settleRead<T>(prev: Read<T>, r: Reply<T>, at: number): Read<T> {
  const error = problem(r);
  if (error === undefined) return { phase: "ready", data: r.body, at };
  return { phase: "failed", data: prev.data, error, status: r.status, at: prev.at };
}

export type Reads<T> = { [K in keyof T]: Read<T[K]> };

export function useRound<T extends Record<string, unknown>>(
  loads: { [K in keyof T]: () => Promise<Reply<T[K]>> },
  ms: number,
  active = true,
  due?: (key: keyof T, previous: Read<unknown>) => boolean,
) {
  const { unauthorized } = useKit();
  const [reads, setReads] = useState<Reads<T>>(
    () => Object.fromEntries(Object.keys(loads).map((k) => [k, { phase: "loading" }])) as Reads<T>,
  );
  const loadsRef = useRef(loads);
  loadsRef.current = loads;
  const inflight = useRef<Promise<void>>(undefined);
  const live = useRef(true);
  useEffect(() => {
    live.current = true;
    return () => {
      live.current = false;
    };
  }, []);
  const read = useCallback(
    (include?: (key: keyof T) => boolean): Promise<void> => {
      if (inflight.current) return inflight.current;
      const p = (async () => {
        const now = loadsRef.current;
        const keys: (keyof T)[] = [];
        for (const key in now) {
          if (Object.hasOwn(now, key) && (!include || include(key))) keys.push(key);
        }
        if (!keys.length) return;
        const replies = await Promise.all(
          keys.map(async (key) => ({ key, reply: await now[key]().catch(unreachable) })),
        );
        if (!live.current) return;
        if (replies.some(({ reply }) => reply.status === 401)) return unauthorized();
        const at = Date.now();
        setReads((prev) => {
          const next = { ...prev };
          for (const { key, reply } of replies) next[key] = settleRead(prev[key], reply, at);
          return next;
        });
      })().finally(() => {
        inflight.current = undefined;
      });
      inflight.current = p;
      return p;
    },
    [unauthorized],
  );
  const run = useCallback(() => read(), [read]);
  const again = useCallback(async () => {
    await inflight.current;
    if (live.current) await run();
  }, [run]);
  useEffect(() => {
    void run();
  }, [run]);
  usePoll(() => read(due && ((key) => due(key, reads[key]))), ms, active);
  return { reads, run, again };
}

export function RoundNotice(props: {
  reads: Read<unknown>[];
  unread: string[];
  ids: readonly string[];
  onRetry: () => unknown;
}) {
  const p = usePrivacy();
  const stale = staleOf(props.reads);
  if (!stale && props.unread.length === 0) return null;
  const error = stale?.error ?? props.reads.find((r) => r.phase === "failed")?.error;
  const words = [stale && staleWords(stale.at), ...props.unread].filter(Boolean).join(" ");
  return (
    <div class="stale-notice" data-part="round-notice" title={p.text(error, props.ids)}>
      <Notice tone="warn">
        {words} <Button onClick={props.onRetry}>{tryAgainWord()}</Button>
      </Notice>
    </div>
  );
}

const SEARCH_ABOVE = 6;

export const ACCOUNTS_VIEW_KEY = "pluxy.accounts.view";

type View = "list" | "cards";

function accountsStorage(): Storage | undefined {
  try {
    return (
      (typeof window !== "undefined" ? (window as { localStorage?: Storage }).localStorage : undefined) ??
      globalThis.localStorage
    );
  } catch {
    return undefined;
  }
}

function readStoredView(): View | undefined {
  try {
    const value = accountsStorage()?.getItem(ACCOUNTS_VIEW_KEY);
    return value === "list" || value === "cards" ? value : undefined;
  } catch {
    return undefined;
  }
}

function writeStoredView(view: View): void {
  try {
    accountsStorage()?.setItem(ACCOUNTS_VIEW_KEY, view);
  } catch {}
}

function AccountsSkeleton() {
  const shown = useShownAfter(BUSY_SHOWS_AFTER_MS);
  if (!shown) return null;
  return (
    <div class="accounts-skeleton" aria-hidden="true">
      <i class="accounts-skeleton-head" />
      {[0, 1, 2, 3, 4].map((i) => (
        <i key={i} class="accounts-skeleton-row" />
      ))}
    </div>
  );
}

interface Report {
  skipped: number;
  errors: string[];
}

export const listStatus = (s: AccountStatus): AccountStatus =>
  s.kind === "kept_aside" && !s.chain
    ? { ...s, sentence: undefined, fix: undefined }
    : s.kind === "quota_only"
      ? { ...s, sentence: undefined }
      : s;

function AccountCard(props: {
  line: Line;
  now: number;
  requests?: number;
  quietFix: boolean;
  run: RunFix;
  select?: LineSelect;
}) {
  const { line, now } = props;
  const a = line.account;
  const s = listStatus(line.status);
  const ids = [...accountIdentities(a), a.id];
  const quiet = (s.kind === "serving" || s.kind === "kept_aside") && !s.sentence;
  const hasReading = line.windows.some((w) => w.member?.usedPercent !== undefined);
  const waitingBars = s.group === "waiting" && hasReading;
  const bars = ((quiet || s.kind === "quota_only") && line.windows.length > 0) || waitingBars;
  const select = props.select;
  return (
    <li
      class="ac-card"
      data-part="account-card"
      data-group={s.group}
      data-status={s.kind}
      data-selected={select?.checked ? "" : undefined}
      style={{ "--b-colour": providerColour(a.extension) }}
    >
      <div class="ac-card-top">
        {select && (
          <label class="al-pick">
            <input
              type="checkbox"
              class="b-check"
              data-part="select"
              aria-label={select.label}
              checked={select.checked}
              disabled={select.disabled}
              onChange={(e) => select.onChange(e.currentTarget.checked)}
            />
          </label>
        )}
        <a class="ac-card-head" href={accountHref(a.id)}>
          <StatusMark group={s.group} />
          <span class="ac-card-name">{line.name}</span>
        </a>
        {line.plan && <PlanPill name={line.plan.name} step={line.plan.step} about={line.plan.about} />}
        {s.kind === "quota_only" && <StateChip tone="muted">{s.word}</StateChip>}
      </div>
      {bars ? (
        <div class="ac-card-windows">
          {s.kind !== "quota_only" && !waitingBars && <span class="sr-only">{s.word}. </span>}
          {line.windows.map((w) => (
            <MiniWindow key={w.seconds} label={w.label} member={w.member} now={now} />
          ))}
        </div>
      ) : quiet ? (
        <p class="ac-card-quiet">
          <span class="sr-only">{s.word}. </span>
          {plainLine({ requests: props.requests, key: a.kind === "api_key", windows: line.windowsState })}
        </p>
      ) : null}
      {(!quiet || waitingBars) && s.kind !== "quota_only" && (
        <div class="ac-card-note">
          <StatusLine status={s} ids={ids} chip={s.kind !== "serving"} />
        </div>
      )}
      {(s.fix || a.source === "home") && (
        <div class="ac-card-fix">
          {a.source === "home" && <StateChip tone="info">{t("fromHome")}</StateChip>}
          {s.fix && (
            <FixButton account={a} fix={s.fix} name={line.name} quiet={props.quietFix} run={props.run} />
          )}
        </div>
      )}
    </li>
  );
}

interface Selection {
  checked: ReadonlySet<string>;
  busy: boolean;
  tick: (id: string, on: boolean) => void;
  label: (name: string) => string;
}

const lineSelect = (select: Selection | undefined, line: Line): LineSelect | undefined =>
  select && {
    checked: select.checked.has(line.account.id),
    disabled: select.busy,
    label: select.label(line.name),
    onChange: (on) => select.tick(line.account.id, on),
  };

function GroupBlock(props: {
  group: PoolGroup;
  section: string;
  view: View;
  now: number;
  requests: (id: string) => number | undefined;
  quietFix: (id: string) => boolean;
  run: RunFix;
  select?: Selection;
}) {
  const { group, now, select } = props;
  const routing = group.key === "aside" ? routingFix() : undefined;
  const link = routing?.kind === "link" ? { href: routing.href, label: routing.label } : undefined;
  const heads = headsOf(group.lines);
  const hintId = `${props.section}-${group.key}-${group.access}-hint`;
  const [open, setOpen] = useState(false);
  return (
    <div class="accounts-pool" data-part="account-pool" data-pool={group.key}>
      <div class="accounts-pool-head">
        <span class="accounts-pool-label">
          <h3 class="accounts-pool-title">{group.title}</h3>
          <span class="accounts-pool-count num" aria-hidden="true">
            {group.lines.length}
          </span>
          {group.hint && (
            <button
              type="button"
              class="accounts-help"
              aria-label={t("about", { title: group.title })}
              aria-expanded={open ? "true" : "false"}
              aria-controls={hintId}
              title={group.hint}
              onClick={() => setOpen(!open)}
            >
              <Icon name="info" size={14} />
            </button>
          )}
        </span>
        {props.view === "list" && heads.length > 0 && (
          <span class="al-head" aria-hidden="true">
            <span class="al-head-windows">
              {heads.map((w) => (
                <span class="al-head-window" key={w.seconds}>
                  <span>{t("windowLeft", { window: w.label })}</span>
                  <span class="al-head-reset">{t("resetsHead")}</span>
                </span>
              ))}
            </span>
          </span>
        )}
        {group.hint && (
          <p class="accounts-pool-hint" id={hintId} hidden={!open}>
            {group.hint}
            {link && (
              <>
                {" "}
                <a href={link.href}>{link.label}</a>
              </>
            )}
          </p>
        )}
      </div>
      {props.view === "cards" ? (
        <ul class="ac-cards">
          {group.lines.map((line) => (
            <AccountCard
              key={line.account.id}
              line={line}
              now={now}
              requests={props.requests(line.account.id)}
              quietFix={props.quietFix(line.account.id)}
              run={props.run}
              select={lineSelect(select, line)}
            />
          ))}
        </ul>
      ) : (
        <ul class="al-rows" data-headed={heads.length > 0 ? "" : undefined}>
          {group.lines.map((line) => (
            <AccountLine
              key={line.account.id}
              account={line.account}
              name={line.name}
              status={listStatus(line.status)}
              plan={line.plan}
              windows={line.windows}
              windowsState={line.windowsState}
              requests={props.requests(line.account.id)}
              now={now}
              quietFix={props.quietFix(line.account.id)}
              run={props.run}
              select={lineSelect(select, line)}
            />
          ))}
        </ul>
      )}
    </div>
  );
}

const HEADED_WINDOWS = 2;

function headsOf(lines: Line[]): Line["windows"] {
  const heads = lines.find((l) => l.windows.length > 0)?.windows ?? [];
  const fits = (l: Line) =>
    l.windows.length <= HEADED_WINDOWS && l.windows.every((w, i) => w.label === heads[i]?.label);
  return lines.every(fits) ? heads : [];
}

function Emphasised(props: { text: string; figure: string; class: string }) {
  const at = props.text.indexOf(props.figure);
  if (at < 0) return <>{props.text}</>;
  return (
    <>
      {props.text.slice(0, at)}
      <span class={props.class}>{props.figure}</span>
      {props.text.slice(at + props.figure.length)}
    </>
  );
}

function SectionBlock(props: { section: Section; children: ComponentChildren }) {
  const s = props.section;
  const id = sectionId(s);
  return (
    <section
      class="accounts-section"
      data-part="account-provider"
      aria-labelledby={id}
      style={{ "--b-colour": providerColour(s.extension) }}
    >
      <header class="accounts-section-head">
        <span class="accounts-section-tile" aria-hidden="true">
          <ProviderMark extension={s.extension || undefined} />
        </span>
        <span class="accounts-section-who">
          <h2 class="accounts-section-name" id={id}>
            {s.name}
          </h2>
          <span class="accounts-section-meta">
            <span class="num">{t("sectionServing", { serving: s.serving, total: s.total })}</span>
            {s.plans.length > 0 && (
              <span class="accounts-section-plans">
                {s.plans.map((plan) => (
                  <PlanPill key={plan.name} name={plan.name} step={plan.step} about={plan.about} />
                ))}
              </span>
            )}
          </span>
        </span>
        {s.summary && (
          <span class="accounts-section-pool">
            {s.pool && (
              <span
                class="accounts-section-meter"
                data-level={s.pool.left <= 0 ? "out" : undefined}
                aria-hidden="true"
              >
                <span style={{ width: `${s.pool.left}%` }} />
              </span>
            )}
            <span class="accounts-section-sum">
              {s.pool ? (
                <Emphasised text={s.summary} figure={`${s.pool.left}%`} class="accounts-section-left num" />
              ) : (
                s.summary
              )}
            </span>
          </span>
        )}
        {s.extension && (
          <a
            class="accounts-section-add"
            href={`#/add-account?provider=${encodeURIComponent(s.extension)}`}
            aria-label={t("addTo", { provider: s.name })}
            title={t("addTo", { provider: s.name })}
          >
            <Icon name="plus" size={16} />
          </a>
        )}
      </header>
      {props.children}
    </section>
  );
}

const sectionId = (s: Section) => `accounts-${s.extension.replace(/[^a-z0-9-]/gi, "-") || "other"}`;

function useAddress(): [Address, (a: Address) => void] {
  const [address, setAddress] = useState<Address>(() => accountsAddress(location.hash));
  useEffect(() => {
    const read = () => {
      if (/^#\/?accounts(\?|$)/.test(location.hash)) setAddress(accountsAddress(location.hash));
    };
    window.addEventListener("hashchange", read);
    return () => window.removeEventListener("hashchange", read);
  }, []);
  const change = (a: Address) => {
    setAddress(a);
    history.replaceState(history.state, "", accountsHash(a));
  };
  return [address, change];
}

const SHOW_GROUP: Record<Show, AccountStatus["group"]> = {
  needs: "needs",
  serving: "serving",
  waiting: "waiting",
  unchecked: "unchecked",
  aside: "aside",
  quota: "aside",
  off: "off",
};

function Facts(props: { facts: Fact[]; showing?: Show; onShow: (show?: Show) => void }) {
  return (
    <p class="accounts-facts" data-part="account-facts">
      {props.facts.map((fact, i) => {
        const show = fact.show;
        const on = show !== undefined && show === props.showing;
        const words = <Emphasised text={fact.text} figure={String(fact.count)} class="accounts-fact-n num" />;
        return (
          <Fragment key={fact.text}>
            {show === undefined ? (
              <span class="accounts-fact" data-total="">
                {words}
              </span>
            ) : (
              <button
                type="button"
                class="accounts-fact"
                data-part="account-fact"
                data-show={show}
                aria-pressed={on ? "true" : "false"}
                title={on ? t("showAll") : t("showOnly")}
                onClick={() => props.onShow(on ? undefined : show)}
              >
                <StatusMark group={SHOW_GROUP[show]} />
                {words}
              </button>
            )}
            {i < props.facts.length - 1 && (
              <>
                <span class="sr-only">, </span>
                <span class="accounts-fact-sep" aria-hidden="true">
                  {" · "}
                </span>
              </>
            )}
          </Fragment>
        );
      })}
    </p>
  );
}

const SNAPSHOT_MS = 60_000;
const LIST_EVENTS = [
  "account.changed",
  "quota.updated",
  "request.finished",
  "devices.changed",
  "package.changed",
  "config.changed",
  "link.changed",
  "core.started",
];

function useAccountList(active: boolean) {
  const { api } = useKit();
  const bounded = <T,>(request: Promise<Reply<T>>) => answerWithin(request, READ_MS, t("readLate"));
  const loads = {
    accounts: () => bounded(api.accounts()),
    status: () => bounded(api.status()),
    week: () => bounded(api.usage(usageQuery())),
    chains: () => bounded(api.chains()),
    packages: () => bounded(api.packages()),
  };
  const pending = useRef(new Set<keyof typeof loads>());
  const [visible, setVisible] = useState(true);
  useEffect(() => {
    const changed = () => setVisible(document.visibilityState === "visible");
    changed();
    document.addEventListener("visibilitychange", changed);
    return () => document.removeEventListener("visibilitychange", changed);
  }, []);
  const watching = active && visible;
  const followed = useCoreEvents(LIST_EVENTS, (signal) => {
    if (!watching) return;
    if (signal.kind === "resync") {
      pending.current.clear();
      void again();
      return;
    }
    const { type } = signal.event;
    pending.current.add("accounts");
    if (type === "request.finished" || type === "devices.changed") {
      pending.current.add("week");
      return;
    }
    if (type === "quota.updated" || type === "account.changed") return;
    pending.current.add("status");
    pending.current.add("packages");
    if (type !== "package.changed") {
      pending.current.add("chains");
      pending.current.add("week");
    }
  });
  const { reads, run, again } = useRound(loads, ACCOUNTS_POLL_MS, watching, (key, prev) => {
    const changed = pending.current.delete(key);
    return changed || !followed || prev.phase === "failed" || Date.now() - (prev.at ?? 0) >= SNAPSHOT_MS;
  });
  const paused = useRef(false);
  useEffect(() => {
    if (watching && paused.current) {
      pending.current.clear();
      void again();
    }
    paused.current = !watching;
  }, [watching, again]);
  return { reads, run, again };
}

export function AccountsPage() {
  const { api, unauthorized } = useKit();
  const themes = useThemeState();
  const p = usePrivacy();
  const [selecting, setSelecting] = useState(false);
  const [busy, setBusy] = useState(false);
  const { reads, run, again } = useAccountList(!selecting && !busy);
  const { accounts, status, week, chains, packages } = reads;
  const list = accounts.data?.accounts;
  const naming = useNaming(list);
  const running = useMemo(() => runningExtensions(status.data), [status.data]);
  const statusFailed = status.phase === "failed" && status.data === undefined;
  const [query, setQuery] = useState("");
  const [address, setAddress] = useAddress();
  const [checked, setChecked] = useState<Set<string>>(new Set());
  const [asking, setAsking] = useState(false);
  const [report, setReport] = useState<Report>();
  const themeList = themes?.resolved?.layout?.list;
  const [storedView, setStoredView] = useState<View | undefined>(readStoredView);
  const view: View = storedView ?? (themeList === "cards" ? "cards" : "list");
  const switchView = (next: View) => {
    if (next === view) return;
    setStoredView(next);
    writeStoredView(next);
  };
  const fix = useFix(again);
  usePageFrame({ updated: accounts.at });

  useEffect(() => {
    if (list) setChecked((old) => new Set([...old].filter((id) => list.some((a) => a.id === id))));
  }, [list]);

  const windows = useWindows(list, running);
  const now = Date.now();
  const sections = sectionsOf({
    accounts: list ?? [],
    windows,
    running,
    statusFailed,
    chains: chains.data?.chains,
    packages: packages.data?.packages,
    now,
    mask: (_, a) => naming.of(a),
  });
  const all = linesOf(sections);
  const shown = arrange(sections, { query, show: address.show, sort: address.sort });
  const ordered = linesOf(shown).map((l) => l.account);
  const firstRepairId = firstNeeding(sections)?.account.id;

  const requests = new Map<string, number>();
  for (const g of week.data?.accounts ?? []) requests.set(g.name, g.total_requests);
  const weekCount = (id: string) => (week.data ? (requests.get(id) ?? 0) : undefined);
  const selected = (list ?? []).filter((a) => checked.has(a.id));
  const shownIds = new Set(ordered.map((a) => a.id));
  const hidden = selected.filter((a) => !shownIds.has(a.id)).length;
  const allVisibleSelected = ordered.length > 0 && ordered.every((a) => checked.has(a.id));

  const runBatch = async (action: BatchAction) => {
    setAsking(false);
    setBusy(true);
    setReport(undefined);
    const targets = batchTargets(selected, action);
    const errors: string[] = [];
    const removed = new Set<string>();
    for (const a of targets) {
      let why: string | undefined;
      try {
        const r =
          action === "remove"
            ? await api.removeAccount(a.id)
            : action === "clearCooldown"
              ? await api.resetCooldown(a.id)
              : await api.setDisabled(a.id, action === "turnOff");
        if (r.status === 401) {
          unauthorized();
          return;
        }
        why = problem(r);
      } catch (error) {
        why = String(error);
      }
      if (why !== undefined)
        errors.push(p.text(t("failure", { name: naming.of(a), error: why }), accountIdentities(a)));
      else if (action === "remove") removed.add(a.id);
    }
    setChecked((old) => new Set([...old].filter((id) => !removed.has(id))));
    setReport({ skipped: selected.length - targets.length, errors });
    setBusy(false);
    void again();
  };

  const stopSelecting = () => {
    setSelecting(false);
    setChecked(new Set());
    setReport(undefined);
  };
  const tick = (id: string, on: boolean) =>
    setChecked((old) => {
      const next = new Set(old);
      if (on) next.add(id);
      else next.delete(id);
      return next;
    });
  const toggleVisible = () =>
    setChecked((old) => {
      const next = new Set(old);
      for (const a of ordered) {
        if (allVisibleSelected) next.delete(a.id);
        else next.add(a.id);
      }
      return next;
    });

  const hasAccounts = !!list && list.length > 0;
  const head = (
    <PageHead
      title={t("title")}
      actions={
        <>
          {hasAccounts && (
            <SegmentedControl
              label={t("view")}
              choices={[
                { value: "list", label: t("viewList") },
                { value: "cards", label: t("viewCards") },
              ]}
              value={view}
              onChange={switchView}
            />
          )}
          <LinkButton
            href="#/add-account"
            icon="plus"
            variant={hasAccounts && firstRepairId === undefined ? "primary" : "secondary"}
          >
            {t("add")}
          </LinkButton>
        </>
      }
    />
  );
  if (accounts.phase === "loading") {
    return (
      <>
        {head}
        <div class="accounts-page">
          <StatePane kind="loading" title={t("loading")} rows={0} />
          <AccountsSkeleton />
        </div>
      </>
    );
  }
  if (!list || (accounts.phase === "failed" && list.length === 0)) {
    return (
      <>
        {head}
        <div class="accounts-page">
          <StatePane
            kind="failed"
            title={t("failed")}
            details={accounts.error}
            primary={{ label: tryAgainWord(), onClick: run }}
          />
        </div>
      </>
    );
  }
  const unsigned = notSignedIn(packages.data?.packages, list);
  if (list.length === 0) {
    return (
      <>
        {head}
        <div class="accounts-page">
          <Empty
            question={t("emptyQuestion")}
            sentence={t("emptySentence")}
            actions={
              <LinkButton href="#/add-account" variant="primary" icon="plus">
                {t("add")}
              </LinkButton>
            }
          />
          <NotSignedIn services={unsigned} />
        </div>
      </>
    );
  }

  const snapshots = [accounts, status, week, chains, packages];
  const stale = staleOf(snapshots);
  const unread = [
    statusFailed ? t("statusUnread") : "",
    week.phase === "failed" && week.data === undefined ? t("weekUnread") : "",
  ].filter(Boolean);
  const facts = factsLine({
    lines: all,
    services: sections.filter((s) => s.extension).length,
    now,
    showing: address.show,
  });
  const select = selecting
    ? { checked, busy, tick, label: (name: string) => t("selectOne", { name }) }
    : undefined;

  return (
    <>
      {head}
      <RoundNotice reads={snapshots} unread={unread} ids={list.flatMap(accountIdentities)} onRetry={run} />
      <div
        class="accounts-page"
        data-view={view}
        data-selecting={selecting ? "" : undefined}
        data-stale={stale ? "" : undefined}
      >
        <div class="accounts-top">
          <Facts facts={facts} showing={address.show} onShow={(show) => setAddress({ ...address, show })} />
          <div class="accounts-tools">
            {(list.length > SEARCH_ABOVE || query !== "") && (
              <span class="accounts-find">
                <Search label={t("find")} value={query} onInput={setQuery} />
              </span>
            )}
            {list.length >= 2 && (
              <Select
                label={t("sortBy")}
                prefix={t("sortBy")}
                size="small"
                value={address.sort}
                onChange={(sort) => setAddress({ ...address, sort })}
                options={[
                  { value: "order", label: t("sortOrder") },
                  { value: "name", label: t("sortName") },
                  { value: "needs", label: t("sortNeeds") },
                ]}
              />
            )}
            {list.length >= 2 && !selecting && (
              <Button variant="secondary" size="small" icon="check" onClick={() => setSelecting(true)}>
                {t("select")}
              </Button>
            )}
          </div>
        </div>

        {report && (report.skipped > 0 || report.errors.length > 0) && (
          <div class="accounts-report">
            {report.skipped > 0 && <Notice tone="muted">{t("skipped", { count: report.skipped })}</Notice>}
            {report.errors.map((error) => (
              <Notice key={error} tone="danger">
                {error}
              </Notice>
            ))}
          </div>
        )}

        {shown.length === 0 ? (
          query.trim() !== "" ? (
            <Empty
              question={t("noMatch", { search: query })}
              sentence=""
              actions={<Button onClick={() => setQuery("")}>{t("clearSearch")}</Button>}
            />
          ) : (
            <Empty
              question={t("noneShown")}
              sentence=""
              actions={
                <Button onClick={() => setAddress({ ...address, show: undefined })}>{t("showAll")}</Button>
              }
            />
          )
        ) : (
          <div class="accounts-sections">
            {shown.map((section) => (
              <SectionBlock key={section.extension} section={section}>
                {section.groups.map((group) => (
                  <GroupBlock
                    key={group.key + group.access}
                    section={sectionId(section)}
                    group={group}
                    view={view}
                    now={now}
                    requests={weekCount}
                    quietFix={(id) => firstRepairId !== undefined && id !== firstRepairId}
                    run={fix}
                    select={select}
                  />
                ))}
              </SectionBlock>
            ))}
          </div>
        )}

        {query.trim() === "" && address.show === undefined && <NotSignedIn services={unsigned} />}

        {selecting && (
          <div class="accounts-batch" data-part="batch" role="toolbar" aria-label={t("actions")}>
            <span class="accounts-batch-count num" aria-live="polite">
              {hidden > 0
                ? t("selectedHidden", { count: selected.length, hidden })
                : t("selected", { count: selected.length })}
            </span>
            <div class="accounts-batch-actions">
              {ordered.length > 0 && (
                <Button variant="ghost" size="small" disabled={busy} onClick={toggleVisible}>
                  {allVisibleSelected ? t("clearSelection") : t("selectAll")}
                </Button>
              )}
              <Button size="small" disabled={busy || !selected.length} onClick={() => runBatch("turnOn")}>
                {t("turnOn")}
              </Button>
              <Button size="small" disabled={busy || !selected.length} onClick={() => runBatch("turnOff")}>
                {t("turnOff")}
              </Button>
              <Button
                size="small"
                disabled={busy || !selected.length}
                onClick={() => runBatch("clearCooldown")}
              >
                {t("clearCooldown")}
              </Button>
              <Button
                size="small"
                variant="danger"
                disabled={busy || !selected.length}
                onClick={() => setAsking(true)}
              >
                {t("remove")}
              </Button>
              <Button size="small" variant="primary" disabled={busy} onClick={stopSelecting}>
                {t("done")}
              </Button>
            </div>
          </div>
        )}
      </div>
      {asking && (
        <ConfigDialog
          title={
            selected.length === 1 && selected[0]
              ? t("removeOne", { name: naming.of(selected[0]) })
              : t("removeMany", { count: selected.length })
          }
          close={() => setAsking(false)}
        >
          <p>{t("removeText")}</p>
          {hidden > 0 && <p>{t("hiddenMany", { count: hidden })}</p>}
          <div class="actions">
            <Button variant="danger" onClick={() => runBatch("remove")}>
              {t("removeNow")}
            </Button>
            <Button onClick={() => setAsking(false)}>{t("cancel")}</Button>
          </div>
        </ConfigDialog>
      )}
    </>
  );
}

export const accountsPage = (): PageDef => ({
  id: "accounts",
  title: t("title"),
  label: t("tab"),
  render: () => <AccountsPage />,
});
