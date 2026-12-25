import type { Outage } from "../api/outages";
import { strings } from "../strings";
import { providerName } from "./account";

const t = strings("outages", {
  over: "{provider} is answering again",
  overWhy: "Its requests go to it as before.",
});

export function answeredAgain(data: unknown): string | undefined {
  if (typeof data !== "object" || data === null) return undefined;
  const d: Record<string, unknown> = { ...data };
  return d.answered === true && typeof d.provider === "string" ? d.provider : undefined;
}

export const answeringToast = (provider: string) => ({
  kind: "note" as const,
  tone: "good" as const,
  title: t("over", { provider: providerName(provider) }),
  body: t("overWhy"),
  stays: "until dismissed" as const,
});

export const offline = (o: Outage) => o.unreached === true && !o.others_work;
