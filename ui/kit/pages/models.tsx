import { useEffect, useRef, useState } from "preact/hooks";
import { type Api, problem, type ServedModel } from "../api";
import type { ModelNamesEntry } from "../api/settings";
import { Empty, Button as IconButton, Popover, Search, useHoverOpen } from "../base";
import type { Reply } from "../host";
import { Icon, type IconName } from "../icons";
import {
  Phases,
  ProviderMark,
  providerName,
  RefreshButton,
  StatePane,
  tryAgainWord,
  useNaming,
} from "../parts";
import { usePrivacy } from "../privacy";
import type { PageDef } from "../shell";
import { rich, strings } from "../strings";
import { Button, Notice, PageHead, useCopy, useKit, useLoad } from "../ui";
import { modelRow, servedNames } from "./accountSettings.helpers";
import { clientNames } from "./accountTools";
import { configText } from "./configStrings";
import { CoreSettingsFrame, useCoreSettings } from "./coreSettings";
import {
  channelOf,
  type FlatPayloadRule,
  findPayloadRuleIndex,
  flattenPayloadRules,
  modelNamesCounts,
  modelNamesSummary,
  modelServices,
  type PayloadKind,
  payloadRuleSummary,
  removePayloadRule,
  serviceModelIds,
  serviceUpstreams,
} from "./models.helpers";
import {
  afterWrites,
  inTurn,
  ModelNamesDialog,
  ModelSettingRow,
  PayloadRuleDialog,
  patchWholeSettings,
  RemoveRuleButton,
  writesPending,
} from "./modelsEditors";
import { SettingGroup } from "./settingGroup";
import { type Field, FieldRows } from "./settingRows";

const t = strings("models", {
  title: "Models",
  modelNames: "Model names",
  modelNamesAbout: "Rename models, show the new names in replies, or hide models, for an AI service.",
  renamedCount: { one: "{count} renamed", other: "{count} renamed" },
  inRepliesCount: { one: "{count} renamed in replies", other: "{count} renamed in replies" },
  hiddenCount: { one: "{count} hidden", other: "{count} hidden" },
  hiddenAll: "Every model hidden",
  modelNamesSearch:
    "rename alias display name force-mapping rewrite response model replies hide hidden exclude excluded disable",
  nothingChanged: "Nothing changed",
  noServices: "No AI services installed yet.",
  loadingServices: "Loading AI services…",
  servicesFailed: "Could not read the installed AI services: {error}",
  yamlModelNames:
    "Your settings file is a CLIProxyAPI config.yaml, which keeps these under its own names. Change them in {configFile}.",
  configFile: "Config file",
  edit: "Edit",
  payload: "Changes to requests",
  payloadAbout: "Set, fill in or remove fields in the requests pluxy sends on, for the models you choose.",
  noRules: "No changes to requests",
  noRulesText: "Add one for a setting an AI service needs that your tool does not send.",
  kindDefault: "Fill in when missing",
  kindDefaultRaw: "Fill in when missing (raw JSON)",
  kindOverride: "Always set",
  kindOverrideRaw: "Always set (raw JSON)",
  kindFilter: "Remove",
  addRule: "Add a rule",
  ruleChangedElsewhere:
    "This rule was changed elsewhere since you opened it. The list now shows it as it is.",
  naming: "How tools name models",
  prefixed: "Prefixed accounts answer only prefixed names",
  prefixedAbout:
    "An account with a prefix, such as work/, answers only names that start with it, such as work/claude-sonnet-4-5.",
  tokenCount: "Estimate token counts",
  tokenCountAbout:
    "When a tool asks how many tokens a prompt has and no account can count them, pluxy estimates instead of failing.",
  dropReject: "Refuse a request pluxy cannot pass on whole",
  dropRejectAbout:
    "When a request uses something the AI service's format has no place for, pluxy refuses it with an error. Off: pluxy sends the rest and notes what it left out in the log.",
  models: "Models your tools can ask for",
  modelCount: { one: "{count} model", other: "{count} models" },
  loadingModels: "Loading models…",
  modelsFailed: "Could not read the models",
  modelsFailedHelp: "Check that pluxy is still running, then try again.",
  noModels: "No models yet",
  noModelsText: "Models appear once an account is added and its AI service's extension runs.",
  openAccounts: "Open Accounts",
  openExtensions: "Open Extensions",
  uses: "Uses",
  pool: "Pool: {models}",
  accounts: "Accounts",
  moreAccounts: { one: "Show {count} more account", other: "Show {count} more accounts" },
  accountsFor: "Accounts that serve {model}",
  accountCount: { one: "{count} account", other: "{count} accounts" },
  copyModel: "Copy {model}",
  copied: "Copied",
  notCopied: "Not copied",
  filter: "Filter models",
  noMatch: "No model matches {text}.",
});

