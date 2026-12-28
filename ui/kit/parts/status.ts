import type { Account } from "../api/accounts";
import type { Chain } from "../api/chains";
import type { Package } from "../api/packages";
import type { QuotaLimit } from "../api/quota";
import { extensionHref } from "../extensions/links";
import { strings } from "../strings";
import { clockText, shortDuration } from "../time";
import {
  accountCondition,
  accountHref,
  backWhen,
  type Condition,
  leftPercent,
  providerName,
  windowName,
} from "./account";
import { isQuotaOnly } from "./quotaOnly";

const t = strings("parts.status", {
  serving: "Ready",
  coolingDown: "Paused",
  usedUp: "Limit used up",
  paidHeld: "Held: would cost money",
  signedOut: "Needs sign-in",
  keyRefused: "Key refused",
  waitingForHome: "Waiting for your home",
  closed: "Closed by provider",
  onHold: "On hold",
  refused: "Refused",
  unreadable: "Cannot be read",
  serviceStopped: "Provider stopped",
  safeMode: "Paused in safe mode",
  leaveSafeMode: "To run providers, stop pluxy and start it again without -safe-mode.",
  serviceMissing: "Not installed",
  serviceInstalling: "Being installed",
  turnedOff: "Turned off",
  keptAside: "Kept aside",
  quotaOnly: "Quota only",
  notChecked: "Not checked",
  back: "Back {clock}, in {duration}.",
  modelPaused: "{model} is paused until {clock}. Its other models still work.",
  modelRefused: "{provider} refuses {model}: {said} Its other models still work.",
  modelsPaused: {
    one: "{count} model is paused until {clock}.",
    other: "{count} models are paused until {clock}. The others still work.",
  },
  modelUsedUp: "{model} has used up its own limit, which resets {clock}. Its other models still work.",
  noAnswer:
    "{provider} did not answer in time. Until {clock} pluxy uses this account only when no other can take a request.",
  noAnswerChecking:
    "{provider} did not answer in time. pluxy is trying it with one request, and the others go elsewhere.",
  rateLimited: "{provider} asked pluxy to slow down.",
  refusedNow: "{provider} refused it for now.",
  failing: "{provider} kept failing.",
  paused: "{provider} kept failing, so pluxy stopped sending to it.",
  windowUsedUp: "Its {window} is used up.",
  limitUsedUp: "Its limit is used up.",
  paidHeldWhy:
    "Its plan limits are used up, and {provider} would bill more requests to its paid usage, so pluxy holds it back until the plan resets.",
  paidAllow: "To let it spend, turn on “Use paid extra usage when the plan runs out” in its settings.",
  backItself: "It comes back by itself.",
  waitingForHomeWhy:
    "{provider} is waiting for your home to send a new sign-in. Check that your home is online.",
  signInEnded: "{provider} ended its sign-in.",
  servesUntil: "pluxy still sends it requests until its sign-in runs out {clock}.",
  keyEnded: "{provider} no longer accepts its key.",
  configKey: "{provider} refused its key. Change it in pluxy's settings file.",
  closedBy: "{provider} closed or suspended it.",
  heldBy: "{provider} put it on hold. Appeal it with {provider}, then sign in again.",
  refusedBy: "{provider} refused the account.",
  refusedLast: "{provider} refused its last request: {said}",
  says: "{provider} says: {said}",
  noCredit: "Out of credit",
  refusedTimes: "It was refused {count} times in a row.",
  checksAgainAt: "pluxy checks again {clock}.",
  triesAgainAt: "pluxy tries it again {clock}.",
  triesAgainOnUse: "pluxy tries it again when a request needs it.",
  checksAgainOnUse: "pluxy checks again when a request needs it.",
  unreadableWhy: "pluxy can't read its saved sign-in. Remove it and add it again.",
  stoppedWhy: "The {provider} AI service isn't running, so nothing reaches it.",
  stoppedOff: "You turned off the {provider} AI service, so nothing reaches it.",
  stoppedOffHome: "Your home has the {provider} AI service turned off, so nothing reaches it.",
  missingWhy: "This computer does not have the {provider} AI service, so nothing reaches it.",
  installingWhy:
    "pluxy is installing the {provider} AI service on this computer. It serves when that is done.",
  didNotStartWhy: "The {provider} AI service did not start, so nothing reaches it.",
  offWhy: "You turned it off. pluxy sends it no requests.",
  offUntil: "Off until {when}",
  offUntilWhy: "You turned it off. pluxy turns it on again by itself {when}.",
  asideWhy:
    "{provider} requests use your {serving}. It is used only if you add it to a fallback in Order & fallbacks: a list of what to try once your {serving} are out.",
  asideChained: "{provider} requests use your {serving}. Your fallback for {model} uses it.",
  subscriptions: "subscriptions",
  apiKeys: "API keys",
  otherAccounts: "other accounts",
  quotaOnlyWhy: "pluxy shows its quota and sends it no requests.",
  uncheckedWhy: "pluxy couldn't check whether the {provider} AI service is running.",
  at: "at {time}",
  signInAgain: "Sign in again",
  newKey: "Enter a new key",
  seeWhatToDo: "See what to do",
  tryNow: "Try again now",
  checkNow: "Check now",
  turnOn: "Turn on",
  turnBackOn: "Turn back on",
  turnOnService: "Turn on {provider}",
  installService: "Install {provider}",
  seeWhy: "See why",
  openExtensions: "Open Extensions",
  routing: "Change the order",
  useForRequests: "Use for requests",
  changeInFile: "Change in the settings file",
});

