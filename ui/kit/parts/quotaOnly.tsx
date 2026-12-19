import type { Account } from "../api/accounts";
import { StateChip } from "../base";
import { strings } from "../strings";

const t = strings("parts.quotaOnly", {
  chip: "Quota only",
  state: "Not used for requests",
});

export const isQuotaOnly = (a: Pick<Account, "quota_only">) => a.quota_only === true;

export const quotaOnlyWord = () => t("chip");

export const quotaOnlyState = () => t("state");

export function QuotaOnlyChip() {
  return <StateChip tone="muted">{t("chip")}</StateChip>;
}