export interface ModelRow {
  id: string;
  uses: string[];
  accounts: string[];
}

export type PoolMembers = Record<string, string[]>;

export async function loadPools(api: Pick<Api, "accounts" | "accountModels">): Promise<Reply<PoolMembers>> {
  const listed = await api.accounts();
  if (problem(listed) !== undefined || !listed.body) return { status: listed.status, error: listed.error };
  const pooling = listed.body.accounts.filter((a) =>
    servedNames((a.models ?? []).map(modelRow)).some((n) => n.members.length > 1),
  );
  const replies = await Promise.all(pooling.map((a) => api.accountModels(a.id)));
  const pools: PoolMembers = {};
  for (const r of replies) {
    for (const n of clientNames((r.body?.models ?? []).filter((m) => !m.excluded))) {
      if (n.members.length < 2) continue;
      const members = pools[n.name] ?? [];
      for (const m of n.members) if (!members.includes(m)) members.push(m);
      pools[n.name] = members;
    }
  }
  return { status: 200, body: pools };
}

function usesOf(m: ServedModel, pools: PoolMembers): string[] {
  const uses = [...(pools[m.id] ?? [])];
  if (m.upstream && !uses.includes(m.upstream)) uses.push(m.upstream);
  return uses;
}

export function groupModels(
  models: readonly ServedModel[],
  pools: PoolMembers = {},
): { extension: string; rows: ModelRow[] }[] {
  const groups = new Map<string, ModelRow[]>();
  for (const m of models) {
    const row = { id: m.id, uses: usesOf(m, pools), accounts: [...new Set(m.accounts)] };
    groups.set(m.extension, [...(groups.get(m.extension) ?? []), row]);
  }
  return [...groups].sort(([a], [b]) => a.localeCompare(b)).map(([extension, rows]) => ({ extension, rows }));
}

function usesText(r: ModelRow): string {
  if (r.uses.length > 1) return t("pool", { models: r.uses.join(", ") });
  const [only] = r.uses;
  return only && only !== r.id ? only : "";
}

export function modelRowMatches(
  r: ModelRow,
  extension: string,
  query: string,
  accountName: (id: string) => string,
): boolean {
  const q = query.trim().toLowerCase();
  if (!q) return true;
  return [r.id, ...r.uses, extension, providerName(extension), ...r.accounts.map(accountName)].some((text) =>
    text.toLowerCase().includes(q),
  );
}

const ACCOUNTS_SHOWN = 2;
const FILTER_FROM = 6;

function ServiceChanges(props: { entry: ModelNamesEntry | undefined }) {
  const c = modelNamesCounts(props.entry);
  if (c.renamed === 0 && c.hidden === 0) return <span class="models-unchanged">{t("nothingChanged")}</span>;
  return (
    <span class="models-badges">
      {c.renamed > 0 && (
        <span class="models-badge" data-tone="info">
          <Icon name="pencil" size={12} />
          {t("renamedCount", { count: c.renamed })}
        </span>
      )}
      {c.inReplies > 0 && (
        <span class="models-badge" data-tone="info">
          {t("inRepliesCount", { count: c.inReplies })}
        </span>
      )}
      {c.hidesAll ? (
        <span class="models-badge" data-tone="warn">
          <Icon name="eyeOff" size={12} />
          {t("hiddenAll")}
        </span>
      ) : (
        c.hidden > 0 && (
          <span class="models-badge" data-tone="muted">
            <Icon name="eyeOff" size={12} />
            {t("hiddenCount", { count: c.hidden })}
          </span>
        )
      )}
    </span>
  );
}