export type StatusKind =
  | "serving"
  | "cooling"
  | "exhausted"
  | "paid_usage"
  | "waiting_for_home"
  | "signed_out"
  | "key_refused"
  | "closed"
  | "unreadable"
  | "service_stopped"
  | "safe_mode"
  | "service_missing"
  | "service_installing"
  | "off"
  | "kept_aside"
  | "quota_only"
  | "unchecked";

export type StatusGroup = "needs" | "waiting" | "serving" | "aside" | "off" | "unchecked";

export type FixRun =
  "turnOn" | "clearCooldown" | "checkQuota" | "enableService" | "installService" | "useForRequests";

export type SharedCause =
  "safe_mode" | "missing" | "installing" | "off" | "off_at_home" | "stopped" | "paused" | "home_away";

export type StatusFix =
  | { kind: "link"; label: string; href: string; primary: boolean }
  | { kind: "run"; label: string; run: FixRun; primary: boolean };

export interface AccountStatus {
  kind: StatusKind;
  group: StatusGroup;
  word: string;
  sentence?: string;
  fix?: StatusFix;
  until?: number;
  chain?: string;
  shared?: SharedCause;
  condition: Condition;
}

export interface StatusContext {
  now: number;
  running?: ReadonlySet<string>;
  safeMode?: boolean;
  unchecked?: boolean;
  servingKind?: string | null;
  chains?: readonly Chain[];
  packages?: readonly Pick<Package, "id" | "enabled" | "kinds" | "home">[];
}

const GROUP: Record<StatusKind, StatusGroup> = {
  serving: "serving",
  cooling: "waiting",
  exhausted: "waiting",
  paid_usage: "waiting",
  waiting_for_home: "waiting",
  signed_out: "needs",
  key_refused: "needs",
  closed: "needs",
  unreadable: "needs",
  service_stopped: "needs",
  safe_mode: "waiting",
  service_missing: "needs",
  service_installing: "waiting",
  off: "off",
  kept_aside: "aside",
  quota_only: "aside",
  unchecked: "unchecked",
};

export const statusTone = (group: StatusGroup) =>
  group === "needs" ? "bad" : group === "waiting" ? "warn" : group === "serving" ? "good" : "muted";

export const ROUTING_HREF = "#/routing";

const configHref = (id: string) => `#/settings/config-file?account=${encodeURIComponent(id)}`;

export const routingFix = (): StatusFix => ({
  kind: "link",
  label: t("routing"),
  href: ROUTING_HREF,
  primary: false,
});

const ms = (time?: string) => {
  const n = time ? Date.parse(time) : Number.NaN;
  return Number.isNaN(n) ? undefined : n;
};

const backLine = (until: number | undefined, now: number) =>
  until !== undefined && until > now
    ? t("back", { clock: clockAt(until, now), duration: shortDuration((until - now) / 1000) })
    : undefined;

function clockAt(at: number, now: number): string {
  const clock = clockText(at, now);
  const sameDay = new Date(at).toDateString() === new Date(now).toDateString();
  return sameDay ? t("at", { time: clock }) : clock;
}

const join = (...parts: (string | undefined)[]) => parts.filter(Boolean).join(" ");

function refusedTimes(a: Account): string | undefined {
  const count = a.health?.failures?.count ?? 0;
  return count > 1 ? t("refusedTimes", { count }) : undefined;
}

