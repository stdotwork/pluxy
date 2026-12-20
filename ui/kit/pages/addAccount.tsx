import { useId, useLayoutEffect, useMemo, useRef, useState } from "preact/hooks";
import {
  type Account,
  type Gate,
  type LoginMethod,
  type LoginMethodsExtension,
  type Package,
  problem,
  quotaReaders,
  type SetupPick,
} from "../api";
import { Popover } from "../base";
import { ProviderPlanPill } from "../base/pill";
import { useInstaller } from "../extensions/consent";
import { Icon, type IconName } from "../icons";
import { LoginFlow, needsForm } from "../loginFlow";
import { LoginProxy, useLoginProxy } from "../loginProxy";
import {
  keptAside,
  Phases,
  ProviderMark,
  providerColour,
  providerName,
  providerPools,
  StatePane,
  useNaming,
  useWindows,
} from "../parts";
import { accountIdentities, usePrivacy } from "../privacy";
import type { PageDef } from "../shell";
import { rich, strings } from "../strings";
import { Button, Notice, PageHead, useKit, useLoad, usePoll } from "../ui";
import { nameProblem } from "./accounts.helpers";
import { recommendedWay, shortId, splitKinds } from "./addAccount.helpers";
import { AuthImport } from "./authImport";
import { servingKind } from "./routing.helpers";
import { installAttempt, kindTitle, MAIN_KINDS, providerPicks } from "./setup.helpers";

const CHECK_ASKS = 10;

const t = strings("addAccount", {
  title: "Add an account",
  loading: "Loading sign-in methods…",
  failed: "Could not read the sign-in methods.",
  empty: "There is no AI service to sign in with yet.",
  emptyHelp: "An AI service is what pluxy talks to, such as Claude or ChatGPT. Add one in Extensions.",
  openExtensions: "Open Extensions",
  chooseProvider: "Which AI service is this account for?",
  providers: "AI services",
  moreProviders: "More AI services",
  moreCount: "{count} more",
  back: "All AI services",
  notInstalled: "Not installed yet: pluxy installs it first",
  installTitle: "Install {service}?",
  installLead:
    "pluxy needs the {service} AI service before you can add its account. It takes a few seconds, and nothing else is changed.",
  installNow: "Install and continue",
  installing: "Installing…",
  installFailed: "Could not install {service}: {error}",
  installUnverified:
    "pluxy cannot check who made {service}. Install it only if you trust where it came from.",
  installAnyway: "Install anyway",
  installWaiting: "Installed. Starting {service}…",
  installSlow: "{service} is installed but has not started yet.",
  bySubscription: "With your subscription",
  byKey: "With an API key, paid per use",
  byOther: "Other ways",
  joinsSubs: {
    one: "It joins your {provider} subscription in one pool: pluxy shares requests between them.",
    other: "It joins your {count} {provider} subscriptions in one pool: pluxy shares requests between them.",
  },
  joinsKeys: {
    one: "It joins your {provider} API key in one pool.",
    other: "It joins your {count} {provider} API keys in one pool.",
  },
  keyAside:
    "{provider} requests keep using your subscriptions, so pluxy keeps a key aside. It is used only if you add it to a fallback in Routing: a list of what to try once your subscriptions are out.",
  keyAsideShort: "Kept aside: your subscriptions serve first.",
  subAside:
    "{provider} requests use your API keys first, so pluxy keeps a subscription aside. Change the order in Routing.",
  subAsideShort: "Kept aside: your API keys serve first.",
  whyAside: "Why it is kept aside",
  haveCount: { one: "{count} account", other: "{count} accounts" },
  pooledWith: "pluxy pools it with {names}.",
  keptAsideAdded:
    "pluxy keeps it aside: {provider} requests use your subscriptions. It is used only if you add it to a fallback in Routing: a list of what to try once your subscriptions are out.",
  choose: "Choose how to add it.",
  methods: "Ways to add it",
  recommended: "Recommended",
  otherWays: { one: "{count} other way", other: "{count} other ways" },
  otherWaysList: "Other ways to add it",
  browser: "Sign in with your account in your browser.",
  device: "Get a code to enter on another device, for a computer with no browser.",
  api_key: "Paste an API key from the service.",
  pasteThe: "Paste the {what}.",
  pasteToken: "Paste a token or key from the service.",
  start: "Start",
  startMethod: "Start: {method}",
  startRecommended: "Start: {method} (Recommended)",
  added: "Added {name}.",
  updated: "{name} was already in pluxy, so pluxy updated its sign-in.",
  addedWithPlan: "Added {name} {about}",
  addedPlanAbout: "({provider}, {plan})",
  addedUnnamed: "Added your {account}.",
  addedUnnamedWithPlan: "Added your {account} {about}",
  addedUnnamedPlanAbout: "({plan})",
  checking: "Checking it with the service…",
  checkOk: "pluxy checked it with the service, and it works.",
  checkFailed: "pluxy could not check it with the service: {error}",
  name: "Name",
  nameHelp: "How the account is called in lists. You can change it later.",
  namePlaceholder: "For example: Work OpenRouter",
  saveName: "Save name",
  saved: "Saved.",
  openAccount: "Open account",
  another: "Add another",
  claudeSummary: "Claude Pro or Max, or an Anthropic API key",
  codexSummary: "ChatGPT Plus or Pro, or an OpenAI API key",
  geminiSummary: "A Google AI key, or Vertex AI",
  compatibleSummary: "OpenRouter, DeepSeek or any service with an OpenAI-style key",
  kindBrowser: "browser sign-in",
  kindDevice: "device code",
  kindKey: "API key",
  kindsOr: "{list} or {last}",
  onlyQuota: "Only show its quota",
  onlyQuotaHelp:
    "pluxy shows the account's quota and sends it no requests. You can change this later on its page.",
  readerOnly: "Accounts of {provider} only show their quota; pluxy sends them no requests.",
  quotaOption: "Use it only for quota",
});

