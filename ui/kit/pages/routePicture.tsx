import type { ComponentChildren } from "preact";
import { useEffect, useRef, useState } from "preact/hooks";
import type { Account, RouteLeftOut, RoutePlan } from "../api";
import { PlanPill, StateChip } from "../base";
import { extensionHref } from "../extensions/links";
import { Icon } from "../icons";
import {
  accountHref,
  FixButton,
  lineFix,
  MiniWindow,
  ProviderMark,
  providerName,
  type RunFix,
  type useNaming,
} from "../parts";
import { usePrivacy } from "../privacy";
import { rich, strings } from "../strings";
import { Time } from "../time";
import { Button, ConfirmButton, stateText } from "../ui";
import type { Line } from "./accounts.helpers";
import { useRowDrag } from "./routeDrag";
import {
  groupDrop,
  groupStep,
  handOrder,
  type Picture,
  type PictureGroup,
  type PictureRow,
  type Placing,
  pictureOf,
  putFirst,
} from "./routePicture.helpers";
import {
  answerText,
  asideText,
  notesOf,
  offText,
  outText,
  ruleText,
  stepText,
  VERDICT,
  viaText,
  whyText,
} from "./routeWords";
import { answerOf, triesOf } from "./routingPreview.helpers";
import { RuleMenu, ruleSentence } from "./whoMayUse";
import { type Caller, canRule, ruleOf, type UseRule } from "./whoMayUse.helpers";

const t = strings("routing.picture", {
  order: "Accounts a request tries, in order",
  drag: "Drag to change the order",
  up: "Move {name} up",
  down: "Move {name} down",
  noUp: "Already first",
  noDown: "Already last",
  fixed: "Set in the settings file",
  first: "First",
  next: "Then, when those are out",
  joinFirst: "Drop here to always use it first",
  joinLast: "Drop here to use it only when the others are out",
  auto: "pluxy orders these by itself. Drag an account up to always use it first, or down to keep it for last.",
  partly: "You placed some of these yourself. pluxy orders the rest within each part.",
  hand: "Drag to set the order. It is the same for every {provider} model.",
  alone: "This is your only {provider} account. With a second one, work goes on when it runs out.",
  addAnother: "Add another",
  stop: {
    one: "A request stops here: it tries at most 1 account.",
    other: "A request stops here: it tries at most {count} accounts.",
  },
  stopRule: "Change it in {rules}",
  rules: "Advanced rules",
  emptyStep: "No account can take this step right now.",
  trial: "On trial",
  trialWhy: "It was out; the next request tries it once to see if it's back.",
  crashedWhy: "A request here fails at once and moves on.",
  crashedBack: "A request here fails at once and moves on. pluxy tries the program again {when}.",
  ends: "When they are all out",
  endsNow: "The request fails",
  endsWait: "The request waits up to {time}, then fails",
  tells: "Your tool is told when the first limit resets.",
  useAside: "Then use {name}",
  useAsideAll: "Then use your API keys",
  useAsideQuestion: {
    one: "When the others are out, {model} requests go to {name}, which is paid per use.",
    other: "When the others are out, {model} requests go to your {count} API keys, which cost per use.",
  },
  useAsideNow: "Use it",
  another: "Then use another model",
  change: "Change the fallback",
  putFirst: "Use first",
  putFirstFor: "Use {name} first",
  putFirstQuestion: "{name} is paid per use. It would serve first, and your subscriptions would wait aside.",
  weight: "Weight {n}",
  weightOf: "Change {name}'s weight",
  weightLabel: "Weight",
  weightAbout: "It takes {n} shares of the requests. 0 takes none; empty is 1.",
  ruled: { one: "1 account left out by a setting", other: "{count} accounts left out by a setting" },
  notOffered: {
    one: "1 account doesn't offer this model",
    other: "{count} accounts don't offer this model",
  },
  keptHeading: "Accounts kept for other tools",
  open: "Open {provider}",
  find: "Find it in Extensions",
});

