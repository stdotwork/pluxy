import type { Account } from "../api";
import type { QuotaLimit } from "../api/quota";
import { strings } from "../strings";
import { backWhen, leftPercent } from "./account";

const t = strings("account.turnOff", {
  tomorrow: "Until tomorrow",
  reset: "Until its limit resets, {when}",
  mine: "Until I turn it on",
  done: "{name} is on again",
  doneWhy: "The time you turned it off until has come.",
});

export interface OffChoice {
  kind: "tomorrow" | "reset" | "mine";
  label: string;
  until?: Date;
}

export function fullestReset(limits: readonly QuotaLimit[], now: number): number | undefined {
  let least = Number.POSITIVE_INFINITY;
  let at: number | undefined;
  for (const l of limits) {
    const left = leftPercent(l);
    const resets = (l.resets_at ?? 0) * 1000;
    if (left === undefined || resets <= now || left >= least) continue;
    least = left;
    at = resets;
  }
  return at;
}

export function offChoices(a: Account, now?: number): OffChoice[] {
  const reset = fullestReset(a.quota?.quota?.limits ?? [], now ?? Date.now());
  return [
    {
      kind: "tomorrow",
      label: t("tomorrow"),
      get until() {
        const day = new Date(now ?? Date.now());
        return new Date(day.getFullYear(), day.getMonth(), day.getDate() + 1);
      },
    },
    ...(reset === undefined
      ? []
      : [
          {
            kind: "reset" as const,
            label: t("reset", { when: backWhen(reset, now ?? Date.now()) }),
            until: new Date(reset),
          },
        ]),
    { kind: "mine", label: t("mine") },
  ];
}

export const backOnToast = (name: string) => ({
  kind: "note" as const,
  tone: "good" as const,
  title: t("done", { name }),
  body: t("doneWhy"),
  stays: "until dismissed" as const,
});

export function turnedBackOn(data: unknown): string | undefined {
  if (typeof data !== "object" || data === null) return undefined;
  const d: Record<string, unknown> = { ...data };
  if (d.turned_back_on !== true) return undefined;
  return [d.name, d.id].find((v): v is string => typeof v === "string" && v !== "");
}
