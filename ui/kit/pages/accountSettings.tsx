import { useEffect, useId, useRef, useState } from "preact/hooks";
import { type Account, type AccountChange, problem } from "../api";
import { accountIdentities, usePrivacy } from "../privacy";
import { guardLeave } from "../shell";
import { strings } from "../strings";
import { Button, Choices, Facts, Notice, Switch, useKit, useLoad } from "../ui";
import {
  accountChange,
  addressMoved,
  asksForKeyAgain,
  codexWebSocketsOn,
  type Decisions,
  displayedInteger,
  draftChanged,
  draftOf,
  exactNumbers,
  type InvalidField,
  type ModelDraft,
  modelRow,
  type ReviewField,
  reviewDraft,
  type ServedName,
  type SettingsDraft,
  sameEditableAccount,
  servedNames,
  settingsObject,
} from "./accountSettings.helpers";
import { ConfigDialog } from "./configDialog";
import { HiddenModels } from "./hiddenModels";
import { HIDE_ALL } from "./models.helpers";

const t = strings("accountSettings", {
  heading: "Account settings",
  edit: "Edit settings",
  editTitle: "Edit {name}",
  prefix: "Prefix (prefix)",
  proxyUrl: "Proxy URL (proxy_url)",
  proxyUrlPlaceholder: "socks5://username:password@proxy_ip:port/",
  proxyUrlHint:
    "Leave empty to use the global proxy, or enter direct or none. Redacted credentials stay unchanged unless you enter a new URL.",
  approximate:
    "Values marked ≈ are too large to display exactly. Leave them unchanged to keep the exact saved numbers.",
  priority: "Priority (priority)",
  priorityPlaceholder: "e.g. 10 or -1",
  priorityHint: "Integers only. Larger value means higher priority.",
  weight: "Scheduling weight (weight)",
  weightHint:
    "Defaults to 1. Takes effect only with the Split by weight strategy (weighted); 0 or less excludes this credential.",
  disableCooling: "Disable exponential cooldown (disable_cooling)",
  disableCoolingHint:
    "Skip failure cooldown and exponential backoff only for this credential; other credentials are unaffected.",
  spendPaidUsage: "Use paid extra usage when the plan runs out (spend_paid_usage)",
  paidOnElsewhere: "Paid usage was turned on elsewhere. Close and reopen settings to change it.",
  paidOffElsewhere: "Paid usage was turned off elsewhere. Close and reopen settings to change it.",
  spendPaidUsageHint:
    "Off by default: when this account's plan limits are used up, pluxy leaves it out until they reset instead of using the paid usage it has at the provider (Claude's Extra Usage, Codex credits, xAI's pay-as-you-go or prepaid balance). On: pluxy keeps using the account, and the provider bills for it.",
  websockets: "WebSockets (websockets)",
  websocketsHint:
    "Send turns over the Responses API WebSocket. On by default for OpenAI's own hosts, off for any other base URL; turns go over HTTP when the upstream refuses the upgrade.",
  retry: "Extra rounds when every account fails (request_retry)",
  inherit: "Inherit",
  custom: "Custom",
  retryCount: "Retry count",
  retryHint:
    "Rounds after the first that try every eligible account again. Inherit uses the setting in Order & fallbacks; Custom 0 means none for this account.",
  maxConcurrency: "Max concurrency (max_concurrency)",
  maxConcurrencyHint: "Requests the account runs at once. Empty means no limit.",
  noLimit: "No limit",
  models: "Models (models)",
  modelsHint: "The models the account serves, by upstream name. None: every model its extension lists.",
  modelName: "Model name",
  modelAlias: "Alias (optional)",
  modelDisplay: "Display name (optional)",
  addModel: "Add model",
  removeModel: "Remove model",
  inReplies: "Show this name in replies",
  inRepliesHint:
    "Show this name in replies: replies tell your tool the model is this name, not the name the AI service gives. Turn it on for a tool that checks which model answered.",
  poolHint:
    "To make a pool, give two or more models the same alias. pluxy takes turns between them, and moves to the next when one fails before answering.",
  toolsAsk: "Names your tools ask for",
  pool: { one: "Pool of {count} model", other: "Pool of {count} models" },
  poolWord: "pool",
  poolDoes: "pluxy takes turns between them, and moves to the next when one fails before answering.",
  uses: "uses {model}",
  addToPool: "Add a model to the pool",
  addToPoolLabel: "Add a model to the {name} pool",
  makePool: "Make a pool",
  makePoolLabel: "Make {name} a pool",
  shownInReplies: "shown in replies",
  displayNamed: "display name {names}",
  everyModel: "* (every model)",
  excluded: "Excluded models (excluded_models)",
  headers: "Custom headers (headers)",
  headersPlaceholder: '{\n  "Header-Name": "value"\n}',
  headersHint:
    "JSON object of HTTP headers. Secrets show as redacted placeholders; type a new value to replace them, or leave empty to clear.",
  aliases: "Account model aliases",
  aliasHint:
    "A request for the Alias goes to the Model name. Model name is a model this account serves, as its provider names it; Alias is the name a tool asks for.",
  aliasName: "Alias",
  aliasDisplay: "Display name",
  aliasFork: "Keep the original model in listings",
  addAlias: "Add alias",
  removeAlias: "Remove alias",
  settings: "Settings (settings)",
  settingsHint:
    "Extension settings as JSON. Secrets show as redacted placeholders; type a new value to replace them.",
  on: "On",
  off: "Off",
  cancel: "Cancel",
  close: "Close",
  save: "Save",
  discardTitle: "Discard unsaved changes?",
  discardMessage: "You have unsaved edits in this form. Closing will discard them.",
  discard: "Discard changes",
  keepEditing: "Keep editing",
  changed: "This account changed elsewhere. Nothing was saved.",
  readFailed: "Couldn’t load the latest settings. Your draft is intact. Select Save again to retry loading.",
  replaced:
    "This account or its sign-in changed. Copy any edits you need. Close and reopen settings to start a new draft.",
  updated: "Your draft will use the latest {fields}.",
  choose: "Choose which values to keep, then review the draft before saving.",
  keep: "Keep mine",
  useSaved: "Use saved",
  showSaved: "Show saved value",
  empty: "Empty",
  review: "Review draft",
  back: "Back to draft",
  paidOn: "Paid usage is on. To turn it off, change it again in the draft.",
  paidOff: "Paid usage is off. To allow it, turn it on again in the draft.",
  keyReset: "If you change the address, enter the key again.",
  invalid_conflict:
    "This account or a setting you edited changed elsewhere. Nothing was saved. Close and reopen settings to review the changes.",
  invalid_priority: "Priority must be an integer.",
  invalid_weight: "Weight must be an integer.",
  invalid_maxConcurrency: "Max concurrency must be a non-negative integer.",
  invalid_retryCount: "Enter 0 or a positive whole number, or select Inherit.",
  invalid_models: "Enter a model name for each model with an alias.",
  invalid_modelsRepeated: "{model} is listed twice under {name}. Remove one of them.",
  invalid_aliases: "Enter a non-empty model name and alias for each new or edited row.",
  invalid_headersJson: "Custom headers must be valid JSON.",
  invalid_headersObject: "Custom headers must be a JSON object.",
  invalid_headersValue: "Each custom header value must be a string.",
  apiKey: "API key, again (api_key)",
  apiKeyHint:
    "The address changed, so the key saved for this account does not go to the new address. Enter the key again to send it there.",
  addressMovedHint:
    "The address changed, so this account's saved sign-in or key does not go with it. If pluxy refuses the change, remove the account and add it again at the new address, or write the key out in the config file.",
  invalid_apiKey:
    "Enter the account's API key again: the address changed, and the saved key does not go with it.",
  invalid_settings: "Settings must be a JSON object.",
  invalid_settingsNumber:
    "These settings contain a number the browser cannot edit accurately. Change them through the management API.",
});