const RULES = "#/routing-rules";
const SETTLES_MS = 320;
const CLICK_LANDS_MS = 200;

export interface PictureProps {
  plan: RoutePlan;
  accounts: Account[];
  lines: ReadonlyMap<string, Line>;
  naming: ReturnType<typeof useNaming>;
  now: number;
  busy: boolean;
  stale: boolean;
  waitMs: number;
  tellsReset: boolean;
  fallbacks: boolean;
  place: (changes: Placing[], moved: string) => Promise<unknown>;
  setWeight: (account: Account, weight: number | null) => Promise<unknown>;
  usePaid: (model: string, provider: string) => Promise<unknown>;
  callers: readonly Caller[];
  caller?: Caller;
  rule: (id: string, rule: UseRule) => Promise<unknown>;
  editFallback: (model: string) => void;
  run: RunFix;
}

function useFocusBack() {
  const root = useRef<HTMLDivElement>(null);
  const wanted = useRef<string | undefined>(undefined);
  useEffect(() => {
    const moved = (e: FocusEvent) => {
      if (e.target instanceof HTMLElement && e.target.dataset.focusKey !== wanted.current)
        wanted.current = undefined;
    };
    document.addEventListener("focusin", moved);
    return () => document.removeEventListener("focusin", moved);
  }, []);
  useEffect(() => {
    const lost = document.activeElement === null || document.activeElement === document.body;
    if (!wanted.current || !lost) return;
    const found = [...(root.current?.querySelectorAll<HTMLButtonElement>("[data-focus-key]") ?? [])].find(
      (e) => e.dataset.focusKey === wanted.current,
    );
    const target = found?.disabled
      ? found.closest(".rp-arrows")?.querySelector<HTMLButtonElement>("button:not(:disabled)")
      : found;
    if (!target) return;
    wanted.current = target.dataset.focusKey;
    target.focus();
  });
  const want = (key: string) => {
    wanted.current = key;
  };
  return { root, want };
}

function Weight(props: { account: Account; name: string; save: PictureProps["setWeight"] }) {
  const { account: a } = props;
  const [text, setText] = useState<string>();
  const input = useRef<HTMLInputElement>(null);
  const button = useRef<HTMLButtonElement>(null);
  const editing = text !== undefined;
  useEffect(() => {
    if (editing) input.current?.focus();
  }, [editing]);
  const open = useRef<Account | undefined>(undefined);
  const finish = (save: boolean) => {
    if (text === undefined || !open.current) return;
    const base =
      a.settings_revision && a.settings_revision === open.current.settings_revision ? a : open.current;
    open.current = undefined;
    const next = text.trim() === "" ? null : Number(text);
    setText(undefined);
    if (save && (next === null || (Number.isInteger(next) && next >= 0)) && next !== (base.weight ?? null))
      void props.save(base, next);
  };
  const byKey = (save: boolean) => {
    finish(save);
    setTimeout(() => button.current?.focus());
  };
  if (!editing)
    return (
      <Button
        label={t("weightOf", { name: props.name })}
        buttonRef={button}
        onClick={() => {
          open.current = a;
          setText(a.weight === undefined ? "" : String(a.weight));
        }}
      >
        {t("weight", { n: a.weight ?? 1 })}
      </Button>
    );
  const shares = text.trim() === "" ? 1 : Number(text);
  return (
    <label class="rp-weight" data-part="field">
      <span class="label">{t("weightLabel")}</span>
      <input
        ref={input}
        data-slot="input"
        type="number"
        min="0"
        step="1"
        aria-label={t("weightOf", { name: props.name })}
        value={text}
        onInput={(e) => setText(e.currentTarget.value)}
        onBlur={() => setTimeout(() => finish(true), CLICK_LANDS_MS)}
        onKeyDown={(e) => {
          if (e.key !== "Enter" && e.key !== "Escape") return;
          e.preventDefault();
          byKey(e.key === "Enter");
        }}
      />
      <small class="hint">{t("weightAbout", { n: Number.isFinite(shares) ? shares : 1 })}</small>
    </label>
  );
}

