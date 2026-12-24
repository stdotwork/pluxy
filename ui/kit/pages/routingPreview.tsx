import { type ComponentChildren, Fragment } from "preact";
import { useCallback, useEffect, useId, useMemo, useState } from "preact/hooks";
import {
  type Account,
  type Chain,
  isRoutePlan,
  type ProviderOff,
  problem,
  type RouteLeftOut,
  type RoutePlan,
  type RouteStep,
  type ServedModel,
} from "../api";
import { Info, PlanPill, Select, StateChip } from "../base";
import { Icon, type IconName } from "../icons";
import {
  accountHref,
  MiniWindow,
  ProviderMark,
  providerColour,
  providerName,
  StatePane,
  tryAgainWord,
  useNaming,
  type Windows,
} from "../parts";
import { accountIdentities, usePrivacy } from "../privacy";
import { isUnanswered, useRefreshSource, useTurned } from "../refresh";
import { rich, strings } from "../strings";
import { Time } from "../time";
import { stateText, useKit, usePoll } from "../ui";
import { entryHref } from "./extensions";
import { planOf } from "./home.helpers";
import { stepKindWord } from "./routing.helpers";
import {
  answerOf,
  blocksOf,
  groupNumber,
  groupSize,
  isOutReason,
  type LeftGroup,
  leftGroups,
  type Placed,
  triesOf,
} from "./routingPreview.helpers";

