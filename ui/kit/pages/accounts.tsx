import { Fragment, type Ref, type RefObject } from "preact";
import { useEffect, useMemo, useRef, useState } from "preact/hooks";
import { type Account, type AccountChange, problem, runningExtensions } from "../api";
import { LINK_CHANGED } from "../api/devices";
import { Button, Empty, LinkButton, PlanPill, Search, Select, StateChip } from "../base";
import { Icon } from "../icons";
import { Kept } from "../kept";
import {
  AccountLine,
  billingOf,
  FixButton,
  groupedIds,
  LineBodyText,
  LineName,
  LinePick,
  type LineProps,
  type LineSelect,
  lineBody,
  lineFix,
  ProblemList,
  ProviderMark,
  providerColour,
  providerName,
  type QuotaList,
  type RunFix,
  StatePane,
  StateWord,
  StatusMark,
  sharedProblems,
  tryAgainWord,
  useFix,
  useNaming,
  useQuotaMembership,
  useQuotaRead,
  useShownAfter,
  useWindows,
} from "../parts";
import type { AccountStatus } from "../parts/status";
import { accountIdentities, usePrivacy } from "../privacy";
import { usePageRefresh } from "../refresh";
import { useRootMark } from "../rootMark";
import { strings } from "../strings";
import { BUSY_SHOWS_AFTER_MS, Notice, PageHead, useCoreEvents, useKit, useLoad, useThemeState } from "../ui";
import { LastShared } from "./accountComputers";
import { AccountPanel } from "./accountPanel";
import { usageQuery } from "./accountPanel.helpers";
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
  type ProviderPick,
  providerPick,
  type Section,
  type Show,
  sectionsOf,
} from "./accounts.helpers";
import { headsOf, SectionHead } from "./accountsSection";
import { offerUndo, readNow, turnedBy, UNDO_ABOUT, UNDO_TURN_MS } from "./accountsUndo";
import { TagDialog } from "./accountTags";
import { canTest, type TestState, useTests } from "./accountTest";
import { ConfigDialog } from "./configDialog";
import { READ_MS, staleOf } from "./home.helpers";
import { LinkedEmpty } from "./linkedEmpty";
import { NotSignedIn, notSignedIn, SignInLinks } from "./notSignedIn";
import { RenameDialog } from "./renameDialog";
import { RoundNotice, unreachable, useRound } from "./round";
import { dropOf } from "./routing.helpers";
import { type RowActionSet, RowActions, RowTest } from "./rowActions";
import { pageTitle } from "./titles";
import { useTurns, WatchInUse } from "./turns";

const t = strings("accounts", {
  add: "Add an account",
  loading: "Loading accounts…",
  failed: "Could not read the accounts.",
  emptyQuestion: "Which accounts do you pay for?",
  emptySentence:
    "Add a subscription or an API key. pluxy pools your accounts and moves on when one runs out.",
  find: "Find an account",
  findTagged: "Name, tag or service",
  shown: { one: "1 account shown", other: "{count} accounts shown" },
  show: "Show",
  all: "All",
  noMatch: 'No account matches "{search}".',
  clearSearch: "Clear search",
  searchAll: "Search all accounts",
  noneShown: "No account is in this list now.",
  showAll: "Show all accounts",
  sortBy: "Sort",
  sortOrder: "Order pluxy uses",
  sortName: "Name",
  sortNeeds: "Needs you first",
  sortOldest: "Oldest quota first",
  sortLeast: "Least quota left",
  select: "Select",
  selectAll: "Select all",
  selectShown: "Select shown",
  tags: "Tags…",
  tag: "Tag",
  allTags: "All tags",
  hiddenTag: "Tag {number}",
  clearSelection: "Clear",
  selectOne: "Select {name}",
  selected: { one: "{count} selected", other: "{count} selected" },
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
  removeText: {
    one: "pluxy deletes its saved sign-in. To use it again, add it again.",
    other: "pluxy deletes their saved sign-ins. To use them again, add them again.",
  },
  skippedHome: {
    one: "Skipped {count} account lent by your home.",
    other: "Skipped {count} accounts lent by your home.",
  },
  skipped: {
    one: "Skipped {count} account set in pluxy's settings file.",
    other: "Skipped {count} accounts set in pluxy's settings file.",
  },
  failure: "{name}: {error}",
  changed: "This account changed. Check it again before turning it on or off.",
  addTo: "Add another {provider} account",
  addShort: "Add another",
  pausedSelecting:
    "The list holds still while you select accounts. It follows pluxy again when you are done.",
  testAll: "Test all",
  testShown: "Test shown",
  testAllTip: "Tests each available account in this list. Providers may charge for test requests.",
  usedFirst: "{name} is used first for {provider}",
  orderBack: "The order is back as it was",
  renamed: "Renamed to {name}",
  notDone: "Could not change {name}",
  included: "Covered by your plan",
  costs: "Paid per use",
  runsLocally: "Runs on your own computer",
  otherAccess: "Other accounts",
  fromHome: "From your home",
});