interface MethodRow {
  id: string;
  extension: string;
  method: LoginMethod;
}

export interface ProviderChoice {
  id: string;
  title?: string;
  account?: string;
}

export interface MethodGroup {
  extension: string;
  title: string;
  account: string;
  titled: boolean;
  rows: MethodRow[];
}

export function groupMethods(
  extensions: LoginMethodsExtension[],
  providers?: ProviderChoice[],
): MethodGroup[] {
  const shown = providers
    ? providers.flatMap((choice) =>
        extensions
          .filter((extension) => extension.extension === choice.id)
          .slice(0, 1)
          .map((extension) => ({ extension, title: choice.title, account: choice.account })),
      )
    : extensions.map((extension) => ({ extension, title: undefined, account: undefined }));
  return shown
    .filter(({ extension }) => (extension.methods ?? []).length > 0)
    .map(({ extension, title, account }) => ({
      extension: extension.extension,
      title: title || providerName(extension.extension),
      account: account ?? `${title || providerName(extension.extension)} account`,
      titled: Boolean(title),
      rows: extension.methods.map((method) => ({
        id: `${extension.extension}/${method.method}`,
        extension: extension.extension,
        method,
      })),
    }));
}

function QuotaOnlyChoice(props: {
  folded: boolean;
  checked: boolean;
  disabled: boolean;
  onChange(on: boolean): void;
}) {
  const help = useId();
  const choice = (
    <div class="quota-only-choice" data-part="quota-only-choice">
      <span class="way-icon" aria-hidden="true">
        <Icon name="gauge" size={16} />
      </span>
      <div class="quota-only-text">
        <label class="switch quota-only-switch">
          <input
            type="checkbox"
            role="switch"
            aria-checked={props.checked}
            aria-describedby={help}
            checked={props.checked}
            disabled={props.disabled}
            onChange={(e) => props.onChange(e.currentTarget.checked)}
          />
          <span class="track" data-slot="switch" aria-hidden="true" />
          <span class="quota-only-label">{t("onlyQuota")}</span>
        </label>
        <p class="muted" id={help}>
          {t("onlyQuotaHelp")}
        </p>
      </div>
    </div>
  );
  if (!props.folded) return choice;
  return (
    <details class="login-more" data-part="quota-only-option">
      <summary>{t("quotaOption")}</summary>
      {choice}
    </details>
  );
}

function loneForm(open: MethodGroup[]): MethodRow | undefined {
  const only = open.length === 1 ? open[0] : undefined;
  const row = only?.rows.length === 1 ? only.rows[0] : undefined;
  return row && needsForm(row.method) ? row : undefined;
}

function sentenceStart(label: string): string {
  return /^\p{Lu}\p{Lu}/u.test(label) ? label : label.charAt(0).toLowerCase() + label.slice(1);
}

export function methodWords(method: LoginMethod): string {
  if (method.about) return method.about;
  if (method.kind === "api_key" && method.method !== "api_key") {
    const label = method.inputs?.[0]?.label;
    return label ? t("pasteThe", { what: sentenceStart(label) }) : t("pasteToken");
  }
  return method.kind === "browser" || method.kind === "device" || method.kind === "api_key"
    ? t(method.kind)
    : method.kind;
}

export function wayIcon(method: LoginMethod): IconName {
  if (method.kind === "browser") return "globe";
  if (method.kind === "device") return "devices";
  if (method.kind !== "api_key") return "plug";
  if (method.method === "api_key") return "key";
  return (method.inputs ?? []).some((input) => input.secret) ? "lock" : "file";
}