const KIND_ICON: Record<PayloadKind, IconName> = {
  default: "plus",
  "default-raw": "plus",
  override: "pencil",
  "override-raw": "pencil",
  filter: "trash",
};

function ModelCopy(props: { id: string }) {
  const { state, copy } = useCopy(props.id);
  return (
    <span class="models-copy" data-state={state}>
      <IconButton
        variant="ghost"
        size="small"
        icon={state === "copied" ? "check" : "copy"}
        label={t("copyModel", { model: props.id })}
        onClick={copy}
      />
      <span class="sr-only" aria-live="polite">
        {state === "copied" ? t("copied") : state === "failed" ? t("notCopied") : ""}
      </span>
    </span>
  );
}

function ModelAccounts(props: { model: string; names: string[] }) {
  const anchor = useRef<HTMLButtonElement>(null);
  const hover = useHoverOpen();
  const { names } = props;
  if (names.length === 0) return <span />;
  const inline = names.length <= ACCOUNTS_SHOWN ? names : names.slice(0, ACCOUNTS_SHOWN);
  const rest = names.length - inline.length;
  return (
    <span class="models-accounts">
      <ul class="models-account-list" data-part="model-accounts" aria-label={t("accounts")}>
        {inline.map((name, i) => (
          <li key={`${i}:${name}`} class="models-account" title={name}>
            {name}
          </li>
        ))}
      </ul>
      {rest > 0 && (
        <>
          <button
            ref={anchor}
            type="button"
            class="models-more"
            aria-label={t("moreAccounts", { count: rest })}
            aria-expanded={hover.open ? "true" : "false"}
            aria-haspopup="dialog"
            onClick={() => hover.setOpen(true)}
            onPointerEnter={hover.enter}
            onPointerLeave={hover.leave}
          >
            +{rest}
          </button>
          <Popover
            anchor={anchor}
            open={hover.open}
            onClose={() => hover.setOpen(false)}
            label={t("accountsFor", { model: props.model })}
            onPointerEnter={hover.enter}
            onPointerLeave={hover.leave}
          >
            <p class="models-pop-head">{t("accountCount", { count: names.length })}</p>
            <ul class="models-pop-list" data-part="model-accounts">
              {names.map((name, i) => (
                <li key={`${i}:${name}`}>{name}</li>
              ))}
            </ul>
          </Popover>
        </>
      )}
    </span>
  );
}

function ModelLine(props: { row: ModelRow; accountName: (id: string) => string }) {
  const { row } = props;
  const uses = usesText(row);
  const pool = row.uses.length > 1;
  return (
    <li class="models-row" data-part="model-row">
      <span class="models-row-main">
        <span class="models-id mono" title={row.id}>
          {row.id}
        </span>
        {uses && (
          <span class="models-uses" title={uses}>
            <Icon name={pool ? "layers" : "arrow"} size={12} />
            <span class="sr-only">{t("uses")} </span>
            <span class={pool ? "models-uses-text" : "models-uses-text mono"}>{uses}</span>
          </span>
        )}
      </span>
      <ModelAccounts model={row.id} names={row.accounts.map(props.accountName)} />
      <ModelCopy id={row.id} />
    </li>
  );
}