const t = strings("routing.preview", {
  heading: "Where would a request go?",
  intro:
    "Pick a model to see which accounts a request for it would reach, in what order, and why the others sit out. Nothing is sent.",
  tryThese: "Try",
  tryModel: "Preview {model}",
  model: "Model",
  modelHint: "Type or pick a model",
  account: "Account",
  anyAccount: "Any account",
  session: "Conversation",
  sessionHint: "Session ID, if any",
  loading: "Working out the route…",
  failed: "Could not work out the route.",
  unreadable: "pluxy sent a reply this page cannot read.",
  goesOnly: "A request for {model} goes to {name}, the only account that can take it now.",
  goesCut: "A request for {model} goes only to {name}: it tries at most 1 account.",
  goesMore: {
    one: "A request for {model} goes to {name} first, then 1 more account.",
    other: "A request for {model} goes to {name} first, then {count} more accounts.",
  },
  goesSteps: {
    one: "A request for {model} goes to {name} first, then 1 more account, across {steps} fallback steps.",
    other:
      "A request for {model} goes to {name} first, then {count} more accounts, across {steps} fallback steps.",
  },
  pinnedOut: "{name} can't take a request for {model} right now. Why is below.",
  out: "Every account for {model} is out right now.",
  outBack: "The first back is {name}, {when}.",
  outNever: "None comes back on its own: see why below.",
  unoffered: "No account offers {model}.",
  unofferedRuled: {
    one: "1 account could, but a setting leaves it out.",
    other: "{count} accounts could, but a setting leaves them out.",
  },
  unofferedHelp: "Check the name on the {models} page, or give an account an alias for it in its settings.",
  modelsPage: "Models",
  virtual:
    "{model} is a virtual model: {router} picks the real model for each request, so there is no fixed order.",
  decidedBy:
    "{router} picks among the first group when a request arrives. This is the order it falls back to.",
  decidedAsked:
    "{router} put the first group in this order when asked just now. It is asked again when a request arrives.",
  virtualAsked:
    "{model} is a virtual model: asked just now, {router} would try these models in turn. It is asked again when a request arrives.",
  virtualFallback:
    "{model} is a virtual model: {router} gave no model an account serves, or could not be asked just now, so a request goes to its fallback model.",
  sessionBound:
    "Conversation {session} is on {name} ({upstream}) until {when}, so its next request tries that account first.",
  sessionBoundOut:
    "Conversation {session} is on {name} ({upstream}) until {when}, but that account can't take a request right now.",
  sessionVirtual: "Conversation {session} is on {name} ({upstream}) until {when}.",
  sessionNone:
    "Conversation {session} has no account of its own for {model}. Only its own is looked up here, not one it took over from an earlier conversation.",
  sessionOff:
    "Keeping a conversation on one account is off, so conversation {session} doesn't choose the account.",
  affinity: "A conversation already under way stays on its account, whatever this order says.",
  orderLabel: "Accounts a request tries, in order",
  step: "Step {n}: {model}",
  stepOn: "Step {n}: {model} on {provider}",
  stepKind: "Step {n}: {model} ({kind})",
  stepOnKind: "Step {n}: {model} on {provider} ({kind})",
  stepEmpty: "No account can take this step right now.",
  stop: {
    one: "A request stops here: it tries at most 1 account.",
    other: "A request stops here: it tries at most {count} accounts.",
  },
  stopRule: "Change it in {rules}",
  rules: "Rules",
  pinned: "Named by the request",
  bound: "This conversation's account",
  byPackage: "Ordered by {router}",
  only: "The only account for this model",
  onlyStep: "The only account for this step",
  first: "First choice",
  onlyFree: "Last free one in its group",
  backup: "Backup, group {group}: used when every account above is out",
  "round-robin": { one: "Takes turns with 1 other", other: "Takes turns with {count} others" },
  "fill-first": {
    one: "Shares its group with 1 other: each is used until it runs out",
    other: "Shares its group with {count} others: each is used until it runs out",
  },
  weighted: {
    one: "Shares its group with 1 other, by weight",
    other: "Shares its group with {count} others, by weight",
  },
  "least-active": {
    one: "Shares its group with 1 other: the less busy goes first",
    other: "Shares its group with {count} others: the least busy goes first",
  },
  "soonest-reset": {
    one: "Shares its group with 1 other: the sooner reset goes first",
    other: "Shares its group with {count} others: the soonest reset goes first",
  },
  shares: { one: "Shares its group with 1 other", other: "Shares its group with {count} others" },
  sentAs: "sent as {model}",
  viaAlias: "sent as {model}, an alias",
  viaPrefix: "sent as {model}, without its {prefix}/ prefix",
  unlisted: "no model list, so any name is sent as asked",
  trial: "On trial",
  trialWhy: "It was out; the next request tries it once to see if it's back.",
  crashedWhy: "A request here fails at once and moves on.",
  crashedBack: "A request here fails at once and moves on. pluxy tries the program again {when}.",
  leftHeading: "Left out",
  back: "back {when}",
  "left.cooling": "Cooling down",
  "left.exhausted": "Limit used up",
  "left.paid_usage": "Plan used up, paid extra usage not enabled",
  "left.paused": "Provider paused",
  "left.busy": "At their limit of requests at once",
  "left.needs_login": "Needs sign-in",
  "left.waiting_for_home": "Waiting for home",
  "left.banned": "Closed by provider",
  "left.disabled": "Turned off",
  "left.quota_only": "Only show quota",
  "left.not_pinned": "Not the account you picked",
  "left.excluded": "Left out by a model filter",
  "left.alias": "Renamed by an alias",
  "left.prefix": "Only with a prefix",
  "left.other_pool": "A different kind of account",
  "left.not_in_step": "Not in a fallback step",
  "left.weight_zero": "Weight 0",
  "left.other": "Left out",
  "about.paused":
    "Its provider failed several times in a row, so pluxy holds back all its accounts for a while.",
  "about.quota_only": "pluxy reads their quota and sends them no requests.",
  "about.other_pool":
    "pluxy never mixes subscriptions and API keys, or providers, for one model. To use these too, add a fallback below.",
  "about.not_pinned": "The request names another account, so only that one is tried.",
  "about.weight_zero": "With weighted turns, an account with weight 0 takes no share.",
  "rule.excluded": "its excluded models match {rule}",
  "rule.alias": "it serves this model as {rule}",
  "rule.prefix": "ask for {name} to reach it",
  "rule.other_pool.oauth": "{provider} subscriptions serve this model",
  "rule.other_pool.api_key": "{provider} API keys serve this model",
  "rule.not_in_step": "this step names other accounts, another provider, or another kind of access",
  notOffered: {
    one: "1 account doesn't offer this model",
    other: "{count} accounts don't offer this model",
  },
  "off.turned_off": {
    one: "{provider} is turned off, so its account isn't counted.",
    other: "{provider} is turned off, so its {count} accounts aren't counted.",
  },
  "off.not_running": {
    one: "{provider} isn't running, so its account isn't counted.",
    other: "{provider} isn't running, so its {count} accounts aren't counted.",
  },
  "off.not_installed": {
    one: "{provider} isn't installed, so its account isn't counted.",
    other: "{provider} isn't installed, so its {count} accounts aren't counted.",
  },
  "off.other": {
    one: "{provider} can't take requests, so its account isn't counted.",
    other: "{provider} can't take requests, so its {count} accounts aren't counted.",
  },
  openProvider: "Open {provider}",
  findProvider: "Find it in Extensions",
});

