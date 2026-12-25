import type { PageDef } from "../shell";
import { rich, strings } from "../strings";
import { PageHead } from "../ui";
import { CoreSettingsFrame, useCoreSettings } from "./coreSettings";
import { ruleDef, settingAt } from "./routing.rules";
import { ruleField } from "./settingFields";
import { SettingGroup } from "./settingGroup";
import { FieldRows, MoreFieldRows } from "./settingRows";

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
});

export function RoutingRulesPage() {
  const core = useCoreSettings();
  return (
    <>
      <PageHead title={t("title")} />
      <CoreSettingsFrame state={core} loadingTitle={t("loading")} failedTitle={t("failed")}>
        {(data) => {
          const rows = {
            settings: data,
            format: core.format,
            disabled: core.disabled,
            change: core.change,
            reload: core.reload,
          };
          const fields = (...keys: string[]) => keys.map((key) => ruleField(ruleDef(key)));
          const rules = (...keys: string[]) => <FieldRows {...rows} fields={fields(...keys)} />;
          return (
            <>
              <p class="rp-note">{rich(t("about"), { order: <a href="#/routing">{t("order")}</a> })}</p>
              {settingAt(data, "routing.session_affinity.enabled") === true && (
                <SettingGroup title={t("quiet")}>{rules("routing.session_affinity.ttl_ms")}</SettingGroup>
              )}
              <SettingGroup title={t("failing")}>
                {rules("routing.disable_cooling", "routing.request_retry", "routing.max_wait_ms")}
                <MoreFieldRows
                  {...rows}
                  fields={fields(
                    "routing.max_accounts",
                    "routing.transient_error_cooldown_ms",
                    "routing.pause_provider_after",
                    "routing.max_provider_attempts",
                    "routing.max_attempts",
                  )}
                />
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
