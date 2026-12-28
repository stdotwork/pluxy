import type { ClientKey } from "../api/config";
import type { Device } from "../api/devices";
import { SegmentedControl } from "../base";
import { ProviderMark, useNow } from "../parts";
import { accountIdentities, type Privacy, usePrivacy } from "../privacy";
import { strings } from "../strings";
import { useCoreEvents, useKit, useLoad } from "../ui";
import { Section } from "./detailPane";
import { type LentRow, selectsAccount } from "./devices.helpers";

const t = strings("deviceAccess", {
  individual: "No group",
  review: "Choose again",
  namedGroup: "Group “{name}”",
  accounts: "Accounts it may use",
  apiKey: "API key",
  inactiveAccount: "Inactive",
  resumes: "Inactive accounts you keep checked will be shared automatically when available again.",
  hiddenNames: "Show names to tell these accounts apart before changing access.",
  add: "Add",
  remove: "Remove",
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
  loadingKeys: "Checking tool keys…",
  unavailable: "Couldn’t check which tool keys are active.",
  inactive: "No active tool keys from home.",
  expiredKey: "Expired · {name}",
  missingKey: "Removed key · {id}",
});

export const individualChoice = () => t("individual");
export const reviewChoice = () => t("review");

export function groupNames(names: readonly string[], p: Privacy) {
  const alike = new Map<string, string[]>();
  for (const name of [...new Set(names)].sort()) {
    const shown = p.id(name).replace(/\s+/g, " ");
    const label =
      shown === individualChoice() || shown === reviewChoice() ? t("namedGroup", { name: shown }) : shown;
    const matches = alike.get(label) ?? [];
    matches.push(name);
    alike.set(label, matches);
  }
  const labels = new Map<string, string>();
  for (const [label, matches] of alike) {
    let n = 1;
    for (const name of matches) {
      while (alike.has(`${label} (${n})`)) n++;
      labels.set(name, matches.length > 1 ? `${label} (${n++})` : label);
    }
  }
  return (name: string) => labels.get(name) ?? p.id(name);
}

export const accessTitle = (): string => t("accounts");

export const accessSummary = (limit: readonly string[] | undefined): string | undefined =>
  limit && (limit.length === 0 ? t("none") : t("only", { count: limit.length }));

export function toolKeyExpired(key: ClientKey, now: number) {
  return key.ended || (!!key.ends_at && Date.parse(key.ends_at) <= now);
}

export function toolKeyName(p: Privacy, key: ClientKey | undefined, id: string, now: number) {
  if (!key) return t("missingKey", { id: p.id(id) });
  const name = [p.id(key.label), key.tools?.join(", "), p.id(key.masked)].filter(Boolean).join(" · ");
  return toolKeyExpired(key, now) ? t("expiredKey", { name }) : name;
}

export function AccountName(props: { row: LentRow }) {
  const p = usePrivacy();
  const ids = props.row.account ? accountIdentities(props.row.account) : [];
  return <>{p.text(props.row.name, ids)}</>;
}

export function accessChoices(offered: readonly LentRow[], selected: string[], p: Privacy) {
  const missing = new Set(selected);
  const rows: LentRow[] = [];
  for (const row of offered) {
    if (row.lent || missing.has(row.id)) rows.push(row);
    missing.delete(row.id);
  }
  for (const id of missing) rows.push({ id, name: id, lent: false });
  const names = new Map<string, number>();
  for (const { name } of rows) {
    const label = p.id(name);
    names.set(label, (names.get(label) ?? 0) + 1);
  }
  const labels = new Map<string, string>();
  for (const { id, name, account, lent } of rows) {
    const label = p.id(name);
    const suffix = p.on ? (account?.public_id ?? p.id(id)) : id;
    labels.set(
      id,
      [
        label,
        names.get(label) !== 1 && suffix,
        account?.kind === "api_key" && t("apiKey"),
        !lent && t("inactiveAccount"),
      ]
        .filter(Boolean)
        .join(" · "),
    );
  }
  return { rows, labels, ambiguous: p.on && new Set(labels.values()).size !== labels.size };
}

export function AccountChoice(props: {
  rows: readonly LentRow[];
  limit: readonly string[] | undefined;
  busy: boolean;
  about?: { all: string; chosen: string };
  start?: string[];
  device?: Device;
  labels?: Map<string, string>;
  ambiguous?: boolean;
  onChange: (accounts: string[] | null) => void;
}) {
  const { rows, limit, busy, onChange, device } = props;
  const selected = limit ?? (device && rows.map((row) => row.id));
  const groups = new Map<string, LentRow[]>();
  for (const row of rows) groups.set(row.extension ?? "", [...(groups.get(row.extension ?? "") ?? []), row]);
  return (
    <>
      <SegmentedControl
        disabled={busy}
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
      {props.ambiguous && <p class="dpane-quiet">{t("hiddenNames")}</p>}
      {props.labels && selected && rows.some((r) => !r.lent) && <p class="dpane-quiet">{t("resumes")}</p>}
      {selected && (
        <ul class={props.labels ? "dpane-checks device-accounts" : "dpane-checks"}>
          {[...groups.values()].flat().map((row) => {
            const checked = selected.includes(row.id);
            return (
              <li key={row.id}>
                <label>
                  <input
                    type="checkbox"
                    checked={checked}
                    disabled={busy}
                    onChange={(e) =>
                      onChange(
                        e.currentTarget.checked
                          ? [...selected, row.id]
                          : selected.filter((id) => id !== row.id),
                      )
                    }
                  />
                  <ProviderMark extension={row.extension} size="small" named />
                  <span class="dpane-main">
                    {props.labels?.get(row.id) ?? (
                      <>
                        <AccountName row={row} />
                        {row.account?.kind === "api_key" && (
                          <span class="devices-muted"> · {t("apiKey")}</span>
                        )}
                      </>
                    )}
                  </span>
                  {device && checked !== selectsAccount(device, row.id) && (
                    <strong class={checked ? "dnet-running" : "device-failed"}>
                      {t(checked ? "add" : "remove")}
                    </strong>
                  )}
                </label>
              </li>
            );
          })}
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

export function useToolKeys() {
  const { api } = useKit();
  const keys = useLoad("keys", api.clientKeys);
  useCoreEvents(["config.changed", "client.changed", "core.started"], keys.reload);
  return { ...keys, data: keys.loading || keys.phase === "failed" ? undefined : keys.data };
}

function SelectedKeys({ ids }: { ids: string[] }) {
  const keys = useToolKeys();
  const p = usePrivacy();
  const now = useNow();
  if (!keys.data) return <span>{t(keys.loading ? "loadingKeys" : "unavailable")}</span>;
  const active: string[] = [];
  const inactive: string[] = [];
  for (const id of ids) {
    const key = keys.data.keys.find((k) => k.id === id && k.source !== "home");
    const labels = key && !toolKeyExpired(key, now) ? active : inactive;
    labels.push(toolKeyName(p, key, id, now));
  }
  return (
    <>
      <strong class="link-request-title">
        {active.length ? t("someKeys", { keys: active.join(", ") }) : t("inactive")}
      </strong>
      {inactive.length > 0 && <p class="dpane-quiet link-request-title">{inactive.join(", ")}</p>}
    </>
  );
}