export const ROUTE_POLL_MS = 15_000;
const OPEN_UP_TO = 3;
const SEP = "\u00a0· ";
const MODELS_HREF = "#/settings/models";
const RULES_HREF = "#/settings/routing/rules";

type RouteState =
  | { kind: "idle" }
  | { kind: "loading"; key: string }
  | { kind: "ready"; key: string; plan: RoutePlan }
  | { kind: "failed"; key: string; error: string; plan?: RoutePlan };

function useRoute(model: string, pin: string, session: string, version: unknown) {
  const { api, unauthorized } = useKit();
  const [state, setState] = useState<RouteState>({ kind: "idle" });
  const { turn, next, again, settle } = useTurned();
  const key = `${model}\n${pin}\n${session}`;
  useEffect(() => {
    if (!model) {
      setState({ kind: "idle" });
      settle(turn, true);
      return;
    }
    let live = true;
    setState((s) => (s.kind !== "idle" && s.key === key ? s : { kind: "loading", key }));
    const kept = (s: RouteState) =>
      s.kind !== "idle" && s.kind !== "loading" && s.key === key ? s.plan : undefined;
    api.route(model, pin || undefined, session || undefined).then(
      (r) => {
        if (!live) return;
        if (r.status === 401) return unauthorized();
        const error = problem(r);
        const body = r.body;
        settle(turn, !isUnanswered(r));
        setState((s) =>
          error === undefined && isRoutePlan(body)
            ? { kind: "ready", key, plan: body }
            : { kind: "failed", key, error: error ?? t("unreadable"), plan: kept(s) },
        );
      },
      (err) => {
        if (!live) return;
        const error = err instanceof Error ? err.message : String(err);
        setState((s) => ({ kind: "failed", key, error, plan: kept(s) }));
        settle(turn, false);
      },
    );
    return () => {
      live = false;
    };
  }, [key, turn, version, api, unauthorized, settle]);
  const reload = useCallback(() => void next(), [next]);
  useRefreshSource(again);
  usePoll(reload, ROUTE_POLL_MS, model !== "");
  return { state, reload };
}

function useLookup(props: { accounts: Account[]; windows: ReadonlyMap<string, Windows> }) {
  const naming = useNaming(props.accounts);
  const byId = useMemo(() => {
    const m = new Map<string, Account>();
    for (const a of props.accounts) {
      m.set(a.id, a);
      if (a.public_id) m.set(a.public_id, a);
    }
    return m;
  }, [props.accounts]);
  return {
    account: (id: string) => byId.get(id),
    name: (id: string, stored?: string) => naming.byId(id, stored),
    plan: (id: string) => {
      const a = byId.get(id);
      return a ? planOf(a, props.windows.get(a.id)) : undefined;
    },
  };
}

type Look = ReturnType<typeof useLookup>;

const STRATEGIES = ["round-robin", "fill-first", "weighted", "least-active", "soonest-reset"] as const;

const isStrategy = (name: string | undefined): name is (typeof STRATEGIES)[number] =>
  (STRATEGIES as readonly (string | undefined)[]).includes(name);

