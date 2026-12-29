import type { ComponentChildren } from "preact";
import { useEffect, useId, useLayoutEffect, useMemo, useRef, useState } from "preact/hooks";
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
  isQuotaOnly,
  keptAside,
  Phases,
  ProviderMark,
  providerName,
  providerPools,
  StatePane,
  tryAgainWord,
  useNaming,
  useQuotaMembership,
  useWindows,
} from "../parts";
import { accountIdentities, usePrivacy } from "../privacy";
import { rich, strings } from "../strings";
import { Button, Notice, PageHead, useKit, useLoad, usePoll } from "../ui";
import { nameProblem } from "./accounts.helpers";
import { recommendedWay, splitKinds } from "./addAccount.helpers";
import { AuthImport } from "./authImport";
import { devicesHash } from "./computers";
import { homeName, selectsAccount } from "./devices.helpers";
import { servingKind } from "./routing.helpers";
import { installAttempt, kindTitle, MAIN_KINDS, providerPicks } from "./setup.helpers";
import { pageTitle } from "./titles";
import { useDevices } from "./useComputers";

const CHECK_ASKS = 10;

const t = strings("addAccount", {
  loading: "Loading sign-in methods…",
  failed: "Could not read the sign-in methods.",
  empty: "There is no AI service to sign in with yet.",
  emptyHelp: "An AI service is what pluxy talks to, such as Claude or ChatGPT. Add one in Extensions.",
  openExtensions: "Open Extensions",
  providers: "AI services",
  checkingSharing: "Checking account sharing…",
  proceed: "Continue without checking",
  oneReceives: "Your linked computer is set to receive new accounts.",
  sharingFailed: "Could not check account sharing.",
  receiveNew: {
    one: "{count} of {total} linked computers is set to receive new accounts.",
    other: "{count} of {total} linked computers are set to receive new accounts.",
  },
  noneReceive: "No linked computer is set to receive new accounts.",
  allIncludes: "“All accounts” includes new accounts pluxy can share, even when kept aside.",
  manageSharing: "Manage sharing",
  keepHere: "Keep on this computer",
  sendHome:
    "pluxy sends this account to your home when it can. Your home must share all accounts with this computer.",
  staysHere: "pluxy won’t send this account to your home. You can move it later from Accounts.",
  ifLinked: "If linked, pluxy may send this account to your home.",
  noMove: "This stops a move to your home. If this computer is a home, its sharing settings still apply.",
  home: "Your home",
  online: "Online",
  offline: "Offline",
  connecting: "Connecting…",
  unknown: "Connection unknown",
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
  preparing: "Getting {service} ready…",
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
    "{provider} requests keep using your subscriptions, so pluxy keeps a key aside. It is used only if you add it to a fallback in Accounts › Order & fallbacks: a list of what to try once your subscriptions are out.",
  keyAsideShort: "Kept aside. Your subscriptions have priority.",
  subAside:
    "{provider} requests use your API keys first, so pluxy keeps a subscription aside. Change the order in Accounts › Order & fallbacks.",
  subAsideShort: "Kept aside. Your API keys have priority.",
  whyAside: "Why it is kept aside",
  haveCount: { one: "{count} account", other: "{count} accounts" },
  pooledWith: "pluxy pools it with {names}.",
  keptAsideAdded: "pluxy keeps this account aside.",
  turnedOff: "This account is turned off.",
  quotaOnlyAdded: "pluxy shows the account's quota and sends it no requests.",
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
  pick?: SetupPick;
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

function AccountChoice(props: {
  kind: "quota" | "placement";
  children: ComponentChildren;
  folded?: boolean;
  disabled?: boolean;
  checked: boolean;
  onChange(on: boolean): void;
}) {
  const help = useId();
  const quota = props.kind === "quota";
  const choice = (
    <div class="quota-only-choice" data-part={quota ? "quota-only-choice" : "sharing-preview"}>
      <span class="way-icon" aria-hidden="true">
        <Icon name={quota ? "gauge" : "devices"} size={16} />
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
          <span class="quota-only-label">{t(quota ? "onlyQuota" : "keepHere")}</span>
        </label>
        <p class="muted" id={help}>
          {props.children}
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

function ProviderTile(props: { group: MethodGroup; count: number; onPick: () => void }) {
  const title = displayName(props.group);
  return (
    <li>
      <button
        type="button"
        data-part="provider-tile"
        data-extension={props.group.extension}
        title={props.count > 0 ? t("haveCount", { count: props.count }) : undefined}
        onClick={props.onPick}
      >
        <ProviderMark extension={props.group.extension} />
        <span class="provider-text">
          <span class="provider-name">
            <strong>{title}</strong>
          </span>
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

function useServiceInstall(pick: SetupPick, onWait: () => void) {
  const { api, unauthorized } = useKit();
  const [state, setState] = useState<Installing>({ phase: "idle" });
  const installer = useInstaller<Package | undefined>(() => {
    setState({ phase: "waiting", tries: 0 });
    onWait();
  });
  usePoll(
    () => {
      if (state.phase !== "waiting") return;
      setState({ phase: "waiting", tries: state.tries + 1 });
      onWait();
    },
    1000,
    state.phase === "waiting" && state.tries < START_TRIES,
  );
  const anyway = (gate: Gate) =>
    installer.ask(
      installAttempt(api, pick.id, gate, (reply) => {
        const result = reply.body?.results.find((x) => x.id === pick.id);
        if (result?.status === "error") setState({ phase: "failed", error: result.error ?? "" });
      }),
      gate,
    );
  const install = async () => {
    setState({ phase: "busy" });
    const r = await api.applySetup([pick.id]);
    if (r.status === 401) return unauthorized();
    const why = problem(r);
    if (why !== undefined) return setState({ phase: "failed", error: why });
    const result = r.body?.results.find((x) => x.id === pick.id);
    if (result?.status === "unverified") return setState({ phase: "unverified", gate: result.gate });
    if (result?.status === "error") return setState({ phase: "failed", error: result.error ?? "" });
    setState({ phase: "waiting", tries: 0 });
    onWait();
  };
  const busy =
    installer.busy || state.phase === "busy" || (state.phase === "waiting" && state.tries < START_TRIES);
  return { state, busy, asking: installer.busy, install, anyway, dialog: installer.dialog };
}

function InstallProblem(props: { service: string; state: Installing }) {
  const { service, state } = props;
  if (state.phase === "unverified") return <Notice tone="warn">{t("installUnverified", { service })}</Notice>;
  if (state.phase === "failed")
    return <Notice tone="danger">{t("installFailed", { service, error: state.error })}</Notice>;
  return null;
}

function InstallAnyway(props: { gate?: Gate; onAsk: (gate: Gate) => void }) {
  const { gate } = props;
  if (!gate) return <a href="#/extensions">{t("openExtensions")}</a>;
  return (
    <Button variant="danger" onClick={() => props.onAsk(gate)}>
      {t("installAnyway")}
    </Button>
  );
}

function InstallService(props: { pick: SetupPick; onWait: () => void; onBack: () => void }) {
  const { state, busy, asking, install, anyway, dialog } = useServiceInstall(props.pick, props.onWait);
  const service = kindTitle(props.pick);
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
      <InstallProblem service={service} state={state} />
      {state.phase === "waiting" && (
        <p class="muted" role="status">
          {state.tries < START_TRIES ? t("installWaiting", { service }) : t("installSlow", { service })}
        </p>
      )}
      <div class="actions">
        {state.phase === "unverified" ? (
          <InstallAnyway gate={state.gate} onAsk={anyway} />
        ) : (
          <Button variant="primary" disabled={busy} onClick={install}>
            <Icon name="download" size={14} />
            {state.phase === "busy" ? t("installing") : t("installNow")}
          </Button>
        )}
        <Button variant="ghost" disabled={state.phase === "busy" || asking} onClick={props.onBack}>
          {t("back")}
        </Button>
      </div>
      {dialog}
    </section>
  );
}

function PrepareService(props: { pick: SetupPick; onWait: () => void }) {
  const { state, busy, install, anyway, dialog } = useServiceInstall(props.pick, props.onWait);
  const service = kindTitle(props.pick);
  useEffect(() => {
    void install();
  }, []);
  const slow = state.phase === "waiting" && !busy;
  return (
    <section class="install-service" data-part="install-service" aria-label={service}>
      <p class="muted" role="status">
        {busy && t("preparing", { service })}
        {slow && t("installSlow", { service })}
      </p>
      <InstallProblem service={service} state={state} />
      {state.phase === "unverified" && (
        <div class="actions">
          <InstallAnyway gate={state.gate} onAsk={anyway} />
        </div>
      )}
      {(slow || state.phase === "failed") && (
        <div class="actions">
          <Button onClick={install}>{tryAgainWord()}</Button>
        </div>
      )}
      {dialog}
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
  const joining: Account = {
    id: "",
    source: "login",
    state: "active",
    refreshable: false,
    extension,
    kind: kind === "subscription" ? "oauth" : "api_key",
  };
  const serving = servingKind([...all, joining]);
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
  if (a.disabled) return <p class="muted">{t("turnedOff")}</p>;
  if (isQuotaOnly(a)) return <p class="muted">{t("quotaOnlyAdded")}</p>;
  if (!providerPools(a.extension)) return null;
  const mine = props.accounts.filter((x) => x.extension === a.extension);
  const serving = servingKind(mine);
  if (keptAside(a, serving)) {
    const reason =
      a.kind === "oauth" && serving === "api_key"
        ? t("subAsideShort")
        : a.kind === "api_key" && serving === "oauth"
          ? t("keyAsideShort")
          : t("keptAsideAdded");
    return (
      <p class="muted" data-part="account-pool-line">
        {reason} <a href="#/routing">{pageTitle("routing")}</a>
      </p>
    );
  }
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
  const accounts = useLoad("accounts", api.accounts);
  useQuotaMembership(accounts.phase === "ready" ? accounts.data?.accounts : undefined);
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
    if (ready && !props.embedded) field.current?.focus();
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
          {!plan && !props.embedded && (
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
      {!props.embedded && (
        <>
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
            <a
              class="btn"
              data-part="button"
              data-variant="primary"
              href={`#/accounts/${encodeURIComponent(props.id)}`}
            >
              {t("openAccount")}
            </a>
            <Button onClick={props.onAnother}>
              <Icon name="plus" size={14} />
              {t("another")}
            </Button>
          </div>
        </>
      )}
    </section>
  );
}

function SharingPreview({ state }: { state: ReturnType<typeof useDevices> }) {
  const privacy = usePrivacy();
  if (state.phase === "loading") return null;
  if (state.phase === "failed" || !state.data)
    return (
      <p role="status">
        {t("sharingFailed")}{" "}
        <button type="button" class="link" disabled={state.loading} onClick={state.reload}>
          {tryAgainWord()}
        </button>
      </p>
    );
  const {
    link,
    devices: { devices },
  } = state.data;
  if (link.state === "linked" || !devices.length) return null;
  if (state.loading) return <p role="status">{t("checkingSharing")}</p>;
  const recipients = devices.filter((d) => selectsAccount(d, undefined));
  const count = recipients.length;
  const showNames = !privacy.on && count > 0;
  const summary = !count
    ? t("noneReceive")
    : devices.length === 1
      ? t("oneReceives")
      : t("receiveNew", { count, total: devices.length });
  return (
    <div class="sharing-preview" data-part="sharing-preview" role="status">
      <Icon name="devices" size={18} />
      <div>
        <strong>{summary}</strong>
        {showNames && <div>{recipients.map((d) => d.name).join(", ")}</div>}
        {count > 0 && <div class="muted">{t("allIncludes")}</div>}
      </div>
      <a href={devicesHash({ view: "list" })}>{t("manageSharing")}</a>
    </div>
  );
}

export function AddAccountPage(
  props: { onSuccess?: (accountId: string) => void; embedded?: boolean; providers?: ProviderChoice[] } = {},
) {
  const { api } = useKit();
  const sharing = useDevices();
  const privacy = usePrivacy();
  const [onlyHere, setOnlyHere] = useState(false);
  const [importing, setImporting] = useState(false);
  const [proceed, setProceed] = useState(false);
  const waiting = sharing.phase === "loading" && !proceed;
  const methods = useLoad("loginMethods", api.loginMethods);
  const packages = useLoad("packages", api.packages);
  const readers = quotaReaders(packages.data?.packages ?? []);
  const setup = useLoad("setup", api.setup);
  const accounts = useLoad("accounts", api.accounts);
  const [quotaOnly, setQuotaOnly] = useState(false);
  const proxy = useLoginProxy();
  const [installing, setInstalling] = useState<SetupPick>();
  const [provider, setProvider] = useState<string | undefined>(() =>
    props.embedded ? undefined : providerFromHash(),
  );
  const [selected, setSelected] = useState<string>();
  const [added, setAdded] = useState<{ id: string; group: MethodGroup; updated?: boolean }>();
  const [attempt, setAttempt] = useState(0);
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
    if (!importing) setOnlyHere(false);
    proxy.clear();
    reset();
  };
  const groups = (data: { extensions: LoginMethodsExtension[] }) =>
    groupMethods(data.extensions ?? [], props.providers);
  const missingOf = (data: { extensions: LoginMethodsExtension[] }): SetupPick[] => {
    const have = new Set(groups(data).map((g) => g.extension));
    if (props.embedded)
      return (props.providers ?? []).flatMap(({ pick }) => (pick && !have.has(pick.id) ? [pick] : []));
    if (!setup.data) return [];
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
  const link = sharing.phase === "ready" ? sharing.data?.link : undefined;
  const linked = link?.state === "linked";
  const home = linked && !privacy.on && homeName(link.home);
  const placement = !waiting && (onlyHere || link?.state !== "none") && (
    <AccountChoice kind="placement" checked={onlyHere} disabled={importing} onChange={setOnlyHere}>
      {linked && (
        <>
          <strong>
            {t("home")} ·{" "}
            {home && (
              <>
                <bdi>{home}</bdi> ·{" "}
              </>
            )}
            {t(link.connection ?? "unknown")}
          </strong>
          <br />
        </>
      )}
      {linked ? t(onlyHere ? "staysHere" : "sendHome") : t(onlyHere ? "noMove" : "ifLinked")}
    </AccountChoice>
  );
  const others = accounts.data?.accounts ?? [];
  const have = (extension: string) => others.filter((a) => a.extension === extension).length;
  return (
    <>
      {!props.embedded && <PageHead title={pageTitle("addAccount")} />}
      <div class="add-account stack" ref={root}>
        {!added && sharing.phase === "loading" && (
          <p role="status">
            {t("checkingSharing")}{" "}
            {waiting && methods.phase === "ready" && (
              <button type="button" class="link" onClick={() => setProceed(true)}>
                {t("proceed")}
              </button>
            )}
          </p>
        )}
        {!added && <SharingPreview state={sharing} />}
        {!added && !chosen && placement}
        {added !== undefined ? (
          <Added
            id={added.id}
            group={added.group}
            updated={added.updated}
            embedded={props.embedded}
            onAnother={another}
          />
        ) : waiting ? null : (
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
              if (props.embedded && missing[0]) {
                return <PrepareService pick={missing[0]} onWait={methods.reload} />;
              }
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
                    <ul class="provider-tiles" data-part="provider-tiles" aria-label={t("providers")}>
                      {[...tiles, ...more].map((group) => (
                        <ProviderTile
                          key={group.extension}
                          group={group}
                          count={have(group.extension)}
                          onPick={pick(group)}
                        />
                      ))}
                    </ul>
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
                          </div>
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
                                data-alone={lone?.id === row.id ? "" : undefined}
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
                                    onlyHere={onlyHere}
                                    beforeSubmit={placement}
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
                            chosen === undefined && !quotaOnly && !readers.has(group.extension)
                              ? poolHint(pay, group.extension, title, others)
                              : undefined;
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
                            <AccountChoice
                              kind="quota"
                              folded={lone?.extension === group.extension}
                              checked={quotaOnly}
                              onChange={setQuotaOnly}
                            >
                              {t("onlyQuotaHelp")}
                            </AccountChoice>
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
        {!props.embedded && !waiting && (
          <div hidden={chosen !== undefined || added !== undefined}>
            <AuthImport onlyHere={placement ? onlyHere : undefined} onBusy={setImporting} />
          </div>
        )}
      </div>
    </>
  );
}
