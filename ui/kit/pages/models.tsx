import { useEffect, useState } from "preact/hooks";
import { type Api, problem, type ServedModel } from "../api";
import type { Reply } from "../host";
import { Phases, ProviderMark, providerName, StatePane, tryAgainWord, useNaming } from "../parts";
import { usePrivacy } from "../privacy";
import type { PageDef } from "../shell";
import { rich, strings } from "../strings";
import { Button, List, Notice, PageHead, useKit, useLoad } from "../ui";
import { modelRow, servedNames } from "./accountSettings.helpers";
import { clientNames } from "./accountTools";
import { configText } from "./configStrings";
import { CopyButton } from "./copyButton";
import { CoreSettingsFrame, useCoreSettings } from "./coreSettings";
import {
  channelOf,
  type FlatPayloadRule,
  findPayloadRuleIndex,
  flattenPayloadRules,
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
  payloadAbout:
    "Set, fill in or remove fields in the requests pluxy sends on, for the models you choose. For a setting an AI service needs that your tool does not send.",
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
  model: "Model",
  uses: "Uses",
  pool: "Pool: {models}",
  accounts: "Accounts",
  copyModel: "Copy {model}",
  refresh: "Refresh",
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
          <Button
            disabled={models.loading}
            onClick={() => {
              models.reload();
              pools.reload();
              packages.reload();
              accounts.reload();
              core.reload();
            }}
          >
            {t("refresh")}
          </Button>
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
                        name={
                          <span class="models-service-name">
                            <ProviderMark extension={id} size="small" />
                            <span>{name}</span>
                          </span>
                        }
                        searchText={`${name} ${id} ${t("modelNamesSearch")}`}
                        description={description}
                        disabled={modelNamesDisabled}
                      >
                        <Button onClick={() => setEditingService(id)}>{t("edit")}</Button>
                      </ModelSettingRow>
                    );
                  })
                )}
              </SettingGroup>

              <SettingGroup title={t("payload")} about={t("payloadAbout")}>
                {rules.map((entry) => {
                  const title = payloadKindTitle(entry.kind);
                  const description = payloadRuleSummary(entry, serviceLabel);
                  return (
                    <ModelSettingRow
                      key={`${entry.kind}:${entry.index}`}
                      name={title}
                      searchText={title}
                      description={description}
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
                <div class="setting-piece models-add-piece">
                  <Button disabled={!!core.disabled || writing} onClick={() => setPayloadDialog({})}>
                    {t("addRule")}
                  </Button>
                </div>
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
                actions={
                  models.data && models.data.models.length > 0 ? (
                    <span class="muted">{t("modelCount", { count: models.data.models.length })}</span>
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
                  {(d) =>
                    groupModels(d.models, pools.data).map((g) => (
                      <section
                        key={g.extension}
                        class="models-group setting-piece"
                        data-part="model-group"
                        aria-label={providerName(g.extension)}
                      >
                        <h3>
                          <span>{providerName(g.extension)}</span>
                          <span class="models-group-id mono">{g.extension}</span>
                          <span class="models-group-count">{t("modelCount", { count: g.rows.length })}</span>
                        </h3>
                        <List<ModelRow>
                          label={providerName(g.extension)}
                          items={g.rows}
                          id={(r) => r.id}
                          columns={[
                            {
                              label: t("model"),
                              value: (r) => (
                                <span class="models-model">
                                  <span class="mono">{r.id}</span>
                                  <CopyButton value={r.id} name={t("copyModel", { model: r.id })} />
                                </span>
                              ),
                            },
                            { label: t("uses"), value: usesText, mono: true },
                            {
                              label: t("accounts"),
                              value: (r) => r.accounts.map((id) => naming.byId(id)).join(", "),
                            },
                          ]}
                        />
                      </section>
                    ))
                  }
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