function pickText(plan: RoutePlan, entry: RouteStep): string {
  const others = groupSize(plan, entry) - 1;
  switch (entry.pick) {
    case "pinned":
      return t("pinned");
    case "session":
      return t("bound");
    case "only":
      return plan.chain?.length ? t("onlyStep") : t("only");
    case "first":
      return t("first");
    case "only-free":
      return others > 0 && isStrategy(plan.strategy) ? t(plan.strategy, { count: others }) : t("onlyFree");
    case "backup":
      return t("backup", { group: groupNumber(plan, entry) });
    case "round-robin":
    case "fill-first":
    case "weighted":
    case "least-active":
    case "soonest-reset":
      return t(entry.pick, { count: others });
    default:
      return entry.pick === plan.decided_by
        ? t("byPackage", { router: entry.pick })
        : t("shares", { count: others });
  }
}

function viaText(plan: RoutePlan, entry: RouteStep): ComponentChildren {
  const model = <code class="route-model">{entry.model}</code>;
  if (entry.via?.alias) return rich(t("viaAlias"), { model });
  if (entry.via?.prefix) return rich(t("viaPrefix", { prefix: entry.via.prefix }), { model });
  if (entry.model !== plan.model) return rich(t("sentAs"), { model });
  if (entry.via?.unlisted) return t("unlisted");
  return null;
}

function StepRow(props: { plan: RoutePlan; placed: Placed; look: Look; now: number }) {
  const { entry, position } = props.placed;
  const lead = position === 1;
  const name = props.look.name(entry.id, entry.name);
  const plan = props.look.plan(entry.id);
  const via = viaText(props.plan, entry);
  const quota = entry.quota;
  const resetsAt = quota?.resets_at ? Date.parse(quota.resets_at) : undefined;
  const ext = entry.extension;
  return (
    <li
      class="route-row"
      data-part="route-step"
      data-pick={entry.pick}
      data-account={entry.id}
      data-beyond={props.placed.beyond ? "" : undefined}
      data-first={position === 1 ? "" : undefined}
      style={{ "--b-colour": providerColour(entry.provider) }}
    >
      <span class="route-pos num" aria-hidden="true">
        {position}
      </span>
      <span class="route-who">
        <ProviderMark extension={entry.provider} size={lead ? "medium" : "small"} named />
        <a class="route-name" href={accountHref(entry.id)} title={name}>
          {name}
        </a>
        {plan && <PlanPill name={plan.name} step={plan.step} about={plan.about} />}
      </span>
      <span class="route-why">
        <span class="route-pick">{pickText(props.plan, entry)}</span>
        {via && (
          <span class="route-via">
            {SEP}
            {via}
          </span>
        )}
      </span>
      <span class="route-quota">
        {quota && (
          <MiniWindow
            label={quota.label ?? ""}
            member={{
              id: entry.id,
              name,
              usedPercent: 100 - quota.left_percent,
              resetsAt: Number.isFinite(resetsAt) ? resetsAt : undefined,
            }}
            now={props.now}
          />
        )}
      </span>
      {(entry.check || ext) && (
        <span class="route-flags">
          {entry.check && (
            <span class="route-flag">
              <StateChip tone="warn">{t("trial")}</StateChip>
              <span>{t("trialWhy")}</span>
            </span>
          )}
          {ext && (
            <span class="route-flag">
              <StateChip tone="bad">{`${providerName(entry.provider)}: ${stateText(ext.state, "extension")}`}</StateChip>
              <span>
                {ext.until ? rich(t("crashedBack"), { when: <Time value={ext.until} /> }) : t("crashedWhy")}
              </span>
            </span>
          )}
        </span>
      )}
    </li>
  );
}

function StepHead(props: { n: number; model: string; provider?: string; kind?: string }) {
  const kind = stepKindWord(props.kind);
  const text =
    props.provider && kind
      ? t("stepOnKind", { n: props.n, model: props.model, provider: providerName(props.provider), kind })
      : props.provider
        ? t("stepOn", { n: props.n, model: props.model, provider: providerName(props.provider) })
        : kind
          ? t("stepKind", { n: props.n, model: props.model, kind })
          : t("step", { n: props.n, model: props.model });
  return <h4 class="route-step-head">{text}</h4>;
}