const sentence = (said: string) => (/[.!?…]$/.test(said) ? said : `${said}.`);

function outOfCredit(a: Account): string | undefined {
  const e = a.last_error;
  return a.health?.source === "backoff" && e?.code === "quota" && e.scope === "credential" && e.message
    ? sentence(e.message)
    : undefined;
}

const spentKey = (a: Account): string | undefined =>
  a.kind === "api_key" && a.last_error?.code === "quota" && a.last_error.scope === "credential"
    ? a.last_error.message
    : undefined;

function usedUpWindow(limits: readonly QuotaLimit[] | undefined): QuotaLimit | undefined {
  return limits?.find(
    (l) => !l.feature && !l.models?.length && (l.window_seconds ?? 0) > 0 && leftPercent(l) === 0,
  );
}

function servingWord(kind: string | null | undefined): string {
  return t(kind === "oauth" ? "subscriptions" : kind === "api_key" ? "apiKeys" : "otherAccounts");
}

function chainFor(a: Account, chains: readonly Chain[] | undefined): string | undefined {
  for (const chain of chains ?? []) {
    if (
      chain.steps.some((s) => {
        if (s.accounts?.length) return s.accounts.some((id) => id === a.id || id === a.public_id);
        return !!s.kind && !!s.provider && s.kind === a.kind && s.provider === a.extension;
      })
    )
      return chain.name;
  }
  return undefined;
}

export function keptAside(a: Account, servingKind: string | null | undefined): boolean {
  if (a.disabled || isQuotaOnly(a) || !servingKind) return false;
  return (a.kind ?? "") !== servingKind;
}

function packageOf(a: Account, packages: StatusContext["packages"]) {
  return a.extension ? packages?.find((p) => p.id === a.extension) : undefined;
}

function serviceStatus(a: Account, ctx: StatusContext): Omit<AccountStatus, "group" | "condition"> {
  const provider = providerName(a.extension);
  const pkg = packageOf(a, ctx.packages);
  const action = a.health?.state === "no_provider" ? a.health.action : undefined;
  const extensions: StatusFix = {
    kind: "link",
    label: t("openExtensions"),
    href: "#/extensions",
    primary: true,
  };
  if (action === "wait")
    return {
      kind: "service_installing",
      word: t("serviceInstalling"),
      sentence: t("installingWhy", { provider }),
      shared: "installing",
    };
  if (pkg ? !pkg.enabled : action === "enable_extension") {
    const atHome = !!pkg?.home;
    return {
      kind: "service_stopped",
      word: t("serviceStopped"),
      sentence: t(atHome ? "stoppedOffHome" : "stoppedOff", { provider }),
      shared: atHome ? "off_at_home" : "off",
      fix: atHome
        ? undefined
        : { kind: "run", label: t("turnOnService", { provider }), run: "enableService", primary: true },
    };
  }
  if (a.extension && (action === "install_extension" || (ctx.packages && !pkg)))
    return {
      kind: "service_missing",
      word: t("serviceMissing"),
      sentence: t("missingWhy", { provider }),
      shared: "missing",
      fix: { kind: "run", label: t("installService", { provider }), run: "installService", primary: true },
    };
  if (a.extension && pkg)
    return {
      kind: "service_stopped",
      word: t("serviceStopped"),
      sentence: t("didNotStartWhy", { provider }),
      shared: "stopped",
      fix: { kind: "link", label: t("seeWhy"), href: extensionHref(a.extension), primary: true },
    };
  return {
    kind: "service_stopped",
    word: t("serviceStopped"),
    sentence: t("stoppedWhy", { provider }),
    shared: "stopped",
    fix: extensions,
  };
}

export function statusWord(a: Account, c: Condition): string {
  switch (c.kind) {
    case "off":
      return t("turnedOff");
    case "broken":
      return t("unreadable");
    case "needs_login":
      return a.source !== "home" && (a.source === "config" || a.kind === "api_key")
        ? t("keyRefused")
        : t("signedOut");
    case "banned":
      if (a.state === "on_hold") return t("onHold");
      return (a.health?.failures?.code ?? "account_closed") === "account_closed" ? t("closed") : t("refused");
    case "no_provider":
      return t("serviceStopped");
    case "exhausted":
      return t("usedUp");
    case "waiting_for_home":
      return t("waitingForHome");
    case "cooling":
      return t("coolingDown");
    case "serving":
      return t("serving");
  }
}