function described(
  text: string,
  notes: { pool?: boolean; displayNames?: string[]; inReplies?: boolean },
): string {
  const named = (notes.displayNames ?? []).filter((n) => n.trim() !== "");
  const extra = [
    notes.pool ? t("poolWord") : "",
    named.length > 0 ? t("displayNamed", { names: named.map((n) => `“${n}”`).join(", ") }) : "",
    notes.inReplies ? t("shownInReplies") : "",
  ].filter(Boolean);
  return extra.length > 0 ? `${text} (${extra.join(", ")})` : text;
}

const aliasText = (rows: Account["model_alias"]) =>
  rows?.length
    ? rows
        .map((r) =>
          described(r.alias ? `${r.name} → ${r.alias}` : r.name, {
            displayNames: r.display_name ? [r.display_name] : [],
            inReplies: r.force_mapping,
          }),
        )
        .join(", ")
    : undefined;

function servedText(s: ServedName): string {
  const pool = s.members.length > 1;
  const [only = s.name] = s.members;
  const text = pool
    ? `${s.members.join(" + ")} → ${s.name}`
    : only === s.name
      ? s.name
      : `${only} → ${s.name}`;
  return described(text, { pool, displayNames: s.displayNames, inReplies: s.inReplies });
}

const modelText = (entries: Account["models"]) =>
  entries?.length ? servedNames(entries.map(modelRow)).map(servedText).join(", ") : undefined;