function Order(props: { plan: RoutePlan; look: Look; now: number }) {
  const blocks = blocksOf(props.plan);
  const tries = triesOf(props.plan);
  const stop = (
    <li class="route-stop" data-part="route-stop">
      <span>{t("stop", { count: tries })}</span>{" "}
      <span class="route-stop-rule">
        {rich(t("stopRule"), { rules: <a href={RULES_HREF}>{t("rules")}</a> })}
      </span>
    </li>
  );
  return (
    <div class="route-order">
      {blocks.map((block) => (
        <div key={block.step ?? 0} class="route-block">
          {block.chain && block.step !== undefined && (
            <StepHead
              n={block.step}
              model={block.chain.model}
              provider={block.chain.provider}
              kind={block.chain.kind}
            />
          )}
          {block.rows.length === 0 ? (
            <p class="route-empty-step">{t("stepEmpty")}</p>
          ) : (
            <ol class="route-rows" aria-label={t("orderLabel")}>
              {block.rows.map((placed) => (
                <Fragment key={placed.entry.id}>
                  {placed.stopBefore && stop}
                  <StepRow plan={props.plan} placed={placed} look={props.look} now={props.now} />
                </Fragment>
              ))}
            </ol>
          )}
        </div>
      ))}
    </div>
  );
}

function groupTitle(reason: string): string {
  switch (reason) {
    case "cooling":
    case "exhausted":
    case "paid_usage":
    case "paused":
    case "busy":
    case "needs_login":
    case "waiting_for_home":
    case "banned":
    case "disabled":
    case "quota_only":
    case "not_pinned":
    case "excluded":
    case "alias":
    case "prefix":
    case "other_pool":
    case "not_in_step":
    case "weight_zero":
      return t(`left.${reason}`);
    default:
      return t("left.other");
  }
}

function groupAbout(reason: string): string | undefined {
  switch (reason) {
    case "paused":
    case "quota_only":
    case "other_pool":
    case "not_pinned":
    case "weight_zero":
      return t(`about.${reason}`);
    default:
      return undefined;
  }
}

function leftDetail(plan: RoutePlan, row: RouteLeftOut, text: (s: string) => string): ComponentChildren {
  const rule = row.rule ? <code class="route-model">{row.rule}</code> : undefined;
  const model = row.model ?? plan.model;
  switch (row.reason) {
    case "excluded":
    case "alias":
      return rule ? rich(t(`rule.${row.reason}`), { rule }) : undefined;
    case "not_in_step":
      return t("rule.not_in_step");
    case "prefix":
      return row.rule
        ? rich(t("rule.prefix"), { name: <code class="route-model">{`${row.rule}/${model}`}</code> })
        : undefined;
    case "other_pool": {
      const [provider = "", kind = ""] = (row.rule ?? "").split(" ");
      if (kind === "oauth" || kind === "api_key")
        return t(`rule.other_pool.${kind}`, { provider: providerName(provider) });
      return row.why ? text(row.why) : undefined;
    }
    case "disabled":
    case "quota_only":
    case "not_pinned":
    case "weight_zero":
      return undefined;
    default:
      return row.why ? text(row.why) : undefined;
  }
}

function LeftRows(props: { plan: RoutePlan; rows: RouteLeftOut[]; look: Look }) {
  const p = usePrivacy();
  return (
    <ul class="route-left-rows">
      {props.rows.map((row) => {
        const name = props.look.name(row.id, row.name);
        const a = props.look.account(row.id);
        const ids = a ? [...accountIdentities(a), a.id] : [row.id];
        const detail = leftDetail(props.plan, row, (s) => p.text(s, ids));
        const back = isOutReason(row.reason) && row.until && Date.parse(row.until) > Date.now();
        return (
          <li key={`${row.id}:${row.step ?? 0}`} class="route-left-row" data-account={row.id}>
            <ProviderMark extension={row.provider} size="small" named />
            <a class="route-name" href={accountHref(row.id)} title={name}>
              {name}
            </a>
            {row.step && props.plan.chain?.[row.step - 1] ? (
              <span class="route-left-step">
                {SEP}
                {t("step", { n: row.step, model: props.plan.chain[row.step - 1]?.model ?? "" })}
              </span>
            ) : null}
            {detail && (
              <span class="route-left-detail">
                {SEP}
                {detail}
              </span>
            )}
            {back && row.until && (
              <span class="route-left-back">
                {SEP}
                {rich(t("back"), { when: <Time value={row.until} /> })}
              </span>
            )}
          </li>
        );
      })}
    </ul>
  );
}