function ServedModels(props: {
  models: readonly ServedModel[];
  pools: PoolMembers | undefined;
  accountName: (id: string) => string;
}) {
  const [query, setQuery] = useState("");
  const groups = groupModels(props.models, props.pools);
  const shown = groups
    .map((g) => ({
      ...g,
      rows: g.rows.filter((r) => modelRowMatches(r, g.extension, query, props.accountName)),
    }))
    .filter((g) => g.rows.length > 0);
  const asked = query.trim();
  return (
    <div class="models-served">
      {props.models.length >= FILTER_FROM && (
        <div class="models-filter">
          <Search label={t("filter")} value={query} onInput={setQuery} />
        </div>
      )}
      {shown.map((g) => {
        const name = providerName(g.extension);
        return (
          <section key={g.extension} class="models-group" data-part="model-group" aria-label={name}>
            <h3 class="models-group-head">
              <ProviderMark extension={g.extension} />
              <span class="models-group-name">{name}</span>
              <span class="models-group-id mono">{g.extension}</span>
              <span class="models-group-count">{t("modelCount", { count: g.rows.length })}</span>
            </h3>
            <ul class="models-list" aria-label={name}>
              {g.rows.map((r) => (
                <ModelLine key={r.id} row={r} accountName={props.accountName} />
              ))}
            </ul>
          </section>
        );
      })}
      <p class="models-no-match" role="status">
        {asked && shown.length === 0 ? t("noMatch", { text: asked }) : ""}
      </p>
    </div>
  );
}

function payloadKindTitle(kind: PayloadKind): string {
  switch (kind) {
    case "default":
      return t("kindDefault");
    case "default-raw":
      return t("kindDefaultRaw");
    case "override":
      return t("kindOverride");
    case "override-raw":
      return t("kindOverrideRaw");
    case "filter":
      return t("kindFilter");
  }
}

const namingFields = (): Field[] => [
  {
    key: "routing.force_model_prefix",
    kind: "switch",
    name: t("prefixed"),
    about: t("prefixedAbout"),
  },
  {
    key: "token_count_estimate",
    kind: "switch",
    name: t("tokenCount"),
    about: t("tokenCountAbout"),
  },
  {
    key: "drop_policy",
    kind: "switch",
    name: t("dropReject"),
    about: t("dropRejectAbout"),
    switchValues: { on: "reject", off: "report" },
  },
];

function ruleKey(entry: FlatPayloadRule): string {
  return `${entry.kind}:${entry.index}:${JSON.stringify(entry.rule)}`;
}

const MODEL_ALIAS = "extensions.<id>.model_alias";

