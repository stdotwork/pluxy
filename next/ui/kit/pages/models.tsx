import type { ServedModel } from "../api";
import { Phases, providerName, StatePane } from "../parts";
import { useAccountLabels, usePrivacy } from "../privacy";
import type { PageDef } from "../shell";
import { strings } from "../strings";
import { Button, List, PageHead, useKit, useLoad } from "../ui";
import { CopyButton } from "./copyButton";
import { SettingGroup, SettingsColumn } from "./settingGroup";

const t = strings("models", {
  title: "Models",
  tip: "Models your tools can ask for",
  models: "Models your tools can ask for",
  modelCount: { one: "{count} model", other: "{count} models" },
  loadingModels: "Loading models…",
  modelsFailed: "Could not read the models",
  modelsFailedHelp: "Check that pluxy is still running, then try again.",
  noModels: "No models yet",
  noModelsText: "Models appear once an account is added and its provider's extension runs.",
  openAccounts: "Open Accounts",
  openExtensions: "Open Extensions",
  model: "Model",
  alsoCalled: "Also called",
  accounts: "Accounts",
  copyModel: "Copy {model}",
  refresh: "Refresh",
});

export interface ModelRow {
  id: string;
  aliases: string[];
  accounts: string[];
}

export function groupModels(models: ServedModel[]): { extension: string; rows: ModelRow[] }[] {
  const groups = new Map<string, Map<string, ServedModel[]>>();
  for (const m of models) {
    const byUpstream = groups.get(m.extension) ?? new Map<string, ServedModel[]>();
    byUpstream.set(m.upstream, [...(byUpstream.get(m.upstream) ?? []), m]);
    groups.set(m.extension, byUpstream);
  }
  return [...groups]
    .sort(([a], [b]) => a.localeCompare(b))
    .map(([extension, byUpstream]) => ({
      extension,
      rows: [...byUpstream].flatMap(([upstream, names]) => {
        const main = names.find((n) => n.id === upstream) ?? names[0];
        if (!main) return [];
        return {
          id: main.id,
          aliases: names.filter((n) => n !== main).map((n) => n.id),
          accounts: [...new Set(names.flatMap((n) => n.accounts))],
        };
      }),
    }));
}

export function ModelsPage() {
  const { api } = useKit();
  const privacy = usePrivacy();
  const models = useLoad(api.servedModels);
  const mask = privacy.masker(useAccountLabels(models.data));
  return (
    <>
      <PageHead
        title={t("title")}
        actions={
          <Button disabled={models.loading} onClick={models.reload}>
            {t("refresh")}
          </Button>
        }
      />
      <SettingsColumn search>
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
              groupModels(d.models).map((g) => (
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
                      { label: t("alsoCalled"), value: (r) => r.aliases.join(", "), mono: true },
                      { label: t("accounts"), value: (r) => r.accounts.map(mask).join(", "), mono: true },
                    ]}
                  />
                </section>
              ))
            }
          </Phases>
        </SettingGroup>
      </SettingsColumn>
    </>
  );
}

export const modelsPage = (): PageDef => ({
  id: "models",
  dest: "settings",
  kind: "topic",
  title: t("title"),
  tip: t("tip"),
  render: () => <ModelsPage />,
});