function LeftGroupView(props: { plan: RoutePlan; group: LeftGroup; look: Look }) {
  const { group } = props;
  const folded = group.reason === "not_offered";
  const about = groupAbout(group.reason);
  return (
    <details
      class="route-left"
      data-part="route-left"
      data-reason={group.reason}
      open={!folded && group.rows.length <= OPEN_UP_TO}
    >
      <summary>
        <Icon name="chevron" size={14} />
        {folded ? (
          <span class="route-left-title">{t("notOffered", { count: group.rows.length })}</span>
        ) : (
          <span class="route-left-title">
            {groupTitle(group.reason)} <span class="route-left-count num">{group.rows.length}</span>
          </span>
        )}
      </summary>
      {about && <p class="route-left-about">{about}</p>}
      <LeftRows plan={props.plan} rows={group.rows} look={props.look} />
    </details>
  );
}

function offText(state: string, vars: { count: number; provider: string }): string {
  switch (state) {
    case "turned_off":
    case "not_running":
    case "not_installed":
      return t(`off.${state}`, vars);
    default:
      return t("off.other", vars);
  }
}

function OffLine(props: { off: ProviderOff }) {
  const { off } = props;
  const provider = providerName(off.provider);
  const count = off.accounts.length;
  return (
    <li class="route-off" data-provider={off.provider}>
      <ProviderMark extension={off.provider} size="small" />
      <span>{offText(off.state, { count, provider })}</span>
      {off.state === "not_installed" ? (
        <a href="#/extensions">{t("findProvider")}</a>
      ) : (
        <a href={entryHref(off.provider)}>{t("openProvider", { provider })}</a>
      )}
    </li>
  );
}

function Sentence(props: { plan: RoutePlan; look: Look; now: number }) {
  const { plan } = props;
  const answer = answerOf(plan, props.now);
  const model = <code class="route-model">{plan.model}</code>;
  switch (answer.kind) {
    case "virtual":
      return (
        <p class="route-answer" data-answer="virtual">
          {rich(t("virtual"), { model, router: <code class="route-model">{answer.router}</code> })}
        </p>
      );
    case "goes": {
      const name = <strong>{props.look.name(answer.first.id, answer.first.name)}</strong>;
      const text =
        answer.more === 0
          ? plan.order.length > 1
            ? t("goesCut")
            : t("goesOnly")
          : answer.steps > 1
            ? t("goesSteps", { count: answer.more, steps: answer.steps })
            : t("goesMore", { count: answer.more });
      return (
        <p class="route-answer" data-answer="goes">
          {rich(text, { model, name })}
        </p>
      );
    }
    case "pinned-out": {
      const name = <strong>{props.look.name(plan.account ?? "")}</strong>;
      return (
        <p class="route-answer" data-answer="none">
          {rich(t("pinnedOut"), { model, name })}
        </p>
      );
    }
    case "out":
      return (
        <p class="route-answer" data-answer="none">
          {rich(t("out"), { model })}{" "}
          <span class="route-answer-more">
            {answer.back?.until
              ? rich(t("outBack"), {
                  name: <strong>{props.look.name(answer.back.id, answer.back.name)}</strong>,
                  when: <Time value={answer.back.until} />,
                })
              : t("outNever")}
          </span>
        </p>
      );
    case "unoffered":
      return (
        <div class="route-answer-group">
          <p class="route-answer" data-answer="none">
            {rich(t("unoffered"), { model })}
            {answer.ruled > 0 && (
              <>
                {" "}
                <span class="route-answer-more">{t("unofferedRuled", { count: answer.ruled })}</span>
              </>
            )}
          </p>
          <p class="route-note">
            {rich(t("unofferedHelp"), { models: <a href={MODELS_HREF}>{t("modelsPage")}</a> })}
          </p>
        </div>
      );
    default: {
      const never: never = answer;
      return never;
    }
  }
}

