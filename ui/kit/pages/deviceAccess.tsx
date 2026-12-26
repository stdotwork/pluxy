import { SegmentedControl } from "../base";
import { ProviderMark } from "../parts";
import { accountIdentities, usePrivacy } from "../privacy";
import { strings } from "../strings";
import type { LentRow } from "./devices.helpers";

const t = strings("deviceAccess", {
  accounts: "Accounts it may use",
  apiKey: "API key",
  all: "All accounts",
  chosen: "Only chosen",
  allAbout: "Uses every account this home lends, and each one you add later.",
  chosenAbout: "Uses only the ones you tick. An account you add later stays off here until you tick it.",
  only: { one: "Only one account", other: "Only {count} accounts" },
  none: "No accounts",
});

export const accessTitle = (): string => t("accounts");

export const accessSummary = (limit: readonly string[] | undefined): string | undefined =>
  limit && (limit.length === 0 ? t("none") : t("only", { count: limit.length }));

export function AccountName(props: { row: LentRow }) {
  const p = usePrivacy();
  const ids = props.row.account ? accountIdentities(props.row.account) : [];
  return <>{p.text(props.row.name, ids)}</>;
}

export function AccountChoice(props: {
  rows: readonly LentRow[];
  limit: readonly string[] | undefined;
  busy: boolean;
  about?: { all: string; chosen: string };
  start?: string[];
  onChange: (accounts: string[] | null) => void;
}) {
  const { rows, limit, busy, onChange } = props;
  const groups = new Map<string, LentRow[]>();
  for (const row of rows) groups.set(row.extension ?? "", [...(groups.get(row.extension ?? "") ?? []), row]);
  return (
    <>
      <SegmentedControl
        label={t("accounts")}
        choices={[
          { value: "all", label: t("all") },
          { value: "chosen", label: t("chosen") },
        ]}
        value={limit ? "chosen" : "all"}
        onChange={(v) => onChange(v === "all" ? null : (props.start ?? rows.map((r) => r.id)))}
      />
      <p class="dpane-quiet">
        {limit ? (props.about?.chosen ?? t("chosenAbout")) : (props.about?.all ?? t("allAbout"))}
      </p>
      {limit && (
        <ul class="dpane-checks">
          {[...groups.values()].flat().map((row) => (
            <li key={row.id}>
              <label>
                <input
                  type="checkbox"
                  checked={limit.includes(row.id)}
                  disabled={busy}
                  onChange={(e) =>
                    onChange(
                      e.currentTarget.checked ? [...limit, row.id] : limit.filter((id) => id !== row.id),
                    )
                  }
                />
                <ProviderMark extension={row.extension} size="small" named />
                <span class="dpane-main">
                  <AccountName row={row} />
                  {row.account?.kind === "api_key" && <span class="devices-muted"> · {t("apiKey")}</span>}
                </span>
              </label>
            </li>
          ))}
        </ul>
      )}
    </>
  );
}
