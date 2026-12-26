import { useState } from "preact/hooks";
import { type Account, type ClientKey, problem } from "../api";
import { Button, Select, StateChip } from "../base";
import { billingOf } from "../parts";
import { exactMoney } from "../parts/cost";
import { strings } from "../strings";
import { clockText } from "../time";
import { Notice, useKit, useLoad, usePoll } from "../ui";
import type { NameOf } from "./usageNames";

const t = strings("spending", {
  title: "Spend limits",
  add: "Add limit",
  edit: "Edit",
  remove: "Remove",
  save: "Save limit",
  cancel: "Cancel",
  account: "API account",
  key: "Client key",
  target: "Apply to",
  amount: "Limit in US dollars",
  period: "Reset",
  day: "Daily",
  month: "Monthly",
  action: "At the limit",
  warn: "Warn",
  stop: "Stop",
  stopped: "Stopped",
  warned: "Limit reached",
  helps: "Warn about estimated API costs or stop new paid requests. Limits reset at midnight UTC.",
  counts:
    "Stop reserves estimated costs first and refuses requests without a price. Actual charges can exceed estimates.",
  delivery: "Choose how to get alerts",
  currency: "USD",
  used: "{cost} of {limit}",
  reserved: "{amount} reserved",
  resets: "Resets {when}",
  empty: "No API accounts or client keys yet.",
  read: "Could not read spend limits.",
  retry: "Try again",
  duplicate: "This limit already exists. Edit it below.",
});

interface Limit {
  by: "account" | "key";
  id: string;
  usd: number;
  period: "day" | "month";
  action: "warn" | "stop";
}
interface Rule extends Limit {
  spent: number;
  reserved?: number;
  reset: string;
}
interface Settings {
  revision: number;
  limits: Rule[];
}
const idOf = (r: Pick<Limit, "by" | "id">) => JSON.stringify([r.by, r.id]);
const ruleID = (r: Limit) => JSON.stringify([r.by, r.id, r.period]);
function setting({ by, id, usd, period, action }: Limit): Limit {
  return { by, id, usd, period, action };
}