function VirtualNote(props: { plan: RoutePlan }) {
  const { plan } = props;
  if (!plan.virtual || !plan.chain?.length) return null;
  const vars = {
    model: <code class="route-model">{plan.model}</code>,
    router: <code class="route-model">{plan.virtual}</code>,
  };
  return <p class="route-note">{rich(plan.fallback ? t("virtualFallback") : t("virtualAsked"), vars)}</p>;
}

function SessionNote(props: { plan: RoutePlan; look: Look }) {
  const { plan } = props;
  if (!plan.session) return null;
  const session = <code class="route-model">{plan.session}</code>;
  const b = plan.bound;
  let text: ComponentChildren;
  if (!plan.affinity) text = rich(t("sessionOff"), { session });
  else if (!b)
    text = rich(t("sessionNone"), { session, model: <code class="route-model">{plan.model}</code> });
  else
    text = rich(
      plan.virtual && !plan.chain?.length
        ? t("sessionVirtual")
        : plan.order[0]?.id === b.id
          ? t("sessionBound")
          : t("sessionBoundOut"),
      {
        session,
        name: <strong>{props.look.name(b.id, b.name)}</strong>,
        upstream: <code class="route-model">{b.model}</code>,
        when: <Time value={b.expires} />,
      },
    );
  return <p class="route-note">{text}</p>;
}

const VERDICT: Record<ReturnType<typeof answerOf>["kind"], { icon: IconName; tone: string }> = {
  goes: { icon: "serving", tone: "good" },
  virtual: { icon: "sparkles", tone: "info" },
  "pinned-out": { icon: "alert", tone: "warn" },
  out: { icon: "alert", tone: "bad" },
  unoffered: { icon: "off", tone: "muted" },
};

function Answer(props: { plan: RoutePlan; look: Look }) {
  const { plan } = props;
  const now = Date.now();
  const groups = leftGroups(plan.left_out);
  const off = plan.providers_off ?? [];
  const verdict = VERDICT[answerOf(plan, now).kind];
  return (
    <div class="route-result" data-part="route-result">
      <div class="route-verdict" data-tone={verdict.tone}>
        <span class="route-verdict-icon" aria-hidden="true">
          <Icon name={verdict.icon} size={16} />
        </span>
        <div class="route-verdict-text" aria-live="polite">
          <Sentence plan={plan} look={props.look} now={now} />
        </div>
      </div>
      <VirtualNote plan={plan} />
      <SessionNote plan={plan} look={props.look} />
      {plan.order.length > 0 && (
        <>
          {plan.decided_by && (
            <p class="route-note">
              {rich(plan.order.some((e) => e.pick === plan.decided_by) ? t("decidedAsked") : t("decidedBy"), {
                router: <code class="route-model">{plan.decided_by}</code>,
              })}
            </p>
          )}
          <Order plan={plan} look={props.look} now={now} />
          {plan.affinity && !plan.account && !plan.session && (
            <p class="route-note route-affinity">{t("affinity")}</p>
          )}
        </>
      )}
      {(groups.length > 0 || off.length > 0) && (
        <section class="route-lefts" aria-label={t("leftHeading")}>
          <h4 class="route-lefts-head">{t("leftHeading")}</h4>
          {groups.map((group) => (
            <LeftGroupView key={group.reason} plan={plan} group={group} look={props.look} />
          ))}
          {off.length > 0 && (
            <ul class="route-offs">
              {off.map((o) => (
                <OffLine key={o.provider} off={o} />
              ))}
            </ul>
          )}
        </section>
      )}
    </div>
  );
}

const suggestionsOf = (models?: ServedModel[], chains?: Chain[]) => [
  ...new Set([...(chains ?? []).map((c) => c.name), ...(models ?? []).map((m) => m.id)]),
];