function Who(
  props: { id: string; stored?: string; provider?: string } & Pick<PictureProps, "lines" | "naming">,
) {
  const name = props.naming.byId(props.id, props.stored);
  const plan = props.lines.get(props.id)?.plan;
  return (
    <span class="rp-who">
      <ProviderMark extension={props.provider} size="small" named />
      <a class="rp-name" href={accountHref(props.id)} title={name}>
        {name}
      </a>
      {plan && <PlanPill name={plan.name} step={plan.step} about={plan.about} />}
    </span>
  );
}

const tightest = (line: Line | undefined) =>
  line?.windows
    .filter((w) => w.member?.usedPercent !== undefined)
    .sort((a, b) => (b.member?.usedPercent ?? 0) - (a.member?.usedPercent ?? 0))[0];

function RowRule(
  props: { account?: Account; name: string } & Pick<PictureProps, "caller" | "callers" | "rule">,
) {
  const { account: a, caller, callers } = props;
  const p = usePrivacy();
  if (!a) return null;
  if (caller && canRule(a))
    return (
      <RuleMenu
        account={a}
        name={props.name}
        caller={caller}
        callers={callers}
        change={(r) => void props.rule(a.id, r)}
      />
    );
  const said = ruleSentence(ruleOf(a), callers, p.id);
  return said ? <span class="rp-rule">{said}</span> : null;
}

interface Moves {
  mode: "hand" | "groups";
  to: (id: string, direction: "up" | "down") => Placing[] | undefined;
  start: (id: string) => (e: PointerEvent) => void;
  dragging?: string;
  over?: string;
  settled?: string;
  want: (key: string) => void;
}

function Arrows(props: { account: Account; name: string; moves: Moves; place: PictureProps["place"] }) {
  const { account: a, name, moves } = props;
  return (
    <span class="rp-arrows">
      {(["up", "down"] as const).map((direction) => {
        const changes = moves.to(a.id, direction);
        const why = changes ? undefined : t(direction === "up" ? "noUp" : "noDown");
        const whyId = `route-${direction}-${a.id}`;
        return (
          <span key={direction} class="routing-arrow" data-direction={direction} title={why}>
            <Button
              variant="ghost"
              disabled={!changes}
              focusKey={`${direction} ${a.id}`}
              describedBy={why && whyId}
              label={t(direction, { name })}
              onClick={() => {
                if (!changes) return;
                moves.want(`${direction} ${a.id}`);
                void props.place(changes, a.id);
              }}
            >
              <Icon name="chevron" size={14} />
            </Button>
            {why && (
              <span id={whyId} hidden>
                {why}
              </span>
            )}
          </span>
        );
      })}
    </span>
  );
}