export const ACCOUNTS_POLL_MS = 10_000;

const SEARCH_ABOVE = 6;

type View = "list" | "cards";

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
  skipped: string[];
  errors: string[];
}

function skippedRemoval(chosen: Account[]): string[] {
  const config = chosen.filter((a) => a.source === "config").length;
  const home = chosen.filter((a) => a.source === "home").length;
  const messages: string[] = [];
  if (config) messages.push(t("skipped", { count: config }));
  if (home) messages.push(t("skippedHome", { count: home }));
  return messages;
}

function AccountCard(props: LineProps) {
  const a = props.account;
  const s = props.status;
  const ids = [...accountIdentities(a), a.id];
  const body = lineBody(s, props.windows, props.saidAbove);
  const fix = lineFix(s, body, props.saidAbove);
  return (
    <li
      class="ac-card"
      data-part="account-card"
      data-group={s.group}
      data-status={s.kind}
      data-body={body}
      data-stale={props.miss ? "" : undefined}
      data-selected={props.select?.checked ? "" : undefined}
      data-picked={props.picked ? "" : undefined}
      style={{ "--b-colour": providerColour(a.extension) }}
    >
      <div class="ac-card-top">
        {props.select && <LinePick select={props.select} />}
        <LineName {...props} class="ac-card-name" />
        {props.plan && <PlanPill name={props.plan.name} step={props.plan.step} about={props.plan.about} />}
      </div>
      <div class="ac-card-state">
        <StateWord status={s} turn={props.turn} model={props.model} ids={ids} />
        {props.actions}
      </div>
      <LineBodyText {...props} body={body} ids={ids} />
      {(fix || a.source === "home") && (
        <div class="ac-card-fix">
          {a.source === "home" && <StateChip tone="info">{t("fromHome")}</StateChip>}
          {fix && (
            <FixButton account={a} fix={fix} name={props.name} quiet={props.quietFix} run={props.run} />
          )}
        </div>
      )}
    </li>
  );
}