export function RoutePreview(props: {
  accounts: Account[];
  windows: ReadonlyMap<string, Windows>;
  models?: ServedModel[];
  chains?: Chain[];
  version: unknown;
}) {
  const list = useId();
  const naming = useNaming(props.accounts);
  const look = useLookup({ accounts: props.accounts, windows: props.windows });
  const [typed, setTyped] = useState("");
  const [asked, setAsked] = useState("");
  const [pin, setPin] = useState("");
  const [session, setSession] = useState("");
  const suggestions = useMemo(() => suggestionsOf(props.models, props.chains), [props.models, props.chains]);
  const { state, reload } = useRoute(asked, pin, session, props.version);
  const choices = useMemo(
    () =>
      props.accounts
        .filter((a) => !a.quota_only)
        .map((a) => ({ id: a.id, name: naming.of(a) }))
        .sort((a, b) => a.name.localeCompare(b.name)),
    [props.accounts, naming],
  );
  const shown = state.kind === "ready" ? state.plan : state.kind === "failed" ? state.plan : undefined;
  const accountOptions = useMemo(
    () => [{ value: "", label: t("anyAccount") }, ...choices.map((c) => ({ value: c.id, label: c.name }))],
    [choices],
  );
  const ask = (model: string) => {
    setTyped(model);
    setAsked(model);
  };
  return (
    <section class="routing-preview" aria-labelledby="routing-preview-h">
      <header class="routing-section-head">
        <h2 id="routing-preview-h">{t("heading")}</h2>
        <Info label={t("heading")}>{t("intro")}</Info>
      </header>
      <div class="route card" data-part="route-preview">
        <form
          class="route-ask"
          onSubmit={(e) => {
            e.preventDefault();
            setAsked(typed.trim());
          }}
        >
          <datalist id={list}>
            {suggestions.map((id) => (
              <option key={id} value={id} />
            ))}
          </datalist>
          <label class="field route-ask-model" data-part="field">
            <span class="label">{t("model")}</span>
            <span class="route-ask-input">
              <Icon name="search" size={14} />
              <input
                type="text"
                class="mono"
                data-slot="input"
                list={list}
                value={typed}
                placeholder={t("modelHint")}
                autocomplete="off"
                spellcheck={false}
                onInput={(e) => {
                  const value = e.currentTarget.value;
                  setTyped(value);
                  if (value.trim() === "" || suggestions.includes(value.trim())) setAsked(value.trim());
                }}
                onChange={(e) => setAsked(e.currentTarget.value.trim())}
              />
            </span>
          </label>
          <div class="field route-ask-account" data-part="field">
            <span class="label" aria-hidden="true">
              {t("account")}
            </span>
            <Select label={t("account")} value={pin} options={accountOptions} onChange={setPin} />
          </div>
          <label class="field route-ask-session" data-part="field">
            <span class="label">{t("session")}</span>
            <input
              type="text"
              class="mono"
              data-slot="input"
              placeholder={t("sessionHint")}
              autocomplete="off"
              spellcheck={false}
              onChange={(e) => setSession(e.currentTarget.value.trim())}
            />
          </label>
        </form>
        {state.kind === "idle" && (
          <div class="route-idle">
            {suggestions.length > 0 && (
              <div class="route-try">
                <span class="route-try-label">{t("tryThese")}</span>
                {suggestions.slice(0, 6).map((model) => (
                  <button
                    key={model}
                    type="button"
                    class="route-try-model mono"
                    aria-label={t("tryModel", { model })}
                    onClick={() => ask(model)}
                  >
                    {model}
                  </button>
                ))}
              </div>
            )}
          </div>
        )}
        {state.kind === "loading" && <StatePane kind="loading" title={t("loading")} rows={0} />}
        {state.kind === "failed" && (
          <StatePane
            kind="failed"
            title={t("failed")}
            details={state.error}
            primary={{ label: tryAgainWord(), onClick: reload }}
          />
        )}
        {shown && <Answer plan={shown} look={look} />}
      </div>
    </section>
  );
}