const excludedText = (patterns: Account["excluded_models"]) =>
  patterns?.length
    ? patterns.map((x) => (x.trim() === HIDE_ALL ? t("everyModel") : x)).join(", ")
    : undefined;

function offersPaidUsage(a: Account): boolean {
  return (
    a.spend_paid_usage !== undefined ||
    a.health?.action === "allow_paid_usage" ||
    !!a.quota?.quota?.limits?.some((limit) => limit.paid) ||
    (a.kind === "oauth" && ["pluxy/claude", "pluxy/codex", "pluxy/xai"].includes(a.extension ?? ""))
  );
}

export function AccountSettings(props: { account: Account }) {
  const a = props.account;
  const p = usePrivacy();
  const ids = accountIdentities(a);
  const flag = (v?: boolean) => (v === undefined ? undefined : v ? t("on") : t("off"));
  return (
    <section class="stack" data-part="account-settings" aria-label={t("heading")}>
      <h3>{t("heading")}</h3>
      <Facts
        rows={[
          [t("prefix"), p.text(a.prefix, ids)],
          [t("proxyUrl"), a.proxy_url && <span class="mono">{p.text(a.proxy_url, ids)}</span>],
          [
            t("headers"),
            a.headers && Object.keys(a.headers).length > 0 && (
              <pre class="mono account-settings-json">
                {p.text(
                  Object.entries(a.headers)
                    .map(([name, value]) => `${name}: ${value}`)
                    .join("\n"),
                  ids,
                )}
              </pre>
            ),
          ],
          [t("priority"), displayedInteger(a.priority ?? 0)],
          [t("weight"), a.weight === undefined ? undefined : displayedInteger(a.weight)],
          [t("disableCooling"), flag(a.disable_cooling)],
          [t("spendPaidUsage"), offersPaidUsage(a) ? flag(a.spend_paid_usage ?? false) : undefined],
          [t("retry"), a.request_retry === undefined ? t("inherit") : displayedInteger(a.request_retry)],
          [t("maxConcurrency"), a.max_concurrency ? displayedInteger(a.max_concurrency) : t("noLimit")],
          [t("models"), p.text(modelText(a.models), ids)],
          [t("excluded"), p.text(excludedText(a.excluded_models), ids)],
          [t("aliases"), p.text(aliasText(a.model_alias), ids)],
          [
            t("settings"),
            a.settings && (
              <pre class="mono account-settings-json">{p.text(JSON.stringify(a.settings, null, 2), ids)}</pre>
            ),
          ],
        ]}
      />
    </section>
  );
}

function useLeaveGuard(dirty: { current: boolean }, ask: (go: () => void) => void) {
  const state = useRef({ dirty, ask });
  state.current = { dirty, ask };
  useEffect(() => {
    const beforeUnload = (e: BeforeUnloadEvent) => {
      if (!state.current.dirty.current) return;
      e.preventDefault();
      e.returnValue = "";
    };
    window.addEventListener("beforeunload", beforeUnload);
    const unguard = guardLeave((go) => {
      if (!state.current.dirty.current) return false;
      state.current.ask(go);
      return true;
    });
    return () => {
      window.removeEventListener("beforeunload", beforeUnload);
      unguard();
    };
  }, []);
}

export function AccountEdit(props: {
  account: Account;
  name: string;
  onChanged: () => void;
  disabled?: boolean;
}) {
  const [alias, setAlias] = useState(aliasInAddress);
  const readOnly = !!props.account.edit_in_file || !!props.account.moving;
  const [open, setOpen] = useState(alias !== undefined && !readOnly);
  const close = () => {
    setOpen(false);
    if (alias !== undefined) {
      forgetAlias();
      setAlias(undefined);
    }
  };
  return (
    <>
      <Button disabled={props.disabled || readOnly} onClick={() => setOpen(true)}>
        {t("edit")}
      </Button>
      {open && (
        <EditForm
          account={props.account}
          name={props.name}
          startAlias={alias}
          close={close}
          saved={() => {
            close();
            props.onChanged();
          }}
        />
      )}
    </>
  );
}

