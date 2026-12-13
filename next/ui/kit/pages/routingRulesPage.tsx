import { Icon } from "../icons";
import { SettingRow } from "../parts";
import type { PageDef } from "../shell";
import { strings } from "../strings";
import { PageHead } from "../ui";
import { CoreSettingsFrame, useCoreSettings } from "./coreSettings";
import { RULES, type RuleDef, settingAt } from "./routing.rules";
import { Rule } from "./routingRules";
import { SettingGroup } from "./settingGroup";

const t = strings("routing.rulesPage", {
  title: "Rules",
  loading: "Loading the rules…",
  failed: "Could not read the rules.",
  choosing: "Choosing an account",
  failing: "When an account fails",
  out: "When every account is out",
  waiting: "While an answer is on its way",
  replies: "Replies",
  more: "More",
  mix: "Subscriptions and API keys",
  mixAbout:
    "pluxy never mixes them. For each model, your subscriptions answer and the same service's API keys wait aside, or the other way round when you have only keys. To use an API key once subscriptions run out, add a fallback.",
  openOrder: "Open Order & fallbacks",
});

const BY_KEY = new Map<string, RuleDef>(RULES.map((def) => [def.key, def]));

function ruleDef(key: string): RuleDef {
  const def = BY_KEY.get(key);
  if (!def) throw new Error(`unknown routing rule: ${key}`);
  return def;
}

export function RoutingRulesPage() {
  const core = useCoreSettings();

  return (
    <>
      <PageHead title={t("title")} />
      <CoreSettingsFrame state={core} search loadingTitle={t("loading")} failedTitle={t("failed")}>
        {(data) => {
          const affinityOn = settingAt(data, "routing.session_affinity.enabled") === true;
          return (
            <>
              <SettingGroup title={t("choosing")}>
                <Rule
                  def={ruleDef("routing.strategy")}
                  settings={data}
                  format={core.format}
                  reload={core.reload}
                />
                <Rule
                  def={ruleDef("routing.session_affinity.enabled")}
                  settings={data}
                  format={core.format}
                  reload={core.reload}
                />
                {affinityOn && (
                  <Rule
                    def={ruleDef("routing.session_affinity.ttl_ms")}
                    settings={data}
                    format={core.format}
                    reload={core.reload}
                  />
                )}
                <SettingRow name={t("mix")} description={t("mixAbout")}>
                  <a class="btn" data-part="button" data-variant="quiet" href="#/settings/routing">
                    {t("openOrder")}
                  </a>
                </SettingRow>
              </SettingGroup>
              <SettingGroup title={t("failing")}>
                <Rule
                  def={ruleDef("routing.disable_cooling")}
                  settings={data}
                  format={core.format}
                  reload={core.reload}
                />
                <Rule
                  def={ruleDef("routing.request_retry")}
                  settings={data}
                  format={core.format}
                  reload={core.reload}
                />
                <Rule
                  def={ruleDef("routing.max_wait_ms")}
                  settings={data}
                  format={core.format}
                  reload={core.reload}
                />
                <details class="routing-more">
                  <summary>
                    <Icon name="chevron" size={14} />
                    {t("more")}
                  </summary>
                  <div class="routing-more-list">
                    <Rule
                      def={ruleDef("routing.max_accounts")}
                      settings={data}
                      format={core.format}
                      reload={core.reload}
                    />
                    <Rule
                      def={ruleDef("routing.transient_error_cooldown_ms")}
                      settings={data}
                      format={core.format}
                      reload={core.reload}
                    />
                    <Rule
                      def={ruleDef("routing.pause_provider_after")}
                      settings={data}
                      format={core.format}
                      reload={core.reload}
                    />
                    <Rule
                      def={ruleDef("routing.max_provider_attempts")}
                      settings={data}
                      format={core.format}
                      reload={core.reload}
                    />
                    <Rule
                      def={ruleDef("routing.max_attempts")}
                      settings={data}
                      format={core.format}
                      reload={core.reload}
                    />
                  </div>
                </details>
              </SettingGroup>
              <SettingGroup title={t("out")}>
                <Rule
                  def={ruleDef("routing.quota_response_mode")}
                  settings={data}
                  format={core.format}
                  reload={core.reload}
                />
                <Rule
                  def={ruleDef("routing.quota_refresh_ms")}
                  settings={data}
                  format={core.format}
                  reload={core.reload}
                />
              </SettingGroup>
              <SettingGroup title={t("waiting")}>
                <Rule
                  def={ruleDef("routing.nonstream_keepalive_ms")}
                  settings={data}
                  format={core.format}
                  reload={core.reload}
                />
                <Rule
                  def={ruleDef("routing.timeouts.header_ms")}
                  settings={data}
                  format={core.format}
                  reload={core.reload}
                />
                <Rule
                  def={ruleDef("routing.timeouts.idle_ms")}
                  settings={data}
                  format={core.format}
                  reload={core.reload}
                />
                <Rule
                  def={ruleDef("routing.timeouts.total_ms")}
                  settings={data}
                  format={core.format}
                  reload={core.reload}
                />
              </SettingGroup>
              <SettingGroup title={t("replies")}>
                <Rule
                  def={ruleDef("routing.explain")}
                  settings={data}
                  format={core.format}
                  reload={core.reload}
                />
              </SettingGroup>
            </>
          );
        }}
      </CoreSettingsFrame>
    </>
  );
}

export const routingRulesPage = (): PageDef => ({
  id: "routing-rules",
  title: t("title"),
  render: () => <RoutingRulesPage />,
});
