import { useState } from "preact/hooks";
import type { Account, UsageGroup } from "../api";
import { Button, Meter } from "../base";
import { leftPercent, missedReading, useNow, windowName } from "../parts";
import { quotaPace } from "../parts/pace";
import { strings } from "../strings";
import type { Loaded } from "../ui";
import { accountsHash } from "./accounts.helpers";
import { KindMark, type NameOf } from "./usageNames";

const t = strings("usage.pace", {
  more: "Show all {count} limits",
  less: "Show fewer",
  title: "Will it last until reset?",
  help: "Estimates based on each account’s recent pace across all tools.",
  stale: "Couldn’t refresh accounts. These estimates use earlier readings.",
});

export function UsagePace(props: {
  accounts: Loaded<{ accounts: Account[] }>;
  groups: UsageGroup[];
  nameOf: NameOf;
}) {
  const now = useNow();
  const [expanded, setExpanded] = useState(false);
  const used = new Set(props.groups.map((g) => g.name));
  const rows = (props.accounts.data?.accounts ?? [])
    .flatMap((a) => {
      if (!used.has(a.id) || missedReading(a)) return [];
      return (a.quota?.quota.limits ?? []).flatMap((limit) => {
        const pace = quotaPace(a, limit, now);
        return pace ? [{ a, limit, pace }] : [];
      });
    })
    .sort((a, b) => Number(b.pace.short) - Number(a.pace.short) || a.pace.end - b.pace.end);
  const visible = expanded ? rows : rows.slice(0, 4);
  if (!rows.length) return null;
  return (
    <section class="usage-card" data-part="usage-pace">
      <header>
        <h2>{t("title")}</h2>
        <p>{t(props.accounts.phase === "failed" ? "stale" : "help")}</p>
      </header>
      <ul class="usage-paid-rows usage-pace">
        {visible.map(({ a, limit, pace }) => {
          const name = props.nameOf("account", a.id, a.label);
          return (
            <li key={JSON.stringify([a.id, limit.id])}>
              <a href={accountsHash({ sort: "order", pick: a.id })}>
                <KindMark by="account" id={a.id} name={name} provider={a.extension} />
                <span class="usage-mover-name">
                  <strong>{name}</strong>
                  <span>{windowName(limit)}</span>
                </span>
                <Meter stacked left={leftPercent(limit)} resetsAt={pace.reset} now={now} />
                <span class="quota-pace" data-short={pace.short || undefined}>
                  {pace.outlook}
                </span>
              </a>
            </li>
          );
        })}
      </ul>
      {rows.length > 4 && (
        <div>
          <Button size="small" variant="ghost" onClick={() => setExpanded(!expanded)}>
            {expanded ? t("less") : t("more", { count: rows.length })}
          </Button>
        </div>
      )}
    </section>
  );
}
