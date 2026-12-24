import type { Account } from "../api/accounts";
import { strings } from "../strings";

const t = strings("parts.quotaOnly", {
  chip: "Quota only",
});

export const isQuotaOnly = (a: Pick<Account, "quota_only">) => a.quota_only === true;

export const quotaOnlyWord = () => t("chip");