function displayName(group: Pick<MethodGroup, "extension" | "title" | "titled">): string {
  return (!group.titled && MAIN_KINDS.find((kind) => kind.id === group.extension)?.title) || group.title;
}

function tileSummary(group: MethodGroup): string {
  switch (shortId(group.extension)) {
    case "claude":
      return t("claudeSummary");
    case "codex":
      return t("codexSummary");
    case "gemini":
      return t("geminiSummary");
    case "openai-compatible":
      return t("compatibleSummary");
  }
  const words = [...new Set(group.rows.map((row) => row.method.kind))].map((kind) =>
    kind === "browser"
      ? t("kindBrowser")
      : kind === "device"
        ? t("kindDevice")
        : kind === "api_key"
          ? t("kindKey")
          : kind,
  );
  const last = words.pop();
  const text = words.length > 0 ? t("kindsOr", { list: words.join(", "), last: last ?? "" }) : (last ?? "");
  return text.charAt(0).toUpperCase() + text.slice(1);
}

function HaveCount(props: { count: number }) {
  if (props.count === 0) return null;
  return (
    <span class="provider-count">
      <Icon name="accounts" size={12} />
      {t("haveCount", { count: props.count })}
    </span>
  );
}

function ProviderTile(props: { group: MethodGroup; compact?: boolean; count: number; onPick: () => void }) {
  const title = displayName(props.group);
  return (
    <li>
      <button
        type="button"
        data-part="provider-tile"
        data-extension={props.group.extension}
        data-compact={props.compact ? "" : undefined}
        style={{ "--tile-tint": providerColour(props.group.extension) }}
        onClick={props.onPick}
      >
        <ProviderMark extension={props.group.extension} size={props.compact ? "medium" : "large"} />
        <span class="provider-text">
          <span class="provider-name">
            <strong>{title}</strong>
            <HaveCount count={props.count} />
          </span>
          {!props.compact && <span class="muted">{tileSummary(props.group)}</span>}
        </span>
        <span class="provider-go" aria-hidden="true">
          <Icon name="chevron" size={14} />
        </span>
      </button>
    </li>
  );
}

function MissingTile(props: { pick: SetupPick; onPick: () => void }) {
  return (
    <li>
      <button
        type="button"
        data-part="provider-tile"
        data-extension={props.pick.id}
        data-missing=""
        data-compact=""
        onClick={props.onPick}
      >
        <ProviderMark extension={props.pick.id} />
        <span class="provider-text">
          <strong>{kindTitle(props.pick)}</strong>
        </span>
        <span class="provider-go" aria-hidden="true">
          <Icon name="download" size={14} />
        </span>
      </button>
    </li>
  );
}

type Installing =
  | { phase: "idle" }
  | { phase: "busy" }
  | { phase: "unverified"; gate?: Gate }
  | { phase: "failed"; error: string }
  | { phase: "waiting"; tries: number };

const START_TRIES = 15;

function InstallService(props: { pick: SetupPick; onWait: () => void; onBack: () => void }) {
  const { api, unauthorized } = useKit();
  const [state, setState] = useState<Installing>({ phase: "idle" });
  const service = kindTitle(props.pick);
  const installer = useInstaller<Package | undefined>(() => {
    setState({ phase: "waiting", tries: 0 });
    props.onWait();
  });
  usePoll(
    () => {
      if (state.phase !== "waiting") return;
      setState({ phase: "waiting", tries: state.tries + 1 });
      props.onWait();
    },
    1000,
    state.phase === "waiting" && state.tries < START_TRIES,
  );
  const anyway = (gate: Gate) =>
    installer.ask(
      installAttempt(api, props.pick.id, gate, (reply) => {
        const result = reply.body?.results.find((x) => x.id === props.pick.id);
        if (result?.status === "error") setState({ phase: "failed", error: result.error ?? "" });
      }),
      gate,
    );
  const install = async () => {
    setState({ phase: "busy" });
    const r = await api.applySetup([props.pick.id]);
    if (r.status === 401) return unauthorized();
    const why = problem(r);
    if (why !== undefined) return setState({ phase: "failed", error: why });
    const result = r.body?.results.find((x) => x.id === props.pick.id);
    if (result?.status === "unverified") return setState({ phase: "unverified", gate: result.gate });
    if (result?.status === "error") return setState({ phase: "failed", error: result.error ?? "" });
    setState({ phase: "waiting", tries: 0 });
    props.onWait();
  };
  const busy =
    installer.busy || state.phase === "busy" || (state.phase === "waiting" && state.tries < START_TRIES);
  return (
    <section
      class="install-service card"
      data-part="install-service"
      aria-label={t("installTitle", { service })}
    >
      <div class="provider-head">
        <ProviderMark extension={props.pick.id} size="large" />
        <div class="provider-head-text">
          <h2>{t("installTitle", { service })}</h2>
          <p class="muted">{t("installLead", { service })}</p>
        </div>
      </div>
      {state.phase === "unverified" && <Notice tone="warn">{t("installUnverified", { service })}</Notice>}
      {state.phase === "failed" && (
        <Notice tone="danger">{t("installFailed", { service, error: state.error })}</Notice>
      )}
      {state.phase === "waiting" && (
        <p class="muted" role="status">
          {state.tries < START_TRIES ? t("installWaiting", { service }) : t("installSlow", { service })}
        </p>
      )}
      <div class="actions">
        {state.phase === "unverified" ? (
          state.gate ? (
            <Button variant="danger" onClick={() => state.gate && anyway(state.gate)}>
              {t("installAnyway")}
            </Button>
          ) : (
            <a href="#/extensions">{t("openExtensions")}</a>
          )
        ) : (
          <Button variant="primary" disabled={busy} onClick={install}>
            <Icon name="download" size={14} />
            {state.phase === "busy" ? t("installing") : t("installNow")}
          </Button>
        )}
        <Button variant="ghost" disabled={state.phase === "busy" || installer.busy} onClick={props.onBack}>
          {t("back")}
        </Button>
      </div>
      {installer.dialog}
    </section>
  );
}