function standsBack(
  a: Account,
  resting: Condition["resting"],
  now: number,
): Pick<AccountStatus, "sentence" | "until"> | undefined {
  const h = a.health;
  if (h?.state !== "ok" || h.action !== "wait") return undefined;
  const until = ms(h.until);
  if (until !== undefined && until <= now) return undefined;
  if (h.model) {
    if (until === undefined || resting.some((r) => r.model === h.model && r.until === until))
      return undefined;
    return { sentence: t("modelUsedUp", { model: h.model, clock: clockAt(until, now) }), until };
  }
  const provider = providerName(a.extension);
  return {
    sentence:
      until === undefined
        ? t("noAnswerChecking", { provider })
        : t("noAnswer", { provider, clock: clockText(until, now) }),
    until,
  };
}

export function accountStatus(a: Account, ctx: StatusContext, limits?: readonly QuotaLimit[]): AccountStatus {
  const { now } = ctx;
  const c = accountCondition(a, ctx.running, now);
  const provider = providerName(a.extension);
  const make = (
    kind: StatusKind,
    word: string,
    sentence?: string,
    fix?: StatusFix,
    until?: number,
  ): AccountStatus => ({
    kind,
    group: GROUP[kind],
    word,
    sentence,
    fix,
    until,
    condition: c,
  });
  if (ctx.safeMode && (c.kind === "no_provider" || c.kind === "serving"))
    return { ...make("safe_mode", t("safeMode"), t("leaveSafeMode")), shared: "safe_mode" };
  const unchecked =
    ctx.unchecked &&
    ctx.running === undefined &&
    !!a.extension &&
    (c.group === "serving" || c.group === "waiting");

  switch (c.kind) {
    case "off": {
      const back = Date.parse(a.disabled_until ?? "");
      const when = back > ctx.now ? backWhen(back, ctx.now) : undefined;
      const word = when ? t("offUntil", { when }) : t("turnedOff");
      return make("off", word, when ? t("offUntilWhy", { when }) : t("offWhy"), {
        kind: "run",
        label: t("turnOn"),
        run: "turnOn",
        primary: false,
      });
    }
    case "broken":
      return make("unreadable", t("unreadable"), t("unreadableWhy"), {
        kind: "link",
        label: t("seeWhatToDo"),
        href: accountHref(a.id),
        primary: true,
      });
    case "needs_login": {
      const next = ms(a.health?.next_check);
      const parked = a.health?.failures !== undefined;
      const lasts = parked ? undefined : ms(a.serves_until);
      const evidence = join(
        lasts !== undefined && lasts > now ? t("servesUntil", { clock: clockAt(lasts, now) }) : undefined,
        refusedTimes(a),
        next !== undefined && next > now
          ? t("triesAgainAt", { clock: clockAt(next, now) })
          : parked
            ? t("triesAgainOnUse")
            : undefined,
      );
      if (a.source === "home")
        return make("signed_out", t("signedOut"), join(t("signInEnded", { provider }), evidence), {
          kind: "link",
          label: t("seeWhatToDo"),
          href: accountHref(a.id),
          primary: true,
        });
      if (a.source === "config")
        return make("key_refused", t("keyRefused"), join(t("configKey", { provider }), evidence), {
          kind: "link",
          label: t("seeWhatToDo"),
          href: accountHref(a.id),
          primary: true,
        });
      return a.kind === "api_key"
        ? make("key_refused", t("keyRefused"), join(t("keyEnded", { provider }), evidence), {
            kind: "link",
            label: t("newKey"),
            href: accountHref(a.id, "sign-in"),
            primary: true,
          })
        : make("signed_out", t("signedOut"), join(t("signInEnded", { provider }), evidence), {
            kind: "link",
            label: t("signInAgain"),
            href: accountHref(a.id, "sign-in"),
            primary: true,
          });
    }
    case "banned": {
      if (a.state === "on_hold")
        return make("closed", t("onHold"), t("heldBy", { provider }), {
          kind: "link",
          label: t("signInAgain"),
          href: accountHref(a.id, "sign-in"),
          primary: false,
        });
      const next = ms(a.health?.next_check);
      const said = a.health?.failures?.said;
      const closedByProvider = (a.health?.failures?.code ?? "account_closed") === "account_closed";
      return make(
        "closed",
        t(closedByProvider ? "closed" : "refused"),
        join(
          said && !closedByProvider
            ? t("says", { provider, said: sentence(said) })
            : t(closedByProvider ? "closedBy" : "refusedBy", { provider }),
          refusedTimes(a),
          next !== undefined && next > now
            ? t("checksAgainAt", { clock: clockAt(next, now) })
            : t("checksAgainOnUse"),
        ),
        { kind: "run", label: t("turnBackOn"), run: "turnOn", primary: false },
        next,
      );
    }
    case "no_provider": {
      const service = serviceStatus(a, ctx);
      return { ...service, group: GROUP[service.kind], condition: c };
    }
    default:
      break;
  }

  if (unchecked) return make("unchecked", t("notChecked"), t("uncheckedWhy", { provider }));

  if (isQuotaOnly(a)) {
    const reader = packageOf(a, ctx.packages)?.kinds?.includes("quota_reader");
    return make(
      "quota_only",
      t("quotaOnly"),
      t("quotaOnlyWhy"),
      reader
        ? undefined
        : a.source === "config"
          ? { kind: "link", label: t("changeInFile"), href: configHref(a.id), primary: false }
          : { kind: "run", label: t("useForRequests"), run: "useForRequests", primary: false },
    );
  }

  if (c.kind === "exhausted" && a.health?.action === "allow_paid_usage") {
    return make(
      "paid_usage",
      t("paidHeld"),
      join(t("paidHeldWhy", { provider }), backLine(c.until, now), t("paidAllow")),
      { kind: "link", label: t("seeWhatToDo"), href: accountHref(a.id), primary: false },
      c.until,
    );
  }

  const credit = c.kind === "exhausted" ? outOfCredit(a) : undefined;
  if (credit)
    return make("exhausted", t("noCredit"), t("says", { provider, said: credit }), {
      kind: "run",
      label: t("tryNow"),
      run: "clearCooldown",
      primary: false,
    });

  if (c.kind === "exhausted") {
    const w = usedUpWindow(limits);
    return make(
      "exhausted",
      t("usedUp"),
      join(
        w ? t("windowUsedUp", { window: windowName(w).toLowerCase() }) : t("limitUsedUp"),
        backLine(c.until, now) ?? t("backItself"),
      ),
      a.kind === "api_key"
        ? undefined
        : { kind: "run", label: t("checkNow"), run: "checkQuota", primary: false },
      c.until,
    );
  }

  if (c.kind === "waiting_for_home")
    return {
      ...make(
        "waiting_for_home",
        t("waitingForHome"),
        join(t("waitingForHomeWhy", { provider }), t("backItself")),
      ),
      shared: "home_away",
    };

  if (c.kind === "cooling") {
    const why =
      c.block?.scope === "provider"
        ? t("paused", { provider })
        : c.block?.kind === "rate_limit"
          ? t("rateLimited", { provider })
          : c.block?.code === "auth" || c.block?.code === "permission"
            ? t("refusedNow", { provider })
            : t("failing", { provider });
    const cooling = make(
      "cooling",
      t("coolingDown"),
      join(why, backLine(c.until, now)),
      { kind: "run", label: t("tryNow"), run: "clearCooldown", primary: false },
      c.until,
    );
    return c.block?.scope === "provider" ? { ...cooling, shared: "paused" } : cooling;
  }

  if (keptAside(a, ctx.servingKind)) {
    const chain = chainFor(a, ctx.chains);
    const serving = servingWord(ctx.servingKind);
    const status: AccountStatus = make(
      "kept_aside",
      t("keptAside"),
      chain ? t("asideChained", { provider, serving, model: chain }) : t("asideWhy", { provider, serving }),
      routingFix(),
    );
    return chain ? { ...status, chain } : status;
  }

  const tryNow: StatusFix = { kind: "run", label: t("tryNow"), run: "clearCooldown", primary: false };
  const back = standsBack(a, c.resting, now);
  if (back) return make("serving", t("serving"), back.sentence, tryNow, back.until);

  const first = c.resting[0];
  if (first) {
    const until = Math.max(...c.resting.map((r) => r.until));
    const clock = clockText(until, now);
    return make(
      "serving",
      t("serving"),
      c.resting.length === 1 && first.said
        ? t("modelRefused", { provider, model: first.model, said: sentence(first.said) })
        : c.resting.length === 1
          ? t("modelPaused", { model: first.model, clock })
          : t("modelsPaused", { count: c.resting.length, clock }),
      tryNow,
      until,
    );
  }
  const said = a.health?.failures?.said ?? spentKey(a);
  return make("serving", t("serving"), said && t("refusedLast", { provider, said: sentence(said) }));
}
