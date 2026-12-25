import type { ComponentChildren } from "preact";
import type { ProviderOff, RouteLeftOut, RoutePlan, RouteStep } from "../api";
import { resetWhen } from "../base/meter";
import type { IconName } from "../icons";
import { providerName } from "../parts";
import { rich, strings } from "../strings";
import { clockText, fullTime, parseTime } from "../time";
import { stepKindWord } from "./routing.helpers";
import { type answerOf, isOutReason } from "./routingPreview.helpers";

const t = strings("routing.route", {
  goesOnly: "Goes to {name}. No other account can take it now.",
  goesCut: "Goes only to {name}: a request tries at most 1 account.",
  goesMore: {
    one: "Goes to {name} first, then 1 more account.",
    other: "Goes to {name} first, then {count} more accounts.",
  },
  goesSteps: {
    one: "Goes to {name} first, then 1 more account, fallback included.",
    other: "Goes to {name} first, then {count} more accounts, fallback included.",
  },
  pinnedOut: "{name} can't take this request right now.",
  out: "Every account for this model is out right now.",
  outBack: "{name} is back first, {when}.",
  outNever: "None comes back on its own: see why below.",
  kept: "Every account for this model is kept for other tools.",
  unoffered: "No account offers {model}.",
  unofferedRuled: {
    one: "1 account could, but a setting leaves it out.",
    other: "{count} accounts could, but a setting leaves them out.",
  },
  unofferedHelp: "Check the name on the {models} page, or give an account an alias for it in its settings.",
  modelsPage: "Models",
  virtual: "{router} picks the real model for each request, so there is no fixed order.",
  decidedBy:
    "{router} picks among the first group when a request arrives. This is the order it falls back to.",
  decidedAsked:
    "{router} put the first group in this order when asked just now. It is asked again for each request.",
  virtualAsked:
    "{model} is a virtual model: asked just now, {router} would try these models in turn. It is asked again for each request.",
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
  step: "When those are out: {model}",
  stepOn: "When those are out: {model} on {provider}",
  stepKind: "When those are out: {model} ({kind})",
  stepOnKind: "When those are out: {model} on {provider} ({kind})",
  firstStep: "First: {model}",
  firstStepOn: "First: {model} on {provider}",
  firstStepKind: "First: {model} ({kind})",
  firstStepOnKind: "First: {model} on {provider} ({kind})",
  pinned: "The account you picked",
  bound: "Keeps this conversation's cache",
  byPackage: "Ordered by {router}",
  only: "The only account for this model",
  mostReset: "Most to spare, resets {when}",
  mostUnstarted: "Most to spare, its limit has not started",
  resetsThen: "Resets {when}",
  unstarted: "Its limit has not started",
  resetUnknown: "Not read yet, so it goes after the others",
  fullUntil: "A limit is used up until {when}, so it goes last",
  fillFirst: "Used until it runs out",
  fillThen: "Next, when the ones above run out",
  turnFirst: "Its turn is next",
  turnThen: "Then its turn",
  weight: "Takes {n} of every {total} requests",
  busyFirst: "Least busy now",
  busyThen: "When it is the least busy",
  backup: "Only when the ones above are out",
  alwaysFirst: "Always first",
  shares: "Shares requests with the others",
  sentAs: "sent as {model}",
  viaAlias: "sent as {model}, an alias",
  viaPrefix: "sent as {model}, without its {prefix}/ prefix",
  unlisted: "no model list, so any name is sent as asked",
  "left.cooling": "Resting after an error",
  "left.coolingUntil": "Resting until {when}",
  "left.exhausted": "Limit used up",
  "left.exhaustedUntil": "Limit used up, back {when}",
  "left.paid_usage": "Plan used up; paid extra usage is off",
  "left.paused": "Provider paused after errors",
  "left.pausedUntil": "Provider paused until {when}",
  "left.busy": "At its limit of requests at once",
  "left.needs_login": "Needs you to sign in again",
  "left.waiting_for_home": "Waiting for your home",
  "left.banned": "Closed by the provider",
  "left.disabled": "Turned off",
  "left.quota_only": "Only shows its quota, takes no requests",
  "left.not_pinned": "Not the account you picked",
  "left.excluded": "Left out by a model filter",
  "left.alias": "Renamed by an alias",
  "left.prefix": "Only with a prefix",
  "left.not_in_step": "Not one of this fallback's accounts",
  "left.weight_zero": "Weight 0: takes no share",
  "left.kept_for_others": "Kept for other tools",
  "left.other": "Left out",
  "left.back": "{why}, back {when}",
  "aside.api_key": "Kept aside: costs per use",
  "aside.oauth": "Kept aside while your {provider} API keys serve this model",
  "aside.other": "Kept aside: another provider serves this model",
  "rule.excluded": "its excluded models match {rule}",
  "rule.alias": "it serves this model as {rule}",
  "rule.prefix": "ask for {name} to reach it",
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
});