export function Spending(props: { accounts?: Account[]; keys?: ClientKey[]; nameOf: NameOf }) {
  const { host, unauthorized } = useKit();
  const read = useLoad("spending", () => host.call<Settings>("GET", "/spending"));
  const [draft, setDraft] = useState<{ source?: string; limit: Limit; revision: number }>();
  const [error, setError] = useState<string>();
  const [saving, setSaving] = useState(false);
  usePoll(read.reload, 30000, !draft && !saving);
  const data = read.data;
  if (!data)
    return read.phase === "failed" ? (
      <Notice tone="danger">
        {t("read")} <Button onClick={read.reload}>{t("retry")}</Button>
      </Notice>
    ) : null;
  const targets: Pick<Limit, "by" | "id">[] = [
    ...(props.accounts ?? [])
      .filter((a) => billingOf(a) === "paid" || a.spend_paid_usage)
      .map((a) => ({ by: "account" as const, id: a.id })),
    ...(props.keys ?? []).map((k) => ({ by: "key" as const, id: k.id })),
  ];
  const first = targets[0];
  const name = (r: Pick<Limit, "by" | "id">) => props.nameOf(r.by, r.id);
  const edit = (rule?: Rule) => {
    setError(undefined);
    const limit: Limit | undefined = rule
      ? setting(rule)
      : first
        ? { ...first, period: "day", action: "warn", usd: 10 }
        : undefined;
    if (!limit) return;
    setDraft({ limit, source: rule && ruleID(rule), revision: data.revision });
  };
  const change = (patch: Partial<Limit>) => {
    if (draft) setDraft({ ...draft, limit: { ...draft.limit, ...patch } });
  };
  const save = async (source?: string, rule?: Limit) => {
    if (saving) return;
    const limits = data.limits.filter((l) => ruleID(l) !== source).map(setting);
    if (rule) {
      if (limits.some((l) => ruleID(l) === ruleID(rule))) {
        setError(t("duplicate"));
        return;
      }
      limits.push(rule);
    }
    setSaving(true);
    setError(undefined);
    const r = await host.call("PUT", "/spending", { revision: draft?.revision ?? data.revision, limits });
    setSaving(false);
    if (r.status === 401) return unauthorized();
    const why = problem(r);
    if (why) {
      setError(why);
      return;
    }
    setDraft(undefined);
    read.reload();
  };
  const limit = draft?.limit;
  return (
    <section class="usage-card" data-part="spending">
      <header>
        <h2>{t("title")}</h2>
        <Button icon="plus" size="small" onClick={() => edit()} disabled={!!draft || !first || saving}>
          {t("add")}
        </Button>
      </header>
      <p class="usage-quiet">
        {first || data.limits.length ? t("helps") : t("empty")}{" "}
        <a href="#/settings/alerts">{t("delivery")}</a>
      </p>
      {limit && (
        <form
          class="spend-edit"
          onSubmit={(e) => {
            e.preventDefault();
            void save(draft?.source, { ...limit, usd: Number(new FormData(e.currentTarget).get("usd")) });
          }}
        >
          <Select
            label={t("target")}
            value={idOf(limit)}
            options={targets.map((target) => ({
              value: idOf(target),
              label: `${t(target.by)} · ${name(target)}`,
            }))}
            onChange={(value) => {
              const target = targets.find((v) => idOf(v) === value);
              if (target) change(target);
            }}
          />
          <label class="spend-amount">
            {t("currency")}{" "}
            <input
              aria-label={t("amount")}
              type="number"
              min="0.01"
              max="1000000"
              step="0.01"
              required
              data-slot="input"
              name="usd"
              defaultValue={limit.usd}
            />
          </label>
          <Select<Limit["period"]>
            label={t("period")}
            value={limit.period}
            options={[
              { value: "day", label: t("day") },
              { value: "month", label: t("month") },
            ]}
            onChange={(period) => change({ period })}
          />
          <Select<Limit["action"]>
            label={t("action")}
            value={limit.action}
            options={[
              { value: "warn", label: t("warn") },
              { value: "stop", label: t("stop") },
            ]}
            onChange={(action) => change({ action })}
          />
          <p class="usage-quiet">{t("counts")}</p>
          <div class="actions">
            <Button size="small" variant="primary" type="submit" busy={saving}>
              {t("save")}
            </Button>
            <Button
              size="small"
              variant="ghost"
              disabled={saving}
              onClick={() => {
                setDraft(undefined);
                setError(undefined);
              }}
            >
              {t("cancel")}
            </Button>
          </div>
        </form>
      )}
      {error && <Notice tone="danger">{error}</Notice>}
      {data.limits.map((r) => (
        <div class="spend-line" key={ruleID(r)}>
          <span class="usage-mover-name">
            <strong>{name(r)}</strong>
            <span>
              {t(r.by)} · {t(r.period)} · {t(r.action)}
            </span>
          </span>
          <span class="usage-mover-name">
            <strong>{t("used", { cost: exactMoney(r.spent), limit: exactMoney(r.usd) })}</strong>
            {!!r.reserved && <span>{t("reserved", { amount: exactMoney(r.reserved) })}</span>}
            <span>{t("resets", { when: clockText(Date.parse(r.reset), Date.now()) })}</span>
          </span>
          {r.spent >= r.usd && (
            <StateChip tone="warn">{t(r.action === "stop" ? "stopped" : "warned")}</StateChip>
          )}
          <div class="actions">
            <Button size="small" disabled={!!draft || saving} onClick={() => edit(r)}>
              {t("edit")}
            </Button>
            <Button size="small" disabled={!!draft || saving} variant="ghost" onClick={() => save(ruleID(r))}>
              {t("remove")}
            </Button>
          </div>
        </div>
      ))}
    </section>
  );
}