function Row(
  props: PictureProps & {
    row: PictureRow;
    group: PictureGroup;
    later: boolean;
    moves?: Moves;
  },
) {
  const { plan, row, moves } = props;
  const line = props.lines.get(row.id);
  const a = line?.account;
  const stored = row.kind === "in" ? row.entry.name : row.left.name;
  const name = props.naming.byId(row.id, stored);
  const takers = props.group.rows.filter((r) => r.kind === "in");
  const weightOf = (id: string) => props.lines.get(id)?.account.weight ?? 1;
  const entry = row.kind === "in" ? row.entry : undefined;
  const via = entry && viaText(plan, entry);
  const ext = entry?.extension;
  const limit = tightest(line);
  const fix = row.kind === "out" && line ? lineFix(line.status, "windows") : undefined;
  const provider = row.kind === "in" ? row.entry.provider : row.left.provider;
  const yours = moves && a && a.source !== "config";
  const over = moves?.mode === "hand" ? moves.over?.split(/:(.*)/) : undefined;
  return (
    <li
      class="rp-row"
      data-part="route-step"
      data-account={row.id}
      data-kind={row.kind}
      data-pick={entry?.pick}
      data-reason={row.kind === "out" ? row.left.reason : undefined}
      data-first={row.kind === "in" && row.position === 1 ? "" : undefined}
      data-beyond={row.kind === "in" && row.beyond ? "" : undefined}
      data-dragging={moves?.dragging === row.id ? "" : undefined}
      data-moved={moves?.settled === row.id ? "" : undefined}
      data-line={over?.[1] === row.id ? over[0] : undefined}
      data-drop={moves?.mode === "hand" ? row.id : undefined}
      data-halves={moves?.mode === "hand" ? "" : undefined}
    >
      {moves && (
        <span
          class="rp-grip"
          data-off={yours ? undefined : ""}
          title={yours ? t("drag") : t("fixed")}
          aria-hidden="true"
          onPointerDown={yours ? moves.start(row.id) : undefined}
        >
          {yours && <Icon name="grip" size={14} />}
        </span>
      )}
      <span class="rp-n num" aria-hidden="true">
        {row.kind === "in" ? (
          row.position
        ) : (
          <Icon name={row.left.reason === "disabled" ? "off" : "clock"} size={14} />
        )}
      </span>
      <Who id={row.id} stored={stored} provider={provider} lines={props.lines} naming={props.naming} />
      <span class="rp-why">
        {row.kind === "in"
          ? whyText({
              plan,
              entry: row.entry,
              place: takers.indexOf(row),
              size: takers.length,
              later: props.later,
              weight: weightOf(row.id),
              weights: takers.reduce((sum, r) => sum + weightOf(r.id), 0),
            })
          : outText(row.left, props.now)}
        {via && <span class="rp-via">{via}</span>}
        <RowRule account={a} name={name} caller={props.caller} callers={props.callers} rule={props.rule} />
      </span>
      {!(fix && !limit) && (
        <span class="rp-quota">
          {limit && <MiniWindow label={limit.label} member={limit.member} now={props.now} />}
        </span>
      )}
      <span class="rp-act" data-wide={fix && !limit ? "" : undefined}>
        {a && fix && <FixButton account={a} fix={fix} name={name} quiet run={props.run} />}
        {yours && plan.strategy === "weighted" && <Weight account={a} name={name} save={props.setWeight} />}
        {yours && <Arrows account={a} name={name} moves={moves} place={props.place} />}
        {moves && a?.source === "config" && (
          <a
            class="rp-file"
            href={`#/settings/config-file?account=${encodeURIComponent(a.id)}`}
            aria-label={t("fixed")}
            title={t("fixed")}
          >
            <Icon name="file" size={14} />
          </a>
        )}
      </span>
      {(entry?.check || ext) && (
        <span class="rp-flags">
          {entry?.check && (
            <span>
              <StateChip tone="warn">{t("trial")}</StateChip> {t("trialWhy")}
            </span>
          )}
          {ext && (
            <span>
              <StateChip tone="bad">{`${providerName(provider)}: ${stateText(ext.state, "extension")}`}</StateChip>{" "}
              {ext.until ? rich(t("crashedBack"), { when: <Time value={ext.until} /> }) : t("crashedWhy")}
            </span>
          )}
        </span>
      )}
    </li>
  );
}

