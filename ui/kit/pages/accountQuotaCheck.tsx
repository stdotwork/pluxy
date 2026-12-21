import { type Account, type Api, problem, type QuotaLimit } from "../api";
import { leftPercent, rowWindows, windowName } from "../parts";
import { strings } from "../strings";

export const quotaCheckText = strings("accountQuotaCheck", {
  check: "Check subscription quota",
  checked: "Quota checked",
  empty: "No readable usage limits were returned.",
  hint: "Reads usage limits without sending a message.",
  denied: "Quota access denied",
  missing: "pluxy sent back no usage limits. Try again.",
  left: "{name} · {percent}% left",
});

export function checksSubscriptionQuota(a: Account): boolean {
  return a.extension === "pluxy/claude" && a.kind === "oauth";
}

type QuotaCheck =
  | { kind: "quota-checked"; limits: QuotaLimit[] }
  | { kind: "failed"; code?: string; status: number; message: string }
  | { kind: "unauthorized" };

export async function checkSubscriptionQuota(api: Api, id: string): Promise<QuotaCheck> {
  const r = await api.quota(id);
  if (r.status === 401) return { kind: "unauthorized" };
  const message = problem(r);
  if (message) return { kind: "failed", code: r.error?.code, status: r.status, message };
  const quota = r.body?.quota;
  if (!quota) return { kind: "failed", status: r.status, message: quotaCheckText("missing") };
  const limits = rowWindows(quota.limits ?? []).filter((limit) => leftPercent(limit) !== undefined);
  return { kind: "quota-checked", limits };
}

export function CheckedLimits({ limits }: { limits: QuotaLimit[] }) {
  return limits.map((limit) => {
    const percent = leftPercent(limit);
    return percent === undefined ? null : (
      <span key={limit.id}>{quotaCheckText("left", { name: windowName(limit), percent })}</span>
    );
  });
}