function providerFromHash(): string | undefined {
  if (typeof location === "undefined") return undefined;
  const query = location.hash.split("?")[1];
  if (!query) return undefined;
  return new URLSearchParams(query).get("provider")?.trim() || undefined;
}

type PayKind = "subscription" | "key" | "other";

export const payKind = (method: LoginMethod): PayKind =>
  method.access === "subscription" || method.access === "key"
    ? method.access
    : method.kind === "browser" || method.kind === "device"
      ? "subscription"
      : method.kind === "api_key" && method.method === "api_key"
        ? "key"
        : "other";

interface Hint {
  line: string;
  more?: string;
}

export function poolHint(
  kind: PayKind,
  extension: string,
  provider: string,
  accounts: Account[],
): Hint | undefined {
  if (!providerPools(extension)) return undefined;
  const all = accounts.filter((a) => a.extension === extension);
  const serving = servingKind(all);
  const mine = all.filter((a) => !a.quota_only && !a.disabled);
  const subs = mine.filter((a) => a.kind === "oauth").length;
  const keys = mine.filter((a) => a.kind === "api_key").length;
  if (kind === "subscription") {
    if (serving === "api_key") return { line: t("subAsideShort"), more: t("subAside", { provider }) };
    return subs > 0 ? { line: t("joinsSubs", { count: subs, provider }) } : undefined;
  }
  if (kind === "key") {
    if (serving === "oauth") return { line: t("keyAsideShort"), more: t("keyAside", { provider }) };
    return keys > 0 ? { line: t("joinsKeys", { count: keys, provider }) } : undefined;
  }
  return undefined;
}

function PoolHint(props: { hint: Hint }) {
  const [open, setOpen] = useState(false);
  const anchor = useRef<HTMLButtonElement>(null);
  return (
    <div class="method-pay-hint">
      <Icon name="layers" size={14} />
      <span>{props.hint.line}</span>
      {props.hint.more && (
        <>
          <button
            ref={anchor}
            type="button"
            class="b-button"
            data-part="button"
            data-slot="button"
            data-variant="ghost"
            data-size="small"
            data-icon-only=""
            aria-label={t("whyAside")}
            aria-expanded={open}
            onClick={() => setOpen(!open)}
          >
            <Icon name="info" size={14} />
          </button>
          <Popover anchor={anchor} open={open} onClose={() => setOpen(false)} label={t("whyAside")}>
            <p class="method-pay-more">{props.hint.more}</p>
          </Popover>
        </>
      )}
    </div>
  );
}

function PoolLine(props: { account: Account; accounts: Account[] }) {
  const naming = useNaming(props.accounts);
  const a = props.account;
  if (!providerPools(a.extension)) return null;
  const mine = props.accounts.filter((x) => x.extension === a.extension);
  const provider = providerName(a.extension);
  if (keptAside(a, servingKind(mine)))
    return (
      <p class="muted" data-part="account-pool-line">
        {t("keptAsideAdded", { provider })}
      </p>
    );
  const names = mine
    .filter((x) => x.id !== a.id && !x.disabled && !x.quota_only && (x.kind ?? "") === (a.kind ?? ""))
    .map(naming.of);
  if (names.length === 0) return null;
  return (
    <p class="muted" data-part="account-pool-line">
      {t("pooledWith", { names: names.join(", ") })}
    </p>
  );
}