function Rows(props: PictureProps & { groups: PictureGroup[]; moves?: Moves }) {
  const { groups, moves, plan } = props;
  const headed = plan.strategy !== "fill-first" && groups.length > 1;
  const stop = (
    <li class="rp-stop" data-part="route-stop">
      {t("stop", { count: triesOf(plan) })} {rich(t("stopRule"), { rules: <a href={RULES}>{t("rules")}</a> })}
    </li>
  );
  const edge = (which: "first" | "last") =>
    moves?.mode === "groups" && (
      <div
        class="rp-edge"
        aria-hidden="true"
        data-drop={which}
        data-over={moves.over === which ? "" : undefined}
      >
        {t(which === "first" ? "joinFirst" : "joinLast")}
      </div>
    );
  return (
    <div class="rp-groups" data-drag-list="" data-dragging={moves?.dragging ? "" : undefined}>
      {edge("first")}
      {groups.map((group, i) => {
        const key = `group:${group.priority}`;
        return (
          <div
            key={group.priority}
            class="rp-group"
            data-part="tier"
            data-priority={group.priority}
            data-drop={moves?.mode === "groups" ? key : undefined}
            data-over={moves?.over === key ? "" : undefined}
          >
            {headed && <h4 class="rp-group-head">{t(i === 0 ? "first" : "next")}</h4>}
            <ol class="rp-rows" aria-label={t("order")}>
              {group.rows.map((row) => (
                <>
                  {row.kind === "in" && row.stopBefore && stop}
                  <Row key={row.id} {...props} row={row} group={group} later={i > 0} moves={moves} />
                </>
              ))}
            </ol>
          </div>
        );
      })}
      {edge("last")}
    </div>
  );
}

function Aside(props: PictureProps & { left: RouteLeftOut; pool: Account[]; chained: boolean }) {
  const { left } = props;
  const a = props.lines.get(left.id)?.account;
  const name = props.naming.byId(left.id, left.name);
  const paid = a?.kind === "api_key";
  const out = left.reason !== "other_pool";
  const own = a?.source !== "config" && a?.extension === props.pool[0]?.extension && !out;
  const first = a && own ? putFirst(a, props.pool) : undefined;
  return (
    <li class="rp-row" data-part="route-aside" data-kind="aside" data-account={left.id}>
      <span class="rp-n" aria-hidden="true">
        <Icon name={paid ? "key" : "clock"} size={14} />
      </span>
      <Who
        id={left.id}
        stored={left.name}
        provider={left.provider}
        lines={props.lines}
        naming={props.naming}
      />
      <span class="rp-why">
        {out ? outText(left, props.now) : asideText(left, a?.kind)}
        <RowRule account={a} name={name} caller={props.caller} callers={props.callers} rule={props.rule} />
      </span>
      <span class="rp-act">
        {first &&
          (paid ? (
            <ConfirmButton
              variant="ghost"
              label={t("putFirstFor", { name })}
              question={t("putFirstQuestion", { name })}
              confirmLabel={t("putFirst")}
              onConfirm={() => props.place([first], left.id)}
            >
              {t("putFirst")}
            </ConfirmButton>
          ) : (
            <Button
              variant="ghost"
              label={t("putFirstFor", { name })}
              onClick={() => void props.place([first], left.id)}
            >
              {t("putFirst")}
            </Button>
          ))}
      </span>
    </li>
  );
}

function Kept(props: PictureProps & { left: RouteLeftOut }) {
  const { left } = props;
  const a = props.lines.get(left.id)?.account;
  const name = props.naming.byId(left.id, left.name);
  return (
    <li class="rp-row" data-part="route-kept" data-kind="aside" data-account={left.id}>
      <span class="rp-n" aria-hidden="true">
        <Icon name="lock" size={14} />
      </span>
      <Who
        id={left.id}
        stored={left.name}
        provider={left.provider}
        lines={props.lines}
        naming={props.naming}
      />
      <span class="rp-why">
        {outText(left, props.now)}
        <RowRule account={a} name={name} caller={props.caller} callers={props.callers} rule={props.rule} />
      </span>
    </li>
  );
}

const waitText = (ms: number) =>
  new Intl.NumberFormat("en", {
    style: "unit",
    unit: ms < 60_000 ? "second" : "minute",
    unitDisplay: "long",
    maximumFractionDigits: 1,
  }).format(ms / (ms < 60_000 ? 1000 : 60_000));

