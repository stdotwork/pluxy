import { Icon } from "../icons";
import type { PageDef } from "../shell";
import { rich, strings } from "../strings";
import { PageHead } from "../ui";
import { CoreSettingsFrame, useCoreSettings } from "./coreSettings";
import { ruleDef, settingAt } from "./routing.rules";
import { Rule } from "./routingRules";
import { SettingGroup } from "./settingGroup";

const t = strings("routing.rulesPage", {
  title: "Advanced rules",
  about: "Most people never need these. The account order and how pluxy chooses are on {order}.",
  order: "Order & fallbacks",
  loading: "Loading the rules…",
  failed: "Could not read the rules.",
  quiet: "Conversations",
  failing: "When an account fails",
  out: "When every account is out",
  waiting: "While an answer is on its way",
  replies: "Replies",
  more: "More",
});

export function RoutingRulesPage() {
  const core = useCoreSettings();
  return (
    <>
      <PageHead title={t("title")} />
      <CoreSettingsFrame state={core} search loadingTitle={t("loading")} failedTitle={t("failed")}>
        {(data) => {
          const rules = (...keys: string[]) =>
            keys.map((key) => (
              <Rule key={key} def={ruleDef(key)} settings={data} format={core.format} reload={core.reload} />
            ));
          return (
            <>
              <p class="rp-note">{rich(t("about"), { order: <a href="#/routing">{t("order")}</a> })}</p>
              {settingAt(data, "routing.session_affinity.enabled") === true && (
                <SettingGroup title={t("quiet")}>{rules("routing.session_affinity.ttl_ms")}</SettingGroup>
              )}
              <SettingGroup title={t("failing")}>
                {rules("routing.disable_cooling", "routing.request_retry", "routing.max_wait_ms")}
                <details class="routing-more">
                  <summary>
                    <Icon name="chevron" size={14} />
                    {t("more")}
                  </summary>
                  <div class="routing-more-list">
                    {rules(
                      "routing.max_accounts",
                      "routing.transient_error_cooldown_ms",
                      "routing.pause_provider_after",
                      "routing.max_provider_attempts",
                      "routing.max_attempts",
                    )}
                  </div>
                </details>
              </SettingGroup>
              <SettingGroup title={t("out")}>
                {rules("routing.quota_response_mode", "routing.quota_refresh_ms")}
              </SettingGroup>
              <SettingGroup title={t("waiting")}>
                {rules(
                  "routing.nonstream_keepalive_ms",
                  "routing.timeouts.header_ms",
                  "routing.timeouts.idle_ms",
                  "routing.timeouts.total_ms",
                )}
              </SettingGroup>
              <SettingGroup title={t("replies")}>{rules("routing.explain")}</SettingGroup>
            </>
          );
        }}
      </CoreSettingsFrame>
    </>
  );
}

export const routingRulesPage = (): PageDef => ({
  id: "routing-rules",
  under: "accounts",
  title: t("title"),
  render: () => <RoutingRulesPage />,
});
