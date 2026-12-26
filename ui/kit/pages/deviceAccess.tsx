import type { ClientKey } from "../api/config";
import { SegmentedControl } from "../base";
import { ProviderMark } from "../parts";
import { accountIdentities, type Privacy, usePrivacy } from "../privacy";
import { strings } from "../strings";
import { useKit, useLoad } from "../ui";
import { Section } from "./detailPane";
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
  keys: "Tool keys from home",
  allKeys: "All tool keys, including new keys and guest keys.",
  someKeys: "Only {keys}.",
  noKeys: "No tool keys from home.",
  newKeys: "New tool keys stay off.",
  local: "Local keys still work.",
  missingKey: "Removed key · {id}",
});

export const accessTitle = (): string => t("accounts");

export const accessSummary = (limit: readonly string[] | undefined): string | undefined =>
  limit && (limit.length === 0 ? t("none") : t("only", { count: limit.length }));

export function toolKeyName(p: Privacy, key: ClientKey | undefined, id: string) {
  return key
    ? [p.id(key.label), key.tools?.join(", "), p.id(key.masked)].filter(Boolean).join(" · ")
    : t("missingKey", { id: p.id(id) });
}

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

export function ToolKeys({ ids }: { ids?: string[] | null }) {
  return (
    <Section title={t("keys")}>
      {ids?.length ? <SelectedKeys ids={ids} /> : <span>{t(ids ? "noKeys" : "allKeys")}</span>}
      <p class="dpane-quiet">
        {ids && t("newKeys")} {t("local")}
      </p>
    </Section>
  );
}

function SelectedKeys({ ids }: { ids: string[] }) {
  const { api } = useKit();
  const keys = useLoad("keys", api.clientKeys);
  const p = usePrivacy();
  const labels = ids.map((id) => {
    const key = keys.data?.keys.find((k) => k.id === id && k.source !== "home");
    return keys.data ? toolKeyName(p, key, id) : p.id(id);
  });
  return <strong class="link-request-title">{t("someKeys", { keys: labels.join(", ") })}</strong>;
}
