import type { Account, ClientKey, KeyLimits } from "../api";
import { Select } from "../base";
import { useNaming } from "../parts";
import { strings } from "../strings";
import { clockText } from "../time";
import { AccountChoice } from "./deviceAccess";
import type { LentRow } from "./devices.helpers";

const t = strings("keyLimits", {
  ends: "Stops working",
  never: "Never",
  hours: { one: "In 1 hour", other: "In {count} hours" },
  day: "In 1 day",
  week: "In 1 week",
  month: "In 30 days",
  onDay: "At the end of a day…",
  asSet: "{when}, as set now",
  lastDay: "Last day",
  allAbout: "It may use every account, and each one you add later.",
  chosenAbout: "It may use only the ones you tick, and sees no others. An account you add later stays off.",
  worksUntil: "Works until {when}",
  ended: "Ended {when}",
  endedUnknown: "Ended",
  accounts: { one: "1 account", other: "{count} accounts" },
  noAccounts: "No accounts",
});

const HOUR_MS = 3_600_000;
const LENGTHS = { "12h": 12, "1d": 24, "1w": 168, "30d": 720 } as const;
export type EndChoice = "never" | "set" | "date" | keyof typeof LENGTHS;

export interface LimitDraft {
  end: EndChoice;
  day: string;
  accounts: string[] | null;
}

export const NO_LIMITS: LimitDraft = { end: "never", day: "", accounts: null };

export const draftOfKey = (key: ClientKey): LimitDraft => ({
  end: key.ends_at ? "set" : "never",
  day: "",
  accounts: key.accounts ?? null,
});

export function endOfDay(day: string): string | undefined {
  const [y, m, d] = day.split("-").map(Number);
  if (!y || !m || !d) return undefined;
  return new Date(y, m - 1, d + 1).toISOString();
}

export function limitsOf(draft: LimitDraft, now: number): KeyLimits | undefined {
  const limits: KeyLimits = { accounts: draft.accounts };
  switch (draft.end) {
    case "set":
      return limits;
    case "never":
      return { ...limits, ends_at: null };
    case "date": {
      const at = endOfDay(draft.day);
      return at && Date.parse(at) > now ? { ...limits, ends_at: at } : undefined;
    }
    default:
      return { ...limits, ends_at: new Date(now + LENGTHS[draft.end] * HOUR_MS).toISOString() };
  }
}

export const limitsReady = (draft: LimitDraft, now: number): boolean =>
  limitsOf(draft, now) !== undefined && draft.accounts?.length !== 0;

export function keyEndText(key: ClientKey, now: number): string | undefined {
  if (!key.ends_at) return;
  const cutoff = Date.parse(key.ends_at);
  const at = Date.parse(key.ended_at ?? key.ends_at);
  if (at === 0) return t("endedUnknown");
  return t(key.ended || cutoff <= now ? "ended" : "worksUntil", { when: clockText(at, now) });
}

export const keyAccountsText = (key: ClientKey): string | undefined =>
  key.accounts &&
  (key.accounts.length === 0 ? t("noAccounts") : t("accounts", { count: key.accounts.length }));

const dayText = (at: Date): string =>
  `${at.getFullYear()}-${String(at.getMonth() + 1).padStart(2, "0")}-${String(at.getDate()).padStart(2, "0")}`;

export function KeyLimitFields(props: {
  draft: LimitDraft;
  change: (draft: LimitDraft) => void;
  accounts: readonly Account[];
  now: number;
  endsAt?: string;
  busy: boolean;
}) {
  const { draft, change, now, endsAt } = props;
  const naming = useNaming([...props.accounts]);
  const rows: LentRow[] = props.accounts
    .filter((a) => !a.quota_only)
    .map((a) => ({ id: a.id, name: naming.of(a), extension: a.extension, account: a, lent: true }));
  const options: { value: EndChoice; label: string }[] = [
    { value: "never", label: t("never") },
    { value: "12h", label: t("hours", { count: LENGTHS["12h"] }) },
    { value: "1d", label: t("day") },
    { value: "1w", label: t("week") },
    { value: "30d", label: t("month") },
    { value: "date", label: t("onDay") },
  ];
  if (endsAt) {
    const at = Date.parse(endsAt);
    options.unshift({
      value: "set",
      label: at === 0 ? t("endedUnknown") : t("asSet", { when: clockText(at, now) }),
    });
  }
  return (
    <div class="key-limits" data-part="key-limits">
      <div class="key-limits-end">
        <span class="label" aria-hidden="true">
          {t("ends")}
        </span>
        <span class="key-limits-when">
          <Select
            label={t("ends")}
            value={draft.end}
            options={options}
            onChange={(end) => change({ ...draft, end })}
          />
          {draft.end === "date" && (
            <input
              type="date"
              aria-label={t("lastDay")}
              min={dayText(new Date(now))}
              value={draft.day}
              onInput={(e) => change({ ...draft, day: e.currentTarget.value })}
            />
          )}
        </span>
      </div>
      {rows.length > 0 && (
        <AccountChoice
          rows={rows}
          limit={draft.accounts ?? undefined}
          busy={props.busy}
          about={{ all: t("allAbout"), chosen: t("chosenAbout") }}
          start={[]}
          onChange={(accounts) => change({ ...draft, accounts })}
        />
      )}
    </div>
  );
}