function aliasInAddress(): string | undefined {
  const at = location.hash.indexOf("?");
  const alias = at < 0 ? null : new URLSearchParams(location.hash.slice(at + 1)).get("alias");
  return alias || undefined;
}

function forgetAlias() {
  const at = location.hash.indexOf("?");
  if (at < 0) return;
  const query = new URLSearchParams(location.hash.slice(at + 1));
  query.delete("alias");
  const rest = query.toString();
  history.replaceState(null, "", `${location.hash.slice(0, at)}${rest ? `?${rest}` : ""}`);
}

function ReviewChanges(props: {
  latest: Account;
  change: AccountChange;
  opened: Account;
  draft: SettingsDraft;
  accept: (next: SettingsDraft) => void;
  back: () => void;
}) {
  const { latest, change } = props;
  const privacy = usePrivacy();
  const [decisions, setDecisions] = useState<Decisions>({});
  const { next, both, changed } = reviewDraft(props.opened, latest, props.draft, change, decisions);
  const saved = draftOf(latest);
  const heading = useRef<HTMLDivElement>(null);
  useEffect(() => heading.current?.focus(), []);
  const value = (key: ReviewField, d: SettingsDraft) => {
    switch (key) {
      case "priority":
      case "weight":
      case "maxConcurrency":
        return d[key] || "—";
      case "retry":
        return d.retry === "custom" ? d.retryCount : t("inherit");
      case "disableCooling":
        return t(d.disableCooling ? "on" : "off");
    }
  };
  return (
    <div class="stack" data-part="account-review">
      <div ref={heading} tabIndex={-1}>
        <Notice tone="warn">{t("changed")}</Notice>
      </div>
      {changed.length > 0 && <span>{t("updated", { fields: changed.map((key) => t(key)).join(", ") })}</span>}
      {both.length > 0 && <span>{t("choose")}</span>}
      {both.map((key) => {
        const entry = saved[key];
        const inexact = key === "settings" && latest.settings_inexact;
        return (
          <div key={key}>
            <Choices
              label={t(key)}
              value={decisions[key]}
              choices={[
                { value: "saved", label: t("useSaved"), note: value(key, saved) },
                ...(inexact
                  ? []
                  : [{ value: "mine" as const, label: t("keep"), note: value(key, props.draft) }]),
              ]}
              onChange={(v) => setDecisions({ ...decisions, [key]: v })}
            />
            {inexact ? (
              <small>{t("invalid_settingsNumber")}</small>
            ) : (
              !privacy.on &&
              !value(key, saved) && (
                <details>
                  <summary>{t("showSaved")}</summary>
                  <pre class="mono account-settings-json">
                    {typeof entry === "string" ? entry || t("empty") : JSON.stringify(entry, null, 2)}
                  </pre>
                </details>
              )
            )}
          </div>
        );
      })}
      {(change.spend_paid_usage !== undefined ||
        !!latest.spend_paid_usage !== !!props.opened.spend_paid_usage) && (
        <span>{t(latest.spend_paid_usage ? "paidOn" : "paidOff")}</span>
      )}
      {change.api_key && <span>{t("keyReset")}</span>}
      <div class="actions">
        <Button onClick={props.back}>{t("back")}</Button>
        <Button
          variant="primary"
          disabled={both.some((key) => !decisions[key])}
          onClick={() => props.accept(next)}
        >
          {t("review")}
        </Button>
      </div>
    </div>
  );
}