function accessWord(group: PoolGroup): string {
  if (group.access === "subscription") return t("included");
  if (group.access !== "key") return t("otherAccess");
  const local = group.lines.every((l) => billingOf(l.account) === "local");
  return t(local ? "runsLocally" : "costs");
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

function SectionBlock(props: {
  section: Section;
  view: View;
  now: number;
  requests: (id: string) => number | undefined;
  quietFix: (id: string) => boolean;
  run: RunFix;
  select?: Selection;
  saidAbove: ReadonlySet<string>;
  tests: ReadonlyMap<string, TestState>;
  actions: (line: Line) => RowActionSet;
  pick?: string;
  hrefOf: (id: string) => string;
}) {
  const { section: s, now, select } = props;
  const p = usePrivacy();
  const id = sectionId(s);
  const heads =
    props.view === "list"
      ? headsOf(
          linesOf([s]).filter(
            (l) => lineBody(l.status, l.windows, props.saidAbove.has(l.account.id)) === "windows",
          ),
        )
      : [];
  const headed = heads.length > 0;
  const Row = props.view === "cards" ? AccountCard : AccountLine;
  return (
    <section class="al-section" data-part="account-provider" aria-labelledby={id}>
      <SectionHead section={s} heads={heads} id={id} now={now}>
        {s.extension && (
          <a
            class="al-section-add"
            href={`#/add-account?provider=${encodeURIComponent(s.extension)}`}
            aria-label={t("addTo", { provider: s.name })}
            title={t("addTo", { provider: s.name })}
          >
            <Icon name="plus" size={14} />
            <span class="al-section-add-text">{t("addShort")}</span>
          </a>
        )}
      </SectionHead>
      {s.groups.map((group) => (
        <Fragment key={group.key + group.access}>
          <ul
            aria-label={s.groups.length > 1 ? accessWord(group) : undefined}
            class={props.view === "cards" ? "ac-cards" : "al-rows"}
            data-part="account-pool"
            data-pool={group.key}
            data-headed={headed ? "" : undefined}
          >
            {group.lines.map((line) => (
              <Row
                key={line.account.id}
                account={line.account}
                name={line.name}
                tags={p.on ? undefined : line.account.tags?.join(" · ")}
                href={props.hrefOf(line.account.id)}
                picked={props.pick === line.account.id}
                status={line.status}
                turn={line.turn}
                model={s.model}
                plan={line.plan}
                windows={line.windows}
                windowsState={line.windowsState}
                miss={line.miss}
                requests={props.requests(line.account.id)}
                now={now}
                quietFix={props.quietFix(line.account.id)}
                saidAbove={props.saidAbove.has(line.account.id)}
                run={props.run}
                select={lineSelect(select, line)}
                found={
                  <RowTest
                    state={props.tests.get(line.account.id)}
                    mask={(text) => p.text(text, [...accountIdentities(line.account), line.account.id])}
                  />
                }
                actions={<RowActions account={line.account} name={line.name} actions={props.actions(line)} />}
              />
            ))}
          </ul>
        </Fragment>
      ))}
    </section>
  );
}

const sectionId = (s: Pick<Section, "extension">) =>
  `accounts-${s.extension.replace(/[^a-z0-9-]/gi, "-") || "other"}`;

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

function Facts(props: {
  facts: Fact[];
  total: number;
  showing?: Show;
  provider?: ProviderPick;
  allButton: Ref<HTMLButtonElement>;
  onShow: (show?: Show) => void;
  onShowAll: () => void;
}) {
  const { provider, facts } = props;
  if (facts.length < 2 && props.showing === undefined && !provider) return null;
  return (
    <fieldset class="accounts-filter" data-part="account-facts">
      <legend class="sr-only">{t("show")}</legend>
      <button
        ref={props.allButton}
        type="button"
        class="accounts-fact"
        aria-pressed={props.showing === undefined && !provider ? "true" : "false"}
        onClick={props.onShowAll}
      >
        {t("all")}
        <span class="accounts-fact-n">{props.total}</span>
      </button>
      {provider && (
        <button
          type="button"
          class="accounts-fact"
          data-part="account-provider-pick"
          aria-pressed="true"
          title={t("showAll")}
          onClick={props.onShowAll}
        >
          <ProviderMark extension={provider.extension} size="small" />
          <span class="accounts-fact-name">{provider.name}</span>
          <span class="accounts-fact-n">{linesOf(provider.sections).length}</span>
          <Icon name="close" size={12} />
        </button>
      )}
      {facts.map((fact) => {
        const { show } = fact;
        const on = show === props.showing;
        return (
          <button
            key={show}
            type="button"
            class="accounts-fact"
            data-part="account-fact"
            data-show={show}
            aria-pressed={on ? "true" : "false"}
            onClick={() => props.onShow(on ? undefined : show)}
          >
            <StatusMark group={SHOW_GROUP[show]} />
            {fact.text}
            <span class="accounts-fact-n">{fact.count}</span>
          </button>
        );
      })}
    </fieldset>
  );
}

const NONE_IN_USE: ReadonlySet<string> = new Set();

const SNAPSHOT_MS = 60_000;
const LIST_SETTLE_MS = 250;

function membershipChanged(data: unknown) {
  return (
    !!data &&
    typeof data === "object" &&
    (("old_state" in data && data.old_state === "none") || ("state" in data && data.state === "none"))
  );
}

const LIST_EVENTS = [
  "account.changed",
  "quota.updated",
  "request.finished",
  "devices.changed",
  "package.changed",
  "config.changed",
  LINK_CHANGED,
  "core.started",
];

function NoAccounts({ services }: { services: readonly string[] }) {
  const link = useLoad("link", useKit().api.linkStatus);
  useCoreEvents([LINK_CHANGED], link.reload);
  if (link.phase === "loading") return <StatePane kind="loading" title={t("loading")} rows={0} />;
  if (link.data?.state === "linked")
    return <LinkedEmpty link={link.phase === "ready" ? link.data : undefined} />;
  return (
    <>
      <Empty
        question={t("emptyQuestion")}
        sentence={t("emptySentence")}
        actions={
          <LinkButton href="#/add-account" variant="primary" icon="plus">
            {t("add")}
          </LinkButton>
        }
      />
      <NotSignedIn services={services} />
    </>
  );
}

function useAccountList(active: boolean) {
  const { api } = useKit();
  const quotaList = useRef<QuotaList>(undefined);
  const loads = {
    accounts: () => {
      pending.current.delete("accounts");
      const started = Date.now();
      const reply = api.accounts(AbortSignal.timeout(READ_MS));
      quotaList.current = { started, reply };
      queueMicrotask(() => {
        quotaList.current = undefined;
      });
      return reply;
    },
    status: api.status,
    week: () => api.usage(usageQuery({ hourly: true })),
    chains: api.chains,
    packages: api.packages,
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
  const settling = useRef<ReturnType<typeof setTimeout>>(undefined);
  useEffect(
    () => () => {
      clearTimeout(settling.current);
      settling.current = undefined;
    },
    [watching],
  );
  const followed = useCoreEvents(LIST_EVENTS, (signal) => {
    if (!watching) return;
    if (signal.kind === "resync") {
      pending.current.clear();
      void again();
      return;
    }
    const { type, data } = signal.event;
    pending.current.add("accounts");
    if (type === LINK_CHANGED || (type === "account.changed" && membershipChanged(data))) {
      settling.current ??= setTimeout(() => {
        settling.current = undefined;
        if (!pending.current.has("accounts")) return;
        pending.current.clear();
        void again();
      }, LIST_SETTLE_MS);
    }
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
  return { reads, run, again, quotaList };
}

interface Landing {
  on: RefObject<HTMLElement | null>;
  scroll?: boolean;
  ifLost?: boolean;
}

const isFocusLost = () => document.activeElement === null || document.activeElement === document.body;

function useAccountPool() {
  const [selecting, setSelecting] = useState(false);
  useRootMark("selecting", selecting);
  const [acting, setActing] = useState<BatchAction>();
  const round = useAccountList(!selecting && acting === undefined);
  const { accounts, status, week, chains, packages } = round.reads;
  const list = accounts.data?.accounts;
  useQuotaMembership(accounts.phase === "ready" ? list : undefined);
  const naming = useNaming(list);
  const running = useMemo(() => runningExtensions(status.data), [status.data]);
  const statusFailed = status.phase === "failed" && status.data === undefined;
  const windows = useWindows(list, running, undefined, () => round.quotaList.current);
  const turns = useTurns(week.data?.models, list);
  const [inUse, setInUse] = useState<ReadonlySet<string>>(NONE_IN_USE);
  usePageRefresh({ paused: selecting ? t("pausedSelecting") : undefined });
  const now = Date.now();
  const pool = sectionsOf({
    accounts: list ?? [],
    windows,
    running,
    statusFailed,
    safeMode: status.data?.safe_mode,
    chains: chains.data?.chains,
    packages: packages.data?.packages,
    now,
    mask: (_, a) => naming.of(a),
    turns,
    inUse: (a) => inUse.has(a.id),
  });
  const batch = { selecting, setSelecting, acting, setActing };
  return { round, naming, statusFailed, windows, now, pool, setInUse, batch };
}

export function AccountsPage() {
  const data = useAccountPool();
  return <AccountList data={data} />;
}

function AccountList({ data }: { data: ReturnType<typeof useAccountPool> }) {
  const { round, naming, statusFailed, windows, now, pool, setInUse, batch } = data;
  const { selecting, setSelecting, acting, setActing } = batch;
  const { reads, run, again } = round;
  const { accounts, status, week, chains, packages } = reads;
  const list = accounts.data?.accounts;
  const busy = acting !== undefined;
  const { api, toasts, unauthorized } = useKit();
  const themes = useThemeState();
  const p = usePrivacy();
  const [query, setQuery] = useState("");
  const [tag, setTag] = useState("");
  const [tagging, setTagging] = useState<Account[]>();
  const tags = useMemo(() => {
    const choices = new Set(list?.flatMap((a) => a.tags ?? []));
    if (tag) choices.add(tag);
    return [...choices].sort();
  }, [list, tag]);
  const [address, setAddress] = useAddress();
  const [checked, setChecked] = useState<Set<string>>(new Set());
  const [asking, setAsking] = useState<{ chosen: Account[]; targets: Account[] }>();
  const [renaming, setRenaming] = useState<Account>();
  const [report, setReport] = useState<Report>();
  const view: View = themes?.resolved?.layout?.list === "cards" ? "cards" : "list";
  const runFix = useFix(again);
  const tests = useTests(again);
  const readQuota = useQuotaRead();

  useEffect(() => {
    if (list?.length === 0) setSelecting(false);
  }, [list]);

  const allButton = useRef<HTMLButtonElement>(null);
  const find = useRef<HTMLSpanElement>(null);
  const selectButton = useRef<HTMLButtonElement>(null);
  const doneButton = useRef<HTMLButtonElement>(null);
  const [landing, setLanding] = useState<Landing>();
  useEffect(() => {
    if (!landing || (landing.ifLost && !isFocusLost())) return;
    const target = landing.on.current ?? document.querySelector<HTMLElement>("h1");
    target?.focus({ preventScroll: !landing.scroll });
  }, [landing]);
  const filterTag = (next: string) => {
    setTag(next);
    setChecked(new Set());
  };
  const showAll = () => {
    setAddress({ sort: address.sort, pick: address.pick });
    setLanding({ on: allButton, scroll: true });
  };
  const focusSearch = () => find.current?.querySelector("input")?.focus();

  const sections = tag || query ? arrange(pool, { tag, query, hideTags: p.on, sort: "order" }) : pool;
  const all = linesOf(sections);
  const provider = providerPick(sections, address.provider);
  const picked = provider?.sections ?? sections;
  const shown = arrange(picked, { query: "", show: address.show, sort: address.sort });
  const visible = linesOf(shown);
  const ordered = visible.map((l) => l.account);
  const firstRepairId = firstNeeding(shown)?.account.id;
  const repairs = firstNeeding(pool) !== undefined;

  const requests = new Map<string, number>();
  for (const g of week.data?.accounts ?? []) requests.set(g.name, g.total_requests);
  const weekCount = (id: string) => (week.data ? (requests.get(id) ?? 0) : undefined);
  const selected = ordered.filter((a) => checked.has(a.id));
  const filtered = !!tag || !!query.trim() || !!address.show || !!provider;
  const allVisibleSelected = ordered.length > 0 && selected.length === ordered.length;
  useEffect(() => {
    if (selected.length !== checked.size) setChecked(new Set(selected.map((a) => a.id)));
  }, [checked, selected]);

  const undoing = useRef<Promise<void>>(undefined);
  const refocus = () => void again().then(() => setLanding({ on: doneButton, ifLost: true }));
  const failure = (why: string, a?: Account) =>
    a ? p.text(t("failure", { name: naming.of(a), error: why }), accountIdentities(a)) : why;

  const askRemoval = (chosen: Account[]) => {
    const targets = batchTargets(chosen, "remove");
    if (targets.length) setAsking({ chosen, targets });
    else setReport({ skipped: skippedRemoval(chosen), errors: [] });
  };

  const runBatch = async (action: BatchAction, chosen: Account[] = selected, until?: Date) => {
    setAsking(undefined);
    setTagging(undefined);
    setActing(action);
    setReport(undefined);
    await undoing.current;
    if (typeof action === "string") toasts?.withdraw(UNDO_ABOUT);
    const turns = action === "turnOff" || action === "turnOn";
    const before = turns ? await readNow(api) : undefined;
    if (before?.kind === "unauthorized") return unauthorized();
    const targets = batchTargets(chosen, action);
    const errors: string[] = [];
    const removed = new Set<string>();
    const turned: Account[] = [];
    const current = new Map((before?.kind === "read" ? before.accounts : chosen).map((a) => [a.id, a]));
    for (const a of targets) {
      const previous = current.get(a.id);
      if (action === "turnOff" && previous?.disabled) continue;
      if (turns && (!previous || (a.pause_revision && a.pause_revision !== previous.pause_revision))) {
        errors.push(failure(t("changed"), a));
        continue;
      }
      let why: string | undefined;
      try {
        const r =
          typeof action === "object"
            ? await api.setAccount(a.id, action)
            : action === "remove"
              ? await api.removeAccount(a.id)
              : action === "clearCooldown"
                ? await api.resetCooldown(a.id)
                : await api.setDisabled(
                    a.id,
                    action === "turnOff",
                    until,
                    a.pause_revision ?? previous?.pause_revision,
                  );
        if (r.status === 401) {
          unauthorized();
          return;
        }
        why = problem(r);
        if (turns && why === undefined) turned.push(r.body?.account ?? a);
      } catch (error) {
        why = String(error);
      }
      if (why !== undefined) errors.push(failure(why, a));
      else if (action === "remove") removed.add(a.id);
    }
    setChecked((old) => new Set([...old].filter((id) => !removed.has(id))));
    if (turns && !selecting && toasts && errors[0]) {
      toasts.show({ kind: "note", tone: "bad", title: errors[0] });
    } else setReport({ skipped: action === "remove" ? skippedRemoval(chosen) : [], errors });
    setActing(undefined);
    refocus();
    if (!toasts || !before) return;
    offerUndo(turnedBy(before, { off: action === "turnOff", accounts: turned, until }), {
      api,
      toasts,
      unauthorized,
      failure,
      nameOf: naming.of,
      running: (undone) => {
        undoing.current = undone;
      },
      onDone: () => {
        setReport(undefined);
        refocus();
      },
    });
  };

  const fix: RunFix = async (a, action) => {
    if (action !== "turnOn") return runFix(a, action);
    await runBatch("turnOn", [a]);
    return undefined;
  };

  const failedToast = (title: string, why: string, a: Account) =>
    toasts?.show({ kind: "note", tone: "bad", title, body: p.text(why, [...accountIdentities(a), a.id]) });
  const change = async (a: Account, to: AccountChange) => {
    const r = await api
      .setAccount(a.id, { ...to, settings_revision: a.settings_revision })
      .catch(unreachable);
    if (r.status === 401) {
      unauthorized();
      return undefined;
    }
    const why = problem(r);
    if (why !== undefined) failedToast(t("notDone", { name: naming.of(a) }), why, a);
    await again();
    return why === undefined ? (r.body?.account ?? a) : undefined;
  };
  const useFirst = async (a: Account, priority: number) => {
    const updated = await change(a, { priority });
    if (!updated) return;
    toasts?.show({
      kind: "undo",
      about: `order:${a.id}`,
      stays: UNDO_TURN_MS,
      title: t("usedFirst", { name: naming.of(a), provider: providerName(a.extension) }),
      undo: () =>
        void change(updated, { priority: a.priority ?? null }).then(
          (done) => done && toasts.show({ kind: "note", tone: "good", title: t("orderBack") }),
        ),
    });
  };
  const openHash = (id: string) => accountsHash({ ...address, pick: id });
  const opened = selecting ? undefined : visible.find((l) => l.account.id === address.pick);
  useEffect(() => {
    if (
      opened &&
      document.activeElement?.matches(".al-sections :focus-visible, .accounts-find input:focus-visible")
    ) {
      document.querySelector<HTMLElement>(".dsplit > .dpane")?.focus({ preventScroll: true });
    }
  }, [opened?.account.id]);
  const closePanel = () => {
    const name = document.querySelector<HTMLElement>('.dsplit-main [aria-current="true"]');
    setAddress({ ...address, pick: undefined });
    requestAnimationFrame(() => name?.focus());
  };
  const actionsFor = (line: Line, panel = false): RowActionSet => {
    const a = line.account;
    const own = a.source === "login";
    const fix = line.status.fix;
    const hasCheck =
      fix?.kind === "run" &&
      fix.run === "checkQuota" &&
      (panel || lineBody(line.status, line.windows) !== "windows");
    return {
      all: list,
      open: () => {
        location.hash = openHash(a.id);
      },
      ...(!line.status.shared && !hasCheck && { quota: windows.get(a.id), readQuota }),
      turn: (_, off, until) => runBatch(off ? "turnOff" : "turnOn", [a], until),
      ...(canTest(a, line.status) && { test: () => tests.run([a]) }),
      firstAction() {
        if (!own || (line.status.group !== "serving" && line.status.group !== "waiting")) return undefined;
        const priority = dropOf(list ?? [], a.id, { edge: "first" });
        return priority === undefined ? undefined : () => useFirst(a, priority);
      },
      ...(!p.on && { tags: () => setTagging([a]) }),
      ...(own && { rename: () => setRenaming(a), remove: () => askRemoval([a]) }),
    };
  };

  const stopSelecting = () => {
    setLanding({ on: selectButton, scroll: document.activeElement?.matches(":focus-visible") });
    setSelecting(false);
    setChecked(new Set());
    setReport(undefined);
  };
  const batchButton = (action: BatchAction) => ({
    busy: acting === action,
    disabled: acting === undefined ? selected.length === 0 : acting !== action,
  });
  const tick = (id: string, on: boolean) =>
    setChecked((old) => {
      const next = new Set(old);
      if (on) next.add(id);
      else next.delete(id);
      return next;
    });
  const toggleVisible = () => setChecked(new Set(allVisibleSelected ? [] : ordered.map((a) => a.id)));

  const hasAccounts = !!list && list.length > 0;
  const head = (
    <PageHead
      title={pageTitle("accounts")}
      actions={
        <span class="frame-keep">
          <LinkButton
            href="#/add-account"
            icon="plus"
            variant={hasAccounts && !repairs ? "primary" : "secondary"}
          >
            {t("add")}
          </LinkButton>
        </span>
      }
    />
  );
  if (accounts.phase === "loading") {
    return (
      <>
        {head}
        <div class="accounts-page al-list">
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
        <div class="accounts-page al-list">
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
        <div class="accounts-page al-list">
          <NoAccounts services={unsigned} />
        </div>
      </>
    );
  }

  const snapshots = { accounts, status, week, chains, packages };
  const stale = staleOf(Object.values(snapshots));
  const unread = [
    statusFailed ? t("statusUnread") : "",
    week.phase === "failed" && week.data === undefined ? t("weekUnread") : "",
  ].filter(Boolean);
  const problems = sharedProblems(visible);
  const saidAbove = groupedIds(problems);
  const testable = visible.filter((l) => canTest(l.account, l.status)).map((l) => l.account);
  const searchable = list.length > SEARCH_ABOVE || query !== "";
  const facts = factsLine({
    lines: all,
    showing: address.show,
    available: query ? linesOf(pool).filter((l) => !tag || l.account.tags?.includes(tag)) : all,
  });
  const select = selecting
    ? { checked, busy, tick, label: (name: string) => t("selectOne", { name }) }
    : undefined;

  return (
    <>
      {head}
      <WatchInUse accounts={list} tell={setInUse} />
      <RoundNotice reads={snapshots} unread={unread} ids={list.flatMap(accountIdentities)} onRetry={run} />
      <div class="dsplit-host">
        <div class="dsplit" data-apart="" data-open={opened ? "" : undefined}>
          <div
            class="accounts-page al-list dsplit-main"
            data-view={view}
            data-selecting={selecting ? "" : undefined}
            data-stale={stale ? "" : undefined}
          >
            <div class="accounts-top">
              <Facts
                facts={facts}
                total={all.length}
                showing={address.show}
                provider={provider}
                allButton={allButton}
                onShow={(show) => setAddress({ show, sort: address.sort, pick: address.pick })}
                onShowAll={showAll}
              />
              {(searchable || tags.length > 0) && (
                <span class="accounts-find" ref={find}>
                  {searchable && (
                    <Search
                      label={t("find")}
                      placeholder={tags.length && !p.on ? t("findTagged") : undefined}
                      value={query}
                      onInput={(value) => {
                        setQuery(value);
                        if (address.pick) setAddress({ ...address, pick: undefined });
                      }}
                      onKeyDown={(e) => {
                        if (e.key === "Enter" && !e.isComposing && !selecting && ordered[0])
                          location.hash = openHash(ordered[0].id);
                      }}
                    />
                  )}
                  {tags.length > 0 && (
                    <Select
                      size="small"
                      label={t("tag")}
                      prefix={tag ? t("tag") : undefined}
                      disabled={busy}
                      value={tag}
                      onChange={filterTag}
                      options={[
                        { value: "", label: t("allTags") },
                        ...tags.map((value, i) => ({
                          value,
                          label: p.on ? t("hiddenTag", { number: i + 1 }) : value,
                        })),
                      ]}
                    />
                  )}
                  <span class="sr-only" role="status">
                    {t("shown", { count: visible.length })}
                  </span>
                </span>
              )}
              <div class="accounts-tools">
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
                      { value: "oldest", label: t("sortOldest") },
                      { value: "least", label: t("sortLeast") },
                    ]}
                  />
                )}
                {testable.length >= 2 && (
                  <Button
                    size="small"
                    variant="ghost"
                    icon="zap"
                    title={t("testAllTip")}
                    disabled={selecting}
                    onClick={() => tests.run(testable)}
                  >
                    {t(filtered ? "testShown" : "testAll")}
                  </Button>
                )}
                {(list.length >= 2 || selecting) && (
                  <Button
                    buttonRef={selectButton}
                    size="small"
                    icon="check"
                    pressed={selecting}
                    disabled={busy}
                    onClick={selecting ? stopSelecting : () => setSelecting(true)}
                  >
                    {t("select")}
                  </Button>
                )}
              </div>
            </div>

            {report && (report.skipped.length > 0 || report.errors.length > 0) && (
              <div class="accounts-report">
                {report.skipped.map((message) => (
                  <Notice key={message} tone="muted">
                    {message}
                  </Notice>
                ))}
                {report.errors.map((error) => (
                  <Notice key={error} tone="danger">
                    {error}
                  </Notice>
                ))}
              </div>
            )}

            <ProblemList problems={problems} now={now} run={fix} />

            {shown.length === 0 ? (
              query.trim() !== "" ? (
                <Empty
                  question={t("noMatch", { search: query })}
                  sentence=""
                  actions={
                    <>
                      <Button
                        onClick={() => {
                          setQuery("");
                          focusSearch();
                        }}
                      >
                        {t("clearSearch")}
                      </Button>
                      {(tag || address.show !== undefined || provider) && (
                        <Button
                          onClick={() => {
                            if (tag) filterTag("");
                            setAddress({ sort: address.sort });
                            focusSearch();
                          }}
                        >
                          {t("searchAll")}
                        </Button>
                      )}
                    </>
                  }
                />
              ) : (
                <Empty
                  question={t("noneShown")}
                  sentence=""
                  actions={
                    <Button
                      onClick={() => {
                        if (tag) filterTag("");
                        showAll();
                      }}
                    >
                      {t("showAll")}
                    </Button>
                  }
                />
              )
            ) : (
              <Kept by={[data, p, address, view, checked, tests.results, ...visible]}>
                {() => (
                  <div class="al-sections">
                    {shown.map((section) => (
                      <SectionBlock
                        key={section.extension}
                        section={section}
                        view={view}
                        now={now}
                        requests={weekCount}
                        quietFix={(id) => firstRepairId !== undefined && id !== firstRepairId}
                        run={fix}
                        select={select}
                        saidAbove={saidAbove}
                        tests={tests.results}
                        actions={actionsFor}
                        pick={opened?.account.id}
                        hrefOf={openHash}
                      />
                    ))}
                  </div>
                )}
              </Kept>
            )}

            {!tag &&
              query.trim() === "" &&
              address.show === undefined &&
              !provider &&
              unsigned.length > 0 && (
                <div class="al-section">
                  <SignInLinks services={unsigned} />
                </div>
              )}

            {selecting && (
              <div class="accounts-batch" data-part="batch" role="toolbar" aria-label={t("actions")}>
                <span class="accounts-batch-count num" aria-live="polite">
                  {t("selected", { count: selected.length })}
                </span>
                {selected.length > 0 && !asking && <LastShared all={list} accounts={selected} />}
                <div class="accounts-batch-actions">
                  {ordered.length > 0 && (
                    <Button variant="ghost" size="small" disabled={busy} onClick={toggleVisible}>
                      {allVisibleSelected ? t("clearSelection") : t(filtered ? "selectShown" : "selectAll")}
                    </Button>
                  )}
                  {!p.on && (
                    <Button
                      size="small"
                      disabled={busy || !selected.length}
                      onClick={() => setTagging(selected)}
                    >
                      {t("tags")}
                    </Button>
                  )}
                  <Button size="small" {...batchButton("turnOn")} onClick={() => runBatch("turnOn")}>
                    {t("turnOn")}
                  </Button>
                  <Button size="small" {...batchButton("turnOff")} onClick={() => runBatch("turnOff")}>
                    {t("turnOff")}
                  </Button>
                  <Button
                    size="small"
                    {...batchButton("clearCooldown")}
                    onClick={() => runBatch("clearCooldown")}
                  >
                    {t("clearCooldown")}
                  </Button>
                  <Button
                    size="small"
                    variant="danger"
                    {...batchButton("remove")}
                    onClick={() => askRemoval(selected)}
                  >
                    {t("remove")}
                  </Button>
                  <Button
                    buttonRef={doneButton}
                    size="small"
                    variant="primary"
                    disabled={busy}
                    onClick={stopSelecting}
                  >
                    {t("done")}
                  </Button>
                </div>
              </div>
            )}
          </div>
          {opened && (
            <AccountPanel
              key={JSON.stringify([opened.account.id, opened.account.extension, opened.account.source])}
              line={opened}
              model={sections.find((x) => x.extension === opened.account.extension)?.model}
              quota={windows.get(opened.account.id)}
              now={now}
              requests={weekCount(opened.account.id)}
              test={tests.results.get(opened.account.id)}
              actions={actionsFor(opened, true)}
              run={fix}
              reread={() => void again()}
              close={closePanel}
            />
          )}
        </div>
      </div>
      {asking && (
        <ConfigDialog
          title={
            asking.targets.length === 1 && asking.targets[0]
              ? t("removeOne", { name: naming.of(asking.targets[0]) })
              : t("removeMany", { count: asking.targets.length })
          }
          close={() => setAsking(undefined)}
        >
          <p>{t("removeText", { count: asking.targets.length })}</p>
          <LastShared all={list} accounts={asking.targets} />
          <div class="actions">
            <Button variant="danger" onClick={() => runBatch("remove", asking.chosen)}>
              {t("removeNow")}
            </Button>
            <Button onClick={() => setAsking(undefined)}>{t("cancel")}</Button>
          </div>
        </ConfigDialog>
      )}
      {tagging && !p.on && (
        <TagDialog
          accounts={tagging}
          tags={tags}
          close={() => setTagging(undefined)}
          apply={(change) => void runBatch(change, tagging)}
        />
      )}
      {renaming && (
        <RenameDialog
          account={renaming}
          name={naming.of(renaming)}
          close={() => setRenaming(undefined)}
          saved={(label, before, saved) => {
            void again();
            toasts?.show({
              kind: "undo",
              about: `name:${renaming.id}`,
              title: t("renamed", { name: p.id(label) }),
              undo: () => void change(saved, { label: before.label ?? null }),
            });
          }}
        />
      )}
    </>
  );
}