function Added(props: {
  id: string;
  group: MethodGroup;
  updated?: boolean;
  embedded?: boolean;
  onAnother: () => void;
}) {
  const { api, unauthorized } = useKit();
  const p = usePrivacy();
  const accounts = useLoad(api.accounts);
  const account: Account | undefined = accounts.data?.accounts.find((a) => a.id === props.id);
  const one = useMemo(() => (account ? [account] : []), [account]);
  const windows = useWindows(one).get(props.id);
  const plan = (windows?.plan ?? account?.quota?.quota.plan)?.trim() || undefined;
  const tier = windows?.tier ?? account?.quota?.quota.plan_tier;
  const label = account?.label?.trim() ?? "";
  const saved0 = p.on ? "" : label;
  const [typed, setTyped] = useState<string>();
  const [kept, setKept] = useState<string>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const [saved, setSaved] = useState(false);
  const field = useRef<HTMLInputElement>(null);
  const value = typed ?? saved0;
  const unchanged = value.trim() === (kept ?? saved0).trim();
  const ready = accounts.phase !== "loading";
  const check = account?.check;
  const asks = useRef(0);
  const waiting = ready && (check === undefined || check.state === "checking") && asks.current < CHECK_ASKS;
  usePoll(
    () => {
      asks.current++;
      accounts.reload();
    },
    1000,
    waiting,
  );
  useLayoutEffect(() => {
    if (ready) field.current?.focus();
  }, [ready]);
  const save = async () => {
    const why = nameProblem(value);
    if (why) return setError(why);
    setBusy(true);
    setError(undefined);
    setSaved(false);
    const r = await api.setAccount(props.id, { label: value.trim() });
    setBusy(false);
    if (r.status === 401) return unauthorized();
    const failed = problem(r);
    if (failed !== undefined)
      return setError(p.text(failed, [...accountIdentities(account ?? {}), props.id]));
    setKept(value.trim());
    setSaved(true);
  };
  const provider = displayName(props.group);
  const planAbout = (text: string) => (
    <span class="added-about">
      {rich(text, {
        plan: <ProviderPlanPill provider={props.group.extension} plan={plan ?? ""} tier={tier} />,
      })}
    </span>
  );
  const heading = props.updated
    ? t("updated", { name: label ? p.id(label) : props.group.account })
    : label
      ? plan
        ? rich(t("addedWithPlan", { name: p.id(label) }), {
            about: planAbout(t("addedPlanAbout", { provider })),
          })
        : t("added", { name: p.id(label) })
      : plan
        ? rich(t("addedUnnamedWithPlan", { account: props.group.account }), {
            about: planAbout(t("addedUnnamedPlanAbout")),
          })
        : t("addedUnnamed", { account: props.group.account });
  return (
    <section class="added card" data-part="account-added">
      <div class="added-head" role="status">
        <span class="added-check">
          <Icon name="check" size={18} />
        </span>
        <div class="added-text">
          <strong>{heading}</strong>
          {!plan && (
            <span class="added-provider">
              <ProviderMark extension={props.group.extension} />
              <span class="muted">{provider}</span>
            </span>
          )}
        </div>
      </div>
      {check?.state === "ok" && (
        <p class="added-line" data-part="account-check" data-tone="ok">
          <Icon name="serving" size={14} />
          {t("checkOk")}
        </p>
      )}
      {check?.state === "failed" && (
        <Notice tone="warn">
          {t("checkFailed", {
            error: p.text(check.error?.message ?? "", [...accountIdentities(account ?? {}), props.id]),
          })}
        </Notice>
      )}
      {waiting && (
        <p class="added-line muted" data-part="account-check" data-tone="busy">
          <span class="login-spinner" aria-hidden="true" />
          {t("checking")}
        </p>
      )}
      {account && <PoolLine account={account} accounts={accounts.data?.accounts ?? []} />}
      <form
        class="added-name"
        onSubmit={(e) => {
          e.preventDefault();
          void save();
        }}
      >
        <div class="added-name-row">
          <label class="field" data-part="field">
            <span class="label">{t("name")}</span>
            <input
              data-slot="input"
              ref={field}
              type="text"
              autocomplete="off"
              aria-describedby="added-name-help"
              placeholder={p.on && label ? p.id(label) : t("namePlaceholder")}
              value={value}
              disabled={!ready}
              aria-invalid={error ? "true" : undefined}
              onInput={(e) => {
                setTyped(e.currentTarget.value);
                setError(undefined);
                setSaved(false);
              }}
            />
          </label>
          <Button type="submit" disabled={busy || !ready || unchanged}>
            {t("saveName")}
          </Button>
        </div>
        <p class="hint" id="added-name-help">
          {t("nameHelp")}
        </p>
        {error && <Notice tone="danger">{error}</Notice>}
        {saved && <Notice tone="ok">{t("saved")}</Notice>}
      </form>
      <div class="actions">
        {!props.embedded && (
          <a
            class="btn"
            data-part="button"
            data-variant="primary"
            href={`#/accounts/${encodeURIComponent(props.id)}`}
          >
            {t("openAccount")}
          </a>
        )}
        <Button onClick={props.onAnother}>
          <Icon name="plus" size={14} />
          {t("another")}
        </Button>
      </div>
    </section>
  );
}