function Ends(props: PictureProps & { picture: Picture }) {
  const { plan, picture } = props;
  const chained = !!plan.chain?.length && !plan.virtual;
  const paid = picture.aside.filter(
    (left) =>
      left.reason === "other_pool" &&
      props.lines.get(left.id)?.account.kind === "api_key" &&
      left.provider === picture.pool[0]?.extension,
  );
  const only = paid.length === 1 && paid[0] ? props.naming.byId(paid[0].id, paid[0].name) : undefined;
  return (
    <section class="rp-ends" data-part="route-ends" aria-label={t("ends")}>
      <span class="rp-ends-icon" aria-hidden="true">
        <Icon name="off" size={14} />
      </span>
      <div class="rp-ends-body">
        <h4>{t("ends")}</h4>
        <p>
          {props.waitMs > 0 ? t("endsWait", { time: waitText(props.waitMs) }) : t("endsNow")}
          {". "}
          {props.tellsReset && t("tells")}
        </p>
        {props.fallbacks && !plan.virtual && (
          <div class="actions">
            {!chained && paid[0]?.provider && (
              <ConfirmButton
                variant="quiet"
                question={t("useAsideQuestion", { model: plan.model, count: paid.length, name: only ?? "" })}
                confirmLabel={t("useAsideNow")}
                onConfirm={() => props.usePaid(plan.model, paid[0]?.provider ?? "")}
              >
                {only ? t("useAside", { name: only }) : t("useAsideAll")}
              </ConfirmButton>
            )}
            <Button onClick={() => props.editFallback(plan.model)}>
              {t(chained ? "change" : "another")}
            </Button>
          </div>
        )}
      </div>
    </section>
  );
}

function Folded(props: { title: string; reason: string; children: ComponentChildren }) {
  return (
    <details class="rp-fold" data-part="route-left" data-reason={props.reason}>
      <summary>
        <Icon name="chevron" size={14} />
        {props.title}
      </summary>
      <ul class="rp-rows">{props.children}</ul>
    </details>
  );
}