export interface Names {
  name: (id: string, stored?: string) => string;
}

const code = (text: string | undefined) => <code class="route-model">{text}</code>;
function timeAt(value: string | undefined, write: (at: number, now: number) => string) {
  const at = parseTime(value);
  return (
    at && (
      <time dateTime={value} title={fullTime(at)}>
        {write(at.getTime(), Date.now())}
      </time>
    )
  );
}

const time = (value: string | undefined) => timeAt(value, clockText);
const resetTime = (value: string | undefined) => timeAt(value, resetWhen);

export interface Standing {
  plan: RoutePlan;
  entry: RouteStep;
  place: number;
  size: number;
  later: boolean;
  weight: number;
  weights: number;
}

export function whyText(s: Standing): ComponentChildren {
  const { plan, entry } = s;
  const lead = s.place === 0;
  switch (entry.pick) {
    case "pinned":
      return t("pinned");
    case "session":
      return t("bound");
  }
  if (plan.decided_by && entry.pick === plan.decided_by) return t("byPackage", { router: entry.pick });
  if (plan.strategy === "fill-first") return lead && !s.later ? t("fillFirst") : t("fillThen");
  if (s.size === 1) return s.later ? t("backup") : plan.order.length === 1 ? t("only") : t("alwaysFirst");
  switch (plan.strategy) {
    case "soonest-reset": {
      const { rank } = entry;
      if (rank?.full_until) return rich(t("fullUntil"), { when: time(rank.full_until) });
      if (rank?.reset) return rich(t(lead ? "mostReset" : "resetsThen"), { when: resetTime(rank.reset) });
      if (rank?.window_seconds) return t(lead ? "mostUnstarted" : "unstarted");
      return t(lead ? "shares" : "resetUnknown");
    }
    case "round-robin":
      return t(lead ? "turnFirst" : "turnThen");
    case "weighted":
      return t("weight", { n: s.weight, total: s.weights });
    case "least-active":
      return t(lead ? "busyFirst" : "busyThen");
    default:
      return t("shares");
  }
}

export function viaText(plan: RoutePlan, entry: RouteStep): ComponentChildren {
  const model = code(entry.model);
  if (entry.via?.alias) return rich(t("viaAlias"), { model });
  if (entry.via?.prefix) return rich(t("viaPrefix", { prefix: entry.via.prefix }), { model });
  if (entry.model !== (plan.chain?.[(entry.step ?? 1) - 1]?.model ?? plan.model))
    return rich(t("sentAs"), { model });
  if (entry.via?.unlisted) return t("unlisted");
  return null;
}

function outWord(reason: string): string {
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
    case "not_in_step":
    case "weight_zero":
    case "kept_for_others":
      return t(`left.${reason}`);
    default:
      return t("left.other");
  }
}

const leftUntil = (left: RouteLeftOut, now: number) =>
  isOutReason(left.reason) && left.until && Date.parse(left.until) > now ? left.until : undefined;

export function outText(left: RouteLeftOut, now: number): ComponentChildren {
  const until = leftUntil(left, now);
  if (!until) return outWord(left.reason);
  switch (left.reason) {
    case "cooling":
    case "exhausted":
    case "paused":
      return rich(t(`left.${left.reason}Until`), { when: time(until) });
    default:
      return rich(t("left.back", { why: outWord(left.reason) }), { when: time(until) });
  }
}

export function asideText(left: RouteLeftOut, kind: string | undefined): string {
  const [provider = "", serving = ""] = (left.rule ?? "").split(" ");
  if (kind === "api_key") return t("aside.api_key");
  if (serving === "api_key") return t("aside.oauth", { provider: providerName(provider) });
  return t("aside.other");
}