export function AddAccountPage(
  props: { onSuccess?: (accountId: string) => void; embedded?: boolean; providers?: ProviderChoice[] } = {},
) {
  const { api } = useKit();
  const methods = useLoad(api.loginMethods);
  const packages = useLoad(api.packages);
  const readers = quotaReaders(packages.data?.packages ?? []);
  const setup = useLoad(api.setup);
  const accounts = useLoad(api.accounts);
  const [quotaOnly, setQuotaOnly] = useState(false);
  const proxy = useLoginProxy();
  const [installing, setInstalling] = useState<SetupPick>();
  const [provider, setProvider] = useState<string | undefined>(() =>
    props.embedded ? undefined : providerFromHash(),
  );
  const [selected, setSelected] = useState<string>();
  const [added, setAdded] = useState<{ id: string; group: MethodGroup; updated?: boolean }>();
  const [attempt, setAttempt] = useState(0);
  const [moreOpen, setMoreOpen] = useState(false);
  const root = useRef<HTMLDivElement>(null);
  const last = useRef<string | undefined>(undefined);
  const autoOpen = useRef(false);
  const lastProvider = useRef<string | undefined>(undefined);
  const [backs, setBacks] = useState(0);
  useLayoutEffect(() => {
    if (selected !== undefined || added !== undefined || attempt === 0) return;
    const own = last.current && `[data-method=${JSON.stringify(last.current)}] button`;
    (
      (own && root.current?.querySelector<HTMLElement>(own)) ||
      root.current?.querySelector<HTMLElement>('[data-part="method"] button')
    )?.focus();
  }, [selected, added, attempt]);
  useLayoutEffect(() => {
    if (provider === undefined || autoOpen.current) return;
    (
      root.current?.querySelector<HTMLElement>('[data-part="method"] button[data-variant="primary"]') ||
      root.current?.querySelector<HTMLElement>('[data-part="method"] button') ||
      root.current?.querySelector<HTMLElement>(".provider-back button")
    )?.focus();
  }, [provider]);
  useLayoutEffect(() => {
    if (backs === 0 || provider !== undefined) return;
    const own = lastProvider.current && `[data-extension=${JSON.stringify(lastProvider.current)}]`;
    (
      (own && root.current?.querySelector<HTMLElement>(own)) ||
      root.current?.querySelector<HTMLElement>('[data-part="provider-tile"]')
    )?.focus();
  }, [backs, provider]);
  const reset = () => {
    setSelected(undefined);
    setAdded(undefined);
    setQuotaOnly(false);
    setAttempt((n) => n + 1);
  };
  const another = () => {
    proxy.clear();
    reset();
  };
  const groups = (data: { extensions: LoginMethodsExtension[] }) =>
    groupMethods(data.extensions ?? [], props.providers);
  const missingOf = (data: { extensions: LoginMethodsExtension[] }): SetupPick[] => {
    if (props.embedded || !setup.data) return [];
    const have = new Set(groups(data).map((g) => g.extension));
    const picks = providerPicks(setup.data).filter((pick) => !pick.installed && !have.has(pick.id));
    const main = MAIN_KINDS.flatMap((kind) => picks.filter((pick) => pick.id === kind.id));
    return [...main, ...picks.filter((pick) => !main.includes(pick))];
  };
  const scopeOf = (data: { extensions: LoginMethodsExtension[] }) => {
    const all = groups(data);
    const missing = missingOf(data);
    const alone = props.embedded || (all.length === 1 && missing.length === 0);
    const open = alone ? all : all.filter((group) => group.extension === provider);
    return { all, missing, alone, open };
  };
  const lone = methods.data ? loneForm(scopeOf(methods.data).open) : undefined;
  autoOpen.current = lone !== undefined && added === undefined;
  const chosen = selected ?? (added === undefined ? lone?.id : undefined);
  const others = accounts.data?.accounts ?? [];
  const have = (extension: string) => others.filter((a) => a.extension === extension).length;
  return (
    <>
      {!props.embedded && <PageHead title={t("title")} />}
      <div class="add-account stack" ref={root}>
        {added !== undefined ? (
          <Added
            id={added.id}
            group={added.group}
            updated={added.updated}
            embedded={props.embedded}
            onAnother={another}
          />
        ) : (
          <Phases
            load={methods}
            loading={t("loading")}
            failed={{ title: t("failed") }}
            isEmpty={(data) => groups(data).length === 0 && missingOf(data).length === 0}
            empty={
              <StatePane
                kind="empty"
                title={t("empty")}
                primary={{ label: t("openExtensions"), href: "#/extensions" }}
              >
                {t("emptyHelp")}
              </StatePane>
            }
          >
            {(data) => {
              const { all, missing, alone, open } = scopeOf(data);
              const toInstall =
                missing.find((pick) => pick.id === provider) ??
                (installing?.id === provider ? installing : undefined);
              if (toInstall && !all.some((g) => g.extension === provider)) {
                return (
                  <InstallService
                    pick={toInstall}
                    onWait={() => {
                      setInstalling(toInstall);
                      methods.reload();
                      setup.reload();
                    }}
                    onBack={() => {
                      setProvider(undefined);
                      setBacks((n) => n + 1);
                    }}
                  />
                );
              }
              if (!alone && (provider === undefined || !all.some((g) => g.extension === provider))) {
                const { tiles, more } = splitKinds(all);
                const pick = (group: MethodGroup) => () => {
                  lastProvider.current = group.extension;
                  setProvider(group.extension);
                  setQuotaOnly(false);
                  proxy.clear();
                };
                return (
                  <>
                    <h2 class="add-account-question">{t("chooseProvider")}</h2>
                    <ul class="provider-tiles" data-part="provider-tiles" aria-label={t("providers")}>
                      {tiles.map((group) => (
                        <ProviderTile
                          key={group.extension}
                          group={group}
                          count={have(group.extension)}
                          onPick={pick(group)}
                        />
                      ))}
                      {more.length > 0 && (
                        <li class="provider-more-item">
                          <button
                            type="button"
                            class="provider-more"
                            aria-expanded={moreOpen}
                            onClick={() => setMoreOpen(!moreOpen)}
                          >
                            <span class="provider-more-mark" aria-hidden="true">
                              <Icon name="grid" size={16} />
                            </span>
                            <span class="provider-text">
                              <strong>{t("moreProviders")}</strong>
                              <span class="muted">{t("moreCount", { count: more.length })}</span>
                            </span>
                            <span class="provider-go" aria-hidden="true">
                              <Icon name="chevron" size={14} />
                            </span>
                          </button>
                        </li>
                      )}
                    </ul>
                    {moreOpen && more.length > 0 && (
                      <ul
                        class="provider-tiles"
                        data-part="provider-tiles"
                        data-more=""
                        aria-label={t("moreProviders")}
                      >
                        {more.map((group) => (
                          <ProviderTile
                            key={group.extension}
                            group={group}
                            compact
                            count={have(group.extension)}
                            onPick={pick(group)}
                          />
                        ))}
                      </ul>
                    )}
                    {missing.length > 0 && (
                      <>
                        <p class="provider-missing-head">
                          <Icon name="download" size={14} />
                          {t("notInstalled")}
                        </p>
                        <ul
                          class="provider-tiles"
                          data-part="provider-tiles"
                          data-more=""
                          aria-label={t("notInstalled")}
                        >
                          {missing.map((pickable) => (
                            <MissingTile
                              key={pickable.id}
                              pick={pickable}
                              onPick={() => {
                                lastProvider.current = pickable.id;
                                setProvider(pickable.id);
                              }}
                            />
                          ))}
                        </ul>
                      </>
                    )}
                  </>
                );
              }
              return (
                <>
                  {!alone && chosen === undefined && (
                    <div class="provider-back">
                      <Button
                        variant="ghost"
                        onClick={() => {
                          setProvider(undefined);
                          setBacks((n) => n + 1);
                        }}
                      >
                        <Icon name="chevron" size={14} />
                        {t("back")}
                      </Button>
                    </div>
                  )}
                  {props.embedded && chosen === undefined && <p class="add-account-choose">{t("choose")}</p>}
                  {open.map((group) => {
                    const shown = chosen ? group.rows.filter((row) => row.id === chosen) : group.rows;
                    if (shown.length === 0) return null;
                    const suggested = recommendedWay(group.rows.map((row) => row.method));
                    const filled = props.embedded
                      ? undefined
                      : (suggested ?? (group.rows.length === 1 ? group.rows[0]?.method.method : undefined));
                    const title = displayName(group);
                    return (
                      <section
                        key={group.extension}
                        class="method-group"
                        data-part="method-group"
                        data-extension={group.extension}
                        aria-label={title}
                      >
                        <div class="provider-head">
                          <ProviderMark extension={group.extension} size="large" />
                          <div class="provider-head-text">
                            <h2>{title}</h2>
                            {!props.embedded && chosen === undefined && <p class="muted">{t("choose")}</p>}
                          </div>
                          {!props.embedded && <HaveCount count={have(group.extension)} />}
                        </div>
                        {(["subscription", "key", "other"] as const).map((pay) => {
                          const rows = shown.filter((row) => payKind(row.method) === pay);
                          if (rows.length === 0) return null;
                          const main = rows.filter((row) => !row.method.more || chosen === row.id);
                          const extra = rows.filter((row) => row.method.more && chosen !== row.id);
                          const renderRow = (row: (typeof rows)[number]) => {
                            const label = row.method.label || row.method.method;
                            return (
                              <li
                                key={row.id}
                                class="method"
                                data-part="method"
                                data-method={row.id}
                                data-open={chosen === row.id ? "" : undefined}
                                data-primary={filled === row.method.method ? "" : undefined}
                              >
                                {lone?.id !== row.id && (
                                  <div class="method-row">
                                    <span class="way-icon" aria-hidden="true">
                                      <Icon name={wayIcon(row.method)} size={16} />
                                    </span>
                                    <span class="method-text">
                                      <strong>
                                        {label}
                                        {suggested === row.method.method && (
                                          <>
                                            {" "}
                                            <span class="method-badge">{t("recommended")}</span>
                                          </>
                                        )}
                                      </strong>
                                      <span class="muted">{methodWords(row.method)}</span>
                                    </span>
                                    {chosen !== row.id && (
                                      <Button
                                        variant={filled === row.method.method ? "primary" : undefined}
                                        disabled={chosen !== undefined}
                                        label={t(
                                          suggested === row.method.method
                                            ? "startRecommended"
                                            : "startMethod",
                                          { method: label },
                                        )}
                                        onClick={() => {
                                          if (!proxy.ready()) return;
                                          last.current = row.id;
                                          setSelected(row.id);
                                        }}
                                      >
                                        {t("start")}
                                      </Button>
                                    )}
                                  </div>
                                )}
                                {chosen === row.id && (
                                  <LoginFlow
                                    key={`${row.id}/${attempt}`}
                                    extension={row.extension}
                                    method={row.method}
                                    quotaOnly={!props.embedded && quotaOnly && !readers.has(row.extension)}
                                    loginProxy={proxy.url}
                                    keepProxy={proxy.keep}
                                    onSuccess={(id, updated) => {
                                      setAdded({ id, group, updated });
                                      setSelected(undefined);
                                      props.onSuccess?.(id);
                                    }}
                                    beforeStart={proxy.ready}
                                    leave={lone?.id === row.id && alone ? "none" : "back"}
                                    onReset={() => {
                                      reset();
                                      if (lone?.id === row.id && !alone) {
                                        setProvider(undefined);
                                        setBacks((n) => n + 1);
                                      }
                                    }}
                                  />
                                )}
                              </li>
                            );
                          };
                          const kinds = new Set(group.rows.map((row) => payKind(row.method)));
                          const hint =
                            chosen === undefined ? poolHint(pay, group.extension, title, others) : undefined;
                          return (
                            <div key={pay} class="method-pay" data-part="method-pay" data-pay={pay}>
                              {kinds.size > 1 && chosen === undefined && (
                                <h3 class="method-pay-title">
                                  {t(
                                    pay === "subscription"
                                      ? "bySubscription"
                                      : pay === "key"
                                        ? "byKey"
                                        : "byOther",
                                  )}
                                </h3>
                              )}
                              {hint && <PoolHint hint={hint} />}
                              <ul class="method-list" aria-label={t("methods")}>
                                {main.map(renderRow)}
                              </ul>
                              {extra.length > 0 && (
                                <details class="method-more" data-part="method-more">
                                  <summary>{t("otherWays", { count: extra.length })}</summary>
                                  <ul class="method-list" aria-label={t("otherWaysList")}>
                                    {extra.map(renderRow)}
                                  </ul>
                                </details>
                              )}
                            </div>
                          );
                        })}
                        {!props.embedded &&
                          (chosen === undefined || lone?.extension === group.extension) &&
                          (readers.has(group.extension) ? (
                            <p class="muted" data-part="quota-only-choice">
                              {t("readerOnly", { provider: title })}
                            </p>
                          ) : (
                            <QuotaOnlyChoice
                              folded={lone?.extension === group.extension}
                              checked={quotaOnly}
                              disabled={chosen !== undefined && lone === undefined}
                              onChange={setQuotaOnly}
                            />
                          ))}
                      </section>
                    );
                  })}
                  {(chosen === undefined || lone !== undefined) && <LoginProxy proxy={proxy} offerKeep />}
                </>
              );
            }}
          </Phases>
        )}
        {!props.embedded && (
          <div hidden={chosen !== undefined || added !== undefined}>
            <AuthImport />
          </div>
        )}
      </div>
    </>
  );
}

export const addAccountPage = (): PageDef => ({
  id: "add-account",
  under: "accounts",
  title: t("title"),
  render: () => <AddAccountPage />,
});