function EditForm(props: {
  account: Account;
  name: string;
  startAlias?: string;
  close: () => void;
  saved: () => void;
}) {
  const { api, unauthorized } = useKit();
  const p = usePrivacy();
  const [a, setAccount] = useState(props.account);
  const [read, setRead] = useState({ latest: props.account, poll: props.account });
  const latest = props.account === read.poll ? read.latest : props.account;
  const paidChanged = !!a.spend_paid_usage !== !!latest.spend_paid_usage;
  const [pending, setReview] = useState<AccountChange>();
  const replaced = !sameEditableAccount(a, latest) || !sameEditableAccount(a, read.latest);
  const review = !replaced && pending;
  const [draft, setDraft] = useState<SettingsDraft>(() => {
    const d = draftOf(a);
    const start = props.startAlias;
    if (start && !d.aliases.some((r) => r.alias === start)) {
      d.aliases.push({ name: "", alias: start, display_name: "", fork: false, force_mapping: false });
    }
    return d;
  });
  const ids = accountIdentities(a);
  const [invalid, setInvalid] = useState<{ field: InvalidField; about?: Record<string, string> }>();
  const accountModels = useLoad("accountModels", () =>
    a.disabled ? Promise.resolve({ status: 200, body: { models: [] } }) : api.accountModels(a.id),
  );
  const [focusModel, setFocusModel] = useState<number>();
  const modelInputs = useRef<(HTMLInputElement | null)[]>([]);
  useEffect(() => {
    if (focusModel === undefined) return;
    modelInputs.current[focusModel]?.focus();
    setFocusModel(undefined);
  }, [focusModel]);
  const namesListId = useId();
  const [leave, setLeave] = useState<{ go: () => void }>();
  const [busy, setBusy] = useState(false);
  const [retryRead, setRetryRead] = useState(false);
  const [error, setError] = useState<string>();
  const actions = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (retryRead || replaced || leave) actions.current?.scrollIntoView?.({ block: "nearest" });
  }, [retryRead, replaced, leave]);
  const dirty = draftChanged(a, draft);
  const guard = useRef(false);
  guard.current = dirty;
  const ask = (go: () => void) => (dirty ? setLeave({ go }) : go());
  useLeaveGuard(guard, (go) => setLeave({ go }));
  const set = <K extends keyof SettingsDraft>(key: K, value: SettingsDraft[K]) => {
    setInvalid(undefined);
    setDraft((d) => ({ ...d, [key]: value }));
  };
  const submit = async () => {
    if (busy || review || leave || replaced) return;
    setInvalid(undefined);
    setError(undefined);
    const stale = a.settings_revision !== latest.settings_revision;
    const r = accountChange(a, draft, stale ? a : latest);
    if (r.invalid) return setInvalid({ field: r.invalid, about: r.about });
    if (Object.keys(r.change).length === 0) return props.close();
    const compare = (current: Account) => {
      setRetryRead(false);
      setRead({ latest: current, poll: props.account });
      if (!current.settings_revision || !sameEditableAccount(a, current))
        return setInvalid({ field: "conflict" });
      setReview(r.change);
    };
    if (stale) return compare(latest);
    const reload = async (why?: string) => {
      const fresh = await api.account(a.id);
      if (fresh.status === 401) return unauthorized();
      const current = fresh.body?.account;
      if (!current || problem(fresh)) {
        setRetryRead(true);
        return setError(t("readFailed"));
      }
      if (why && current.settings_revision === a.settings_revision) return setError(why);
      compare(current);
    };
    setBusy(true);
    try {
      if (retryRead) return await reload();
      const result = await api.setAccount(a.id, r.change);
      if (result.status === 401) return unauthorized();
      const why = problem(result);
      if (!why) return props.saved();
      if (
        result.status === 409 &&
        a.settings_revision &&
        (result.error?.code === "settings_changed" || result.error?.code === "conflict")
      ) {
        return await reload(result.error.code === "conflict" ? why : undefined);
      }
      setError(why);
    } finally {
      setBusy(false);
    }
  };
  const startRow = props.startAlias
    ? draft.aliases.findIndex((r) => r.alias === props.startAlias && !r.name)
    : -1;
  const settings = settingsObject(draft.settings);
  const moved = addressMoved(a, draft);
  const rows = <R,>(list: R[], next: (l: R[]) => void) => ({
    edit: (i: number, row: Partial<R>) => next(list.map((r, j) => (j === i ? { ...r, ...row } : r))),
    remove: (i: number) => next(list.filter((_, j) => j !== i)),
  });
  const models = rows(draft.models, (l) => set("models", l));
  const aliases = rows(draft.aliases, (l) => set("aliases", l));
  const served = servedNames(draft.models);
  const known = draft.models.some((m) => m.name.trim())
    ? served.map((n) => n.name)
    : accountModels.data
      ? accountModels.data.models.map((m) => m.id)
      : accountModels.phase === "failed"
        ? []
        : undefined;
  const addModel = (row: Partial<ModelDraft>) => {
    setFocusModel(draft.models.length);
    set("models", [...draft.models, { name: "", alias: "", display_name: "", force_mapping: false, ...row }]);
  };
  return (
    <ConfigDialog title={t("editTitle", { name: props.name })} close={() => !busy && ask(props.close)}>
      <form
        class="stack account-edit"
        data-part="account-edit"
        onSubmit={(e) => {
          e.preventDefault();
          submit();
        }}
      >
        {review && (
          <div hidden={!!leave}>
            <ReviewChanges
              latest={read.latest}
              change={review}
              opened={a}
              draft={draft}
              back={() => setReview(undefined)}
              accept={(next) => {
                setAccount(read.latest);
                setDraft(next);
                setReview(undefined);
              }}
            />
          </div>
        )}
        <fieldset class="stack" hidden={!!review} disabled={busy || !!leave || !!review}>
          {[a.priority, a.weight, a.request_retry, a.max_concurrency].some(
            (n) => n !== undefined && !Number.isSafeInteger(n),
          ) && <Notice tone="warn">{t("approximate")}</Notice>}
          <label class="field" data-part="field">
            <span class="label">{t("prefix")}</span>
            <input
              data-slot="input"
              type="text"
              value={draft.prefix}
              onInput={(e) => set("prefix", e.currentTarget.value)}
            />
          </label>
          <label class="field" data-part="field">
            <span class="label">{t("proxyUrl")}</span>
            <input
              data-slot="input"
              type="text"
              spellcheck={false}
              autocomplete="off"
              placeholder={t("proxyUrlPlaceholder")}
              value={draft.proxyUrl}
              onInput={(e) => set("proxyUrl", e.currentTarget.value)}
            />
            <small class="hint">{t("proxyUrlHint")}</small>
          </label>
          <label class="field" data-part="field">
            <span class="label">{t("priority")}</span>
            <input
              data-slot="input"
              type="text"
              inputMode="numeric"
              placeholder={t("priorityPlaceholder")}
              value={draft.priority}
              onInput={(e) => set("priority", e.currentTarget.value)}
            />
            <small class="hint">{t("priorityHint")}</small>
          </label>
          <label class="field" data-part="field">
            <span class="label">{t("weight")}</span>
            <input
              data-slot="input"
              type="text"
              inputMode="numeric"
              value={draft.weight}
              onInput={(e) => set("weight", e.currentTarget.value)}
            />
            <small class="hint">{t("weightHint")}</small>
          </label>
          <Switch
            label={t("disableCooling")}
            hint={t("disableCoolingHint")}
            checked={draft.disableCooling}
            onChange={(v) => set("disableCooling", v)}
          />
          {paidChanged ? (
            <Notice tone="warn">{t(latest.spend_paid_usage ? "paidOnElsewhere" : "paidOffElsewhere")}</Notice>
          ) : (
            offersPaidUsage(a) && (
              <Switch
                label={t("spendPaidUsage")}
                hint={t("spendPaidUsageHint")}
                checked={draft.spendPaidUsage}
                onChange={(v) => set("spendPaidUsage", v)}
              />
            )
          )}
          {a.extension === "pluxy/codex" && (
            <Switch
              label={t("websockets")}
              hint={t("websocketsHint")}
              checked={settings !== undefined && codexWebSocketsOn(settings)}
              onChange={(v) => {
                if (settings === undefined) return setInvalid({ field: "settings" });
                if (a.settings_inexact || !exactNumbers(draft.settings))
                  return setInvalid({ field: "settingsNumber" });
                set("settings", JSON.stringify({ ...settings, websockets: v }, null, 2));
              }}
            />
          )}
          <Choices
            label={t("retry")}
            value={draft.retry}
            choices={[
              { value: "inherit", label: t("inherit") },
              { value: "custom", label: t("custom") },
            ]}
            onChange={(v) => set("retry", v)}
          />
          {draft.retry === "custom" && (
            <label class="field" data-part="field">
              <span class="label">{t("retryCount")}</span>
              <input
                data-slot="input"
                type="text"
                inputMode="numeric"
                value={draft.retryCount}
                onInput={(e) => set("retryCount", e.currentTarget.value)}
              />
            </label>
          )}
          <small class="hint">{t("retryHint")}</small>
          <label class="field" data-part="field">
            <span class="label">{t("maxConcurrency")}</span>
            <input
              data-slot="input"
              type="text"
              inputMode="numeric"
              value={draft.maxConcurrency}
              onInput={(e) => set("maxConcurrency", e.currentTarget.value)}
            />
            <small class="hint">{t("maxConcurrencyHint")}</small>
          </label>
          <fieldset class="field account-edit-rows" data-part="field">
            <legend class="label">{t("models")}</legend>
            <small class="hint">{t("modelsHint")}</small>
            <datalist id={namesListId}>
              {served.map((n) => (
                <option key={n.name} value={n.name} />
              ))}
            </datalist>
            {draft.models.length > 0 && (
              <div class="account-edit-row account-edit-head" aria-hidden="true">
                <span>{t("modelName")}</span>
                <span>{t("modelAlias")}</span>
              </div>
            )}
            {draft.models.map((m, i) => (
              <div class="account-edit-model" data-part="account-edit-row" key={i}>
                <div class="account-edit-row">
                  <input
                    data-slot="input"
                    type="text"
                    aria-label={t("modelName")}
                    placeholder={t("modelName")}
                    spellcheck={false}
                    value={m.name}
                    ref={(el) => {
                      modelInputs.current[i] = el;
                    }}
                    onInput={(e) => models.edit(i, { name: e.currentTarget.value })}
                  />
                  <input
                    data-slot="input"
                    type="text"
                    aria-label={t("modelAlias")}
                    placeholder={t("modelAlias")}
                    spellcheck={false}
                    list={namesListId}
                    value={m.alias}
                    onInput={(e) => models.edit(i, { alias: e.currentTarget.value })}
                  />
                  <Button label={t("removeModel")} onClick={() => models.remove(i)}>
                    ✕
                  </Button>
                </div>
                <div class="account-edit-more">
                  <input
                    data-slot="input"
                    type="text"
                    aria-label={t("modelDisplay")}
                    placeholder={t("modelDisplay")}
                    value={m.display_name}
                    onInput={(e) => models.edit(i, { display_name: e.currentTarget.value })}
                  />
                  <label class="check">
                    <input
                      type="checkbox"
                      checked={m.force_mapping}
                      onChange={(e) => models.edit(i, { force_mapping: e.currentTarget.checked })}
                    />
                    <span>{t("inReplies")}</span>
                  </label>
                </div>
              </div>
            ))}
            <div class="actions">
              <Button onClick={() => addModel({})}>{t("addModel")}</Button>
            </div>
            {served.some((n) => n.members.length > 1 || n.members[0] !== n.name) && (
              <section class="account-served" data-part="model-pools" aria-label={t("toolsAsk")}>
                <span class="label">{t("toolsAsk")}</span>
                <ul>
                  {served
                    .filter((n) => n.members.length > 1 || n.members[0] !== n.name)
                    .map((n) => (
                      <li
                        key={n.name}
                        class="account-served-name"
                        data-pool={n.members.length > 1 ? "" : undefined}
                      >
                        <div class="account-served-head">
                          <span class="mono account-served-client">{p.text(n.name, ids)}</span>
                          {n.members.length > 1 ? (
                            <span class="account-served-tag">{t("pool", { count: n.members.length })}</span>
                          ) : (
                            <span class="account-served-uses">
                              {t("uses", { model: p.text(n.members[0] ?? "", ids) })}
                            </span>
                          )}
                          {n.inReplies && <span class="account-served-uses">{t("shownInReplies")}</span>}
                        </div>
                        {n.members.length > 1 && (
                          <>
                            <ol class="mono account-served-members">
                              {n.members.map((member) => (
                                <li key={member}>{p.text(member, ids)}</li>
                              ))}
                            </ol>
                            <small class="hint">{t("poolDoes")}</small>
                          </>
                        )}
                        <div>
                          <Button
                            label={t(n.members.length > 1 ? "addToPoolLabel" : "makePoolLabel", {
                              name: n.name,
                            })}
                            onClick={() => addModel({ alias: n.name })}
                          >
                            {n.members.length > 1 ? t("addToPool") : t("makePool")}
                          </Button>
                        </div>
                      </li>
                    ))}
                </ul>
              </section>
            )}
            <small class="hint">{t("poolHint")}</small>
            <small class="hint">{t("inRepliesHint")}</small>
          </fieldset>
          <fieldset class="field account-edit-rows" data-part="field">
            <legend class="label">{t("excluded")}</legend>
            <HiddenModels
              patterns={draft.excluded}
              onChange={(next) => set("excluded", next)}
              known={known}
            />
          </fieldset>
          <label class="field" data-part="field">
            <span class="label">{t("headers")}</span>
            <textarea
              class="mono"
              rows={4}
              spellcheck={false}
              autocomplete="off"
              placeholder={t("headersPlaceholder")}
              value={draft.headers}
              onInput={(e) => set("headers", e.currentTarget.value)}
            />
            <small class="hint">{t("headersHint")}</small>
          </label>
          <fieldset class="field account-edit-rows" data-part="field">
            <legend class="label">{t("aliases")}</legend>
            <small class="hint">{t("aliasHint")}</small>
            {draft.aliases.map((r, i) => (
              <div class="account-edit-model" data-part="account-edit-row" key={i}>
                <div class="account-edit-row account-edit-alias">
                  <input
                    data-slot="input"
                    type="text"
                    aria-label={t("modelName")}
                    placeholder={t("modelName")}
                    value={r.name}
                    // biome-ignore lint/a11y/noAutofocus: the person followed a link that asks for this one box
                    autoFocus={i === startRow}
                    onInput={(e) => aliases.edit(i, { name: e.currentTarget.value })}
                  />
                  <input
                    data-slot="input"
                    type="text"
                    aria-label={t("aliasName")}
                    placeholder={t("aliasName")}
                    value={r.alias}
                    onInput={(e) => aliases.edit(i, { alias: e.currentTarget.value })}
                  />
                  <input
                    data-slot="input"
                    type="text"
                    aria-label={t("aliasDisplay")}
                    placeholder={t("aliasDisplay")}
                    value={r.display_name}
                    onInput={(e) => aliases.edit(i, { display_name: e.currentTarget.value })}
                  />
                  <Button label={t("removeAlias")} onClick={() => aliases.remove(i)}>
                    ✕
                  </Button>
                </div>
                <div class="account-edit-more">
                  <label class="check">
                    <input
                      type="checkbox"
                      checked={r.fork}
                      onChange={(e) => aliases.edit(i, { fork: e.currentTarget.checked })}
                    />
                    <span>{t("aliasFork")}</span>
                  </label>
                  <label class="check">
                    <input
                      type="checkbox"
                      checked={r.force_mapping}
                      onChange={(e) => aliases.edit(i, { force_mapping: e.currentTarget.checked })}
                    />
                    <span>{t("inReplies")}</span>
                  </label>
                </div>
              </div>
            ))}
            <div class="actions">
              <Button
                onClick={() =>
                  set("aliases", [
                    ...draft.aliases,
                    { name: "", alias: "", display_name: "", fork: false, force_mapping: false },
                  ])
                }
              >
                {t("addAlias")}
              </Button>
            </div>
            <small class="hint">{t("inRepliesHint")}</small>
          </fieldset>
          <label class="field" data-part="field">
            <span class="label">{t("settings")}</span>
            <textarea
              class="mono"
              rows={8}
              spellcheck={false}
              value={draft.settings}
              onInput={(e) => set("settings", e.currentTarget.value)}
            />
            <small class="hint">{t("settingsHint")}</small>
          </label>
          {moved && asksForKeyAgain(a) && (
            <label class="field" data-part="field">
              <span class="label">{t("apiKey")}</span>
              <input
                data-slot="input"
                type="password"
                spellcheck={false}
                autocomplete="off"
                value={draft.apiKey}
                onInput={(e) => set("apiKey", e.currentTarget.value)}
              />
              <small class="hint">{t("apiKeyHint")}</small>
            </label>
          )}
          {moved && !asksForKeyAgain(a) && <small class="hint">{t("addressMovedHint")}</small>}
        </fieldset>
        {(replaced || invalid || error) && (
          <Notice tone="danger">
            {replaced
              ? t("replaced")
              : invalid
                ? p.text(t(`invalid_${invalid.field}`, invalid.about), ids)
                : p.text(error, accountIdentities(a))}
          </Notice>
        )}
        {leave ? (
          <div
            class="stack"
            data-part="account-edit-discard"
            role="alertdialog"
            aria-label={t("discardTitle")}
          >
            <strong>{t("discardTitle")}</strong>
            <p>{t("discardMessage")}</p>
            <div class="actions" ref={actions}>
              <Button
                variant="danger"
                onClick={() => {
                  const go = leave.go;
                  guard.current = false;
                  setLeave(undefined);
                  setDraft(draftOf(a));
                  go();
                }}
              >
                {t("discard")}
              </Button>
              <Button onClick={() => setLeave(undefined)}>{t("keepEditing")}</Button>
            </div>
          </div>
        ) : (
          !review && (
            <div class="actions" ref={actions}>
              <Button disabled={busy} onClick={() => ask(props.close)}>
                {dirty ? t("cancel") : t("close")}
              </Button>
              <Button type="submit" variant="primary" disabled={busy || !dirty || replaced}>
                {t("save")}
              </Button>
            </div>
          )
        )}
      </form>
    </ConfigDialog>
  );
}