export function ModelsPage() {
  const { api, unauthorized } = useKit();
  const privacy = usePrivacy();
  const core = useCoreSettings({ after: afterWrites });
  const models = useLoad(api.servedModels);
  const pools = useLoad(() => loadPools(api));
  const packages = useLoad(api.packages);
  const accounts = useLoad(api.accounts);
  const schema = useLoad(api.settingsSchema);
  const modelNamesHome = schema.data?.settings.find((s) => s.name === MODEL_ALIAS)?.home;
  const naming = useNaming(accounts.data?.accounts);
  const [editingService, setEditingService] = useState<string>();
  const [payloadDialog, setPayloadDialog] = useState<{ editing?: FlatPayloadRule }>();
  const [removeError, setRemoveError] = useState<{ key: string; message: string }>();
  const [writing, setWriting] = useState(writesPending);
  useEffect(() => {
    if (!writesPending()) {
      setWriting(false);
      return;
    }
    let live = true;
    void afterWrites().then(() => {
      if (!live) return;
      setWriting(false);
      models.reload();
      pools.reload();
    });
    return () => {
      live = false;
    };
  }, []);

  const yamlDisabled = rich(t("yamlModelNames"), {
    configFile: <a href="#/settings/config-file">{t("configFile")}</a>,
  });

  return (
    <>
      <PageHead
        title={t("title")}
        actions={
          <RefreshButton
            disabled={models.loading}
            onClick={() => {
              models.reload();
              pools.reload();
              packages.reload();
              accounts.reload();
              core.reload();
            }}
          />
        }
      />
      <CoreSettingsFrame state={core} search>
        {(settings) => {
          const services = modelServices(models.data?.models, settings.extensions, packages.data?.packages);
          const rules = flattenPayloadRules(settings.payload);
          const serviceLabel = (channel: string) => {
            const match = services.find((id) => channelOf(id).toLowerCase() === channel.toLowerCase());
            return match ? providerName(match) : providerName(channel);
          };
          const modelNamesDisabled =
            core.disabled ??
            (modelNamesHome ? configText("managedOnHome", { home: modelNamesHome }) : undefined) ??
            (core.format === "yaml" ? yamlDisabled : undefined);
          const removeOnce = async (entry: FlatPayloadRule) => {
            const key = ruleKey(entry);
            const result = await patchWholeSettings(api, (fresh) => {
              const index = findPayloadRuleIndex(fresh.payload, entry);
              if (index < 0) return undefined;
              return { payload: removePayloadRule(fresh.payload, entry.kind, index) };
            });
            switch (result.kind) {
              case "aborted":
                return;
              case "unauthorized":
                return unauthorized();
              case "no_body":
                return core.reload();
              case "changed":
                core.reload();
                setRemoveError({ key: "", message: t("ruleChangedElsewhere") });
                return;
              case "error":
                if (result.status === 422 || result.status === 409) core.refused();
                setRemoveError({ key, message: result.message });
                return;
              case "saved":
                if (result.body) core.applied(result.body, "payload");
                else core.reload();
                return;
            }
          };
          const removeRule = async (entry: FlatPayloadRule) => {
            if (writing) return;
            setWriting(true);
            setRemoveError(undefined);
            try {
              await inTurn(() => removeOnce(entry));
            } finally {
              setWriting(false);
            }
          };
          const orphanRemoveError =
            removeError && !rules.some((e) => ruleKey(e) === removeError.key)
              ? removeError.message
              : undefined;
          return (
            <>
              <SettingGroup title={t("modelNames")} about={t("modelNamesAbout")}>
                {services.length === 0 && packages.phase === "loading" ? (
                  <StatePane kind="loading" title={t("loadingServices")} />
                ) : services.length === 0 && packages.phase === "failed" ? (
                  <Notice tone="danger">
                    {t("servicesFailed", { error: privacy.text(packages.error) })}{" "}
                    <Button disabled={packages.loading} onClick={packages.reload}>
                      {tryAgainWord()}
                    </Button>
                  </Notice>
                ) : services.length === 0 ? (
                  <Notice tone="muted">{t("noServices")}</Notice>
                ) : (
                  services.map((id) => {
                    const name = providerName(id);
                    const description = modelNamesSummary(settings.extensions?.[id], {
                      renamed: (count) => t("renamedCount", { count }),
                      inReplies: (count) => t("inRepliesCount", { count }),
                      hidden: (count) => t("hiddenCount", { count }),
                      hiddenAll: t("hiddenAll"),
                      none: t("nothingChanged"),
                    });
                    return (
                      <ModelSettingRow
                        key={id}
                        lead={<ProviderMark extension={id} />}
                        name={name}
                        searchText={`${name} ${id} ${t("modelNamesSearch")}`}
                        description={description}
                        detail={<ServiceChanges entry={settings.extensions?.[id]} />}
                        disabled={modelNamesDisabled}
                      >
                        <Button onClick={() => setEditingService(id)}>{t("edit")}</Button>
                      </ModelSettingRow>
                    );
                  })
                )}
              </SettingGroup>

              <SettingGroup
                title={t("payload")}
                about={t("payloadAbout")}
                actions={
                  rules.length > 0 ? (
                    <Button disabled={!!core.disabled || writing} onClick={() => setPayloadDialog({})}>
                      {t("addRule")}
                    </Button>
                  ) : undefined
                }
              >
                {rules.map((entry) => {
                  const title = payloadKindTitle(entry.kind);
                  const description = payloadRuleSummary(entry, serviceLabel);
                  return (
                    <ModelSettingRow
                      key={`${entry.kind}:${entry.index}`}
                      lead={
                        <span class="models-kind" data-kind={entry.kind}>
                          <Icon name={KIND_ICON[entry.kind]} size={14} />
                        </span>
                      }
                      name={title}
                      searchText={title}
                      description={description}
                      detail={<span class="models-rule-summary">{description}</span>}
                      disabled={core.disabled}
                      error={removeError?.key === ruleKey(entry) ? removeError.message : undefined}
                    >
                      <div class="models-row-actions">
                        <Button disabled={writing} onClick={() => setPayloadDialog({ editing: entry })}>
                          {t("edit")}
                        </Button>
                        <RemoveRuleButton
                          disabled={!!core.disabled || writing}
                          rules={JSON.stringify(settings.payload ?? null)}
                          onConfirm={() => removeRule(entry)}
                        />
                      </div>
                    </ModelSettingRow>
                  );
                })}
                {orphanRemoveError && (
                  <div class="setting-piece">
                    <Notice tone="danger">{privacy.text(orphanRemoveError)}</Notice>
                  </div>
                )}
                {rules.length === 0 && (
                  <div class="setting-piece models-rules-empty">
                    <Empty
                      icon="layers"
                      question={t("noRules")}
                      sentence={t("noRulesText")}
                      actions={
                        <Button disabled={!!core.disabled || writing} onClick={() => setPayloadDialog({})}>
                          {t("addRule")}
                        </Button>
                      }
                    />
                  </div>
                )}
              </SettingGroup>

              <SettingGroup title={t("naming")}>
                <FieldRows
                  fields={namingFields()}
                  settings={settings}
                  format={core.format}
                  disabled={core.disabled}
                  change={core.change}
                  reload={core.reload}
                />
              </SettingGroup>

              <SettingGroup
                title={t("models")}
                card={false}
                actions={
                  models.data && models.data.models.length > 0 ? (
                    <span class="models-total">{t("modelCount", { count: models.data.models.length })}</span>
                  ) : undefined
                }
              >
                <Phases
                  load={models}
                  loading={t("loadingModels")}
                  failed={{ title: t("modelsFailed"), help: t("modelsFailedHelp") }}
                  isEmpty={(d) => d.models.length === 0}
                  empty={
                    <StatePane
                      kind="empty"
                      title={t("noModels")}
                      primary={{ label: t("openAccounts"), href: "#/accounts" }}
                      secondary={{ label: t("openExtensions"), href: "#/extensions" }}
                    >
                      {t("noModelsText")}
                    </StatePane>
                  }
                >
                  {(d) => (
                    <ServedModels
                      models={d.models}
                      pools={pools.data}
                      accountName={(id) => naming.byId(id)}
                    />
                  )}
                </Phases>
              </SettingGroup>

              {editingService && (
                <ModelNamesDialog
                  extension={editingService}
                  entry={settings.extensions?.[editingService]}
                  suggestions={serviceModelIds(models.data?.models, editingService)}
                  served={serviceUpstreams(models.data?.models, editingService)}
                  onClose={() => setEditingService(undefined)}
                  onSaved={(body) => {
                    setEditingService(undefined);
                    if (body) core.applied(body, "extensions");
                    else core.reload();
                    models.reload();
                  }}
                  onFresh={(body) => {
                    if (body) core.applied(body, "extensions");
                    else core.reload();
                    models.reload();
                  }}
                  onRefused={core.refused}
                />
              )}

              {payloadDialog && (
                <PayloadRuleDialog
                  editing={payloadDialog.editing}
                  services={services}
                  onClose={() => setPayloadDialog(undefined)}
                  onSaved={(body) => {
                    setPayloadDialog(undefined);
                    if (body) core.applied(body, "payload");
                    else core.reload();
                  }}
                  onFresh={(body) => {
                    if (body) core.applied(body, "payload");
                    else core.reload();
                  }}
                  onRefused={core.refused}
                />
              )}
            </>
          );
        }}
      </CoreSettingsFrame>
    </>
  );
}

export const modelsPage = (): PageDef => ({
  id: "models",
  title: t("title"),
  render: () => <ModelsPage />,
});