export function ruleText(plan: RoutePlan, left: RouteLeftOut): ComponentChildren {
  const model = left.model ?? plan.model;
  if (!left.rule) return outWord(left.reason);
  switch (left.reason) {
    case "excluded":
    case "alias":
      return rich(t(`rule.${left.reason}`), { rule: code(left.rule) });
    case "prefix":
      return rich(t("rule.prefix"), { name: code(`${left.rule}/${model}`) });
    default:
      return outWord(left.reason);
  }
}

export function stepText(n: number, step: { model: string; provider?: string; kind?: string }): string {
  const kind = stepKindWord(step.kind);
  const vars = {
    model: step.model,
    provider: step.provider ? providerName(step.provider) : "",
    kind: kind ?? "",
  };
  if (step.provider && kind) return t(n === 1 ? "firstStepOnKind" : "stepOnKind", vars);
  if (step.provider) return t(n === 1 ? "firstStepOn" : "stepOn", vars);
  if (kind) return t(n === 1 ? "firstStepKind" : "stepKind", vars);
  return t(n === 1 ? "firstStep" : "step", vars);
}

export function offText(off: ProviderOff): string {
  const vars = { count: off.accounts.length, provider: providerName(off.provider) };
  switch (off.state) {
    case "turned_off":
    case "not_running":
    case "not_installed":
      return t(`off.${off.state}`, vars);
    default:
      return t("off.other", vars);
  }
}

type Answer = ReturnType<typeof answerOf>;

export const VERDICT: Record<Answer["kind"], { icon: IconName; tone: string }> = {
  goes: { icon: "serving", tone: "good" },
  virtual: { icon: "sparkles", tone: "info" },
  "pinned-out": { icon: "alert", tone: "warn" },
  out: { icon: "alert", tone: "bad" },
  kept: { icon: "key", tone: "warn" },
  unoffered: { icon: "off", tone: "muted" },
};

export function answerText(plan: RoutePlan, answer: Answer, names: Names): ComponentChildren {
  switch (answer.kind) {
    case "virtual":
      return rich(t("virtual"), { router: code(answer.router) });
    case "goes": {
      const name = <strong>{names.name(answer.first.id, answer.first.name)}</strong>;
      if (answer.more === 0) return rich(t(plan.order.length > 1 ? "goesCut" : "goesOnly"), { name });
      return rich(t(answer.steps > 1 ? "goesSteps" : "goesMore", { count: answer.more }), { name });
    }
    case "pinned-out":
      return rich(t("pinnedOut"), { name: <strong>{names.name(plan.account ?? "")}</strong> });
    case "out":
      return (
        <>
          {t("out")}{" "}
          {answer.back?.until
            ? rich(t("outBack"), {
                name: <strong>{names.name(answer.back.id, answer.back.name)}</strong>,
                when: time(answer.back.until),
              })
            : t("outNever")}
        </>
      );
    case "kept":
      return t("kept");
    case "unoffered":
      return (
        <>
          {rich(t("unoffered"), { model: code(plan.model) })}{" "}
          {answer.ruled > 0 && `${t("unofferedRuled", { count: answer.ruled })} `}
          {rich(t("unofferedHelp"), { models: <a href="#/models">{t("modelsPage")}</a> })}
        </>
      );
    default: {
      const never: never = answer;
      return never;
    }
  }
}

export function notesOf(plan: RoutePlan, names: Names): ComponentChildren[] {
  const notes: ComponentChildren[] = [];
  if (plan.virtual && plan.chain?.length)
    notes.push(
      rich(t(plan.fallback ? "virtualFallback" : "virtualAsked"), {
        model: code(plan.model),
        router: code(plan.virtual),
      }),
    );
  if (plan.decided_by && plan.order.length > 0)
    notes.push(
      rich(t(plan.order.some((e) => e.pick === plan.decided_by) ? "decidedAsked" : "decidedBy"), {
        router: code(plan.decided_by),
      }),
    );
  if (plan.session) {
    const session = code(plan.session);
    const b = plan.bound;
    if (!plan.affinity) notes.push(rich(t("sessionOff"), { session }));
    else if (!b) notes.push(rich(t("sessionNone"), { session, model: code(plan.model) }));
    else
      notes.push(
        rich(
          t(
            plan.virtual && !plan.chain?.length
              ? "sessionVirtual"
              : plan.order[0]?.id === b.id
                ? "sessionBound"
                : "sessionBoundOut",
          ),
          {
            session,
            name: <strong>{names.name(b.id, b.name)}</strong>,
            upstream: code(b.model),
            when: time(b.expires),
          },
        ),
      );
  }
  return notes;
}