export function RoutePicture(props: PictureProps) {
  const { plan, accounts, lines, naming } = props;
  const picture = pictureOf(plan, accounts);
  const { pool } = picture;
  const { root, want } = useFocusBack();
  const [settled, setSettled] = useState<string>();
  const timer = useRef<ReturnType<typeof setTimeout>>(undefined);
  useEffect(() => () => clearTimeout(timer.current), []);
  const mode = plan.strategy === "fill-first" ? "hand" : "groups";
  const inPool = new Set(pool.map((a) => a.id));
  const rivals = accounts.filter(
    (a) =>
      !inPool.has(a.id) &&
      !a.quota_only &&
      picture.aside.some((l) => l.id === a.id && l.reason === "other_pool"),
  );
  const place: PictureProps["place"] = (changes, moved) => {
    clearTimeout(timer.current);
    setSettled(moved);
    timer.current = setTimeout(() => setSettled(undefined), SETTLES_MS);
    return props.place(changes, moved);
  };
  const drag = useRowDrag((id, target) => {
    const changes = changesFor(id, target);
    if (changes) void place(changes, id);
  });
  const changesFor = (id: string, target: string): Placing[] | undefined => {
    if (target === "first" || target === "last") return groupDrop(pool, id, { edge: target }, rivals);
    const [kind, at = ""] = target.split(/:(.*)/);
    if (kind === "group") return groupDrop(pool, id, { group: Number(at) }, rivals);
    const from = pool.findIndex((a) => a.id === id);
    const beside = pool.findIndex((a) => a.id === at) + (kind === "after" ? 1 : 0);
    return handOrder(pool, id, beside > from ? beside - 1 : beside, rivals);
  };
  const moves: Moves | undefined = picture.movable
    ? {
        mode,
        to: (id, direction) =>
          mode === "groups"
            ? groupStep(pool, id, direction, rivals)
            : handOrder(pool, id, pool.findIndex((a) => a.id === id) + (direction === "up" ? -1 : 1), rivals),
        start: drag.start,
        dragging: drag.dragging,
        over: drag.over,
        settled,
        want,
      }
    : undefined;
  const answer = answerOf(plan, props.now);
  const verdict = VERDICT[answer.kind];
  const shared = { ...props, place };
  const provider = pool[0]?.extension;
  return (
    <div
      class="rp"
      data-part="route-result"
      data-strategy={plan.strategy}
      ref={root}
      aria-busy={props.busy ? "true" : undefined}
    >
      <p
        class="rp-answer"
        data-tone={props.stale ? "warn" : verdict.tone}
        data-answer={answer.kind}
        aria-live="polite"
      >
        <Icon name={props.stale ? "clock" : verdict.icon} size={16} />
        <span>{answerText(plan, answer, { name: naming.byId })}</span>
      </p>
      {notesOf(plan, { name: naming.byId }).map((note, i) => (
        <p key={i} class="rp-note">
          {note}
        </p>
      ))}
      {picture.blocks.map((block, i) => (
        <div key={block.step ?? 0} class="rp-block" data-step={block.step}>
          {block.chain && block.step !== undefined && (
            <h3 class="rp-step">{stepText(block.step, block.chain)}</h3>
          )}
          {block.groups.length > 0 ? (
            <Rows {...shared} groups={block.groups} moves={i === 0 ? moves : undefined} />
          ) : (
            block.chain && <p class="rp-note">{t("emptyStep")}</p>
          )}
          {i === 0 && pool.length === 1 && picture.aside.length === 0 && !plan.chain && !plan.account && (
            <p class="rp-note rp-how">
              {t("alone", { provider: providerName(provider) })} <a href="#/add-account">{t("addAnother")}</a>
            </p>
          )}
          {i === 0 && moves && (
            <p class="rp-note rp-how">
              {mode === "hand"
                ? t("hand", { provider: providerName(provider) })
                : t(block.groups.length > 1 ? "partly" : "auto")}
            </p>
          )}
        </div>
      ))}
      {picture.aside.length > 0 && (
        <ul class="rp-rows rp-aside">
          {picture.aside.map((left) => (
            <Aside key={left.id} {...shared} left={left} pool={pool} chained={!!plan.chain?.length} />
          ))}
        </ul>
      )}
      {picture.kept.length > 0 && (
        <ul class="rp-rows rp-aside" aria-label={t("keptHeading")}>
          {picture.kept.map((left) => (
            <Kept key={left.id} {...shared} left={left} />
          ))}
        </ul>
      )}
      {(answer.kind === "goes" || answer.kind === "out" || answer.kind === "kept") && !plan.account && (
        <Ends {...shared} picture={picture} />
      )}
      {picture.ruled.length > 0 && (
        <Folded title={t("ruled", { count: picture.ruled.length })} reason="ruled">
          {picture.ruled.map((left) => (
            <li key={left.id} class="rp-row" data-kind="ruled" data-account={left.id}>
              <Who id={left.id} stored={left.name} provider={left.provider} lines={lines} naming={naming} />
              <span class="rp-why">{ruleText(plan, left)}</span>
            </li>
          ))}
        </Folded>
      )}
      {answer.kind === "unoffered" && picture.notOffered.length > 0 && (
        <Folded title={t("notOffered", { count: picture.notOffered.length })} reason="not_offered">
          {picture.notOffered.map((left) => (
            <li key={left.id} class="rp-row" data-kind="ruled" data-account={left.id}>
              <Who id={left.id} stored={left.name} provider={left.provider} lines={lines} naming={naming} />
            </li>
          ))}
        </Folded>
      )}
      {(plan.providers_off ?? []).map((off) => (
        <p key={off.provider} class="rp-note" data-provider={off.provider}>
          {offText(off)}{" "}
          {off.state === "not_installed" ? (
            <a href="#/extensions">{t("find")}</a>
          ) : (
            <a href={extensionHref(off.provider)}>{t("open", { provider: providerName(off.provider) })}</a>
          )}
        </p>
      ))}
    </div>
  );
}
