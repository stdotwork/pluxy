import type { Device, UsageSummary } from "../api";
import { Icon } from "../icons";
import { usePrivacy } from "../privacy";
import { strings } from "../strings";
import { isComputerId, useComputerList } from "./accountComputers";
import { shortCount } from "./activity";
import { activityComputerNames } from "./computers";
import { remainderOf } from "./usageBreakdown";
import { offlineBefore, useLocalComputer } from "./usageComputers";
import { restName } from "./usageNames";

const t = strings("accountComputerUsage", {
  title: "Requests by computer",
  delay: "Offline computers may have requests to report, even if they aren’t listed here.",
  offline: "Offline",
  gone: "No longer linked",
  requests: { one: "1 request", other: "{n} requests" },
  tokens: { one: "1 token", other: "{n} tokens" },
  unknown: "Computer {id}",
});

export function AccountComputerUsage({
  account,
  usage,
  devices,
}: {
  account: string;
  usage: UsageSummary;
  devices?: Device[];
}) {
  const privacy = usePrivacy();
  const rows = usage.devices?.filter((g) => g.total_requests > 0) ?? [];
  const local = rows.length ? remainderOf(usage, rows) : undefined;
  const here = useLocalComputer(!!local);
  const names = activityComputerNames(
    devices,
    privacy.on ? rows.filter((g) => isComputerId(g.name)) : rows,
    privacy,
  );
  if (local) rows.push(local);
  rows.sort((a, b) => b.total_requests - a.total_requests);
  const list = useComputerList(
    "used",
    rows.map((g) => g.name),
  );
  const top = rows[0];
  if (!top) return null;
  const known = new Set(devices?.map((d) => d.id));
  const offline = new Set(offlineBefore(devices ?? []).map((d) => d.id));
  const status = (id: string) => {
    if (!id || !devices) return;
    if (!known.has(id)) return t("gone");
    if (offline.has(id)) return t("offline");
  };
  return (
    <section ref={list.ref} tabIndex={-1} class="account-computer-usage" aria-label={t("title")}>
      <strong>{t("title")}</strong>
      {offline.size > 0 && <p class="dpane-quiet">{t("delay")}</p>}
      <ul>
        {rows.slice(0, list.limit).map((g) => {
          const id = g.name && privacy.on && !isComputerId(g.name) ? undefined : g.name || here;
          const name = !g.name
            ? restName("device")
            : !known.has(g.name) && !g.label
              ? t("unknown", { id: privacy.id(g.name.slice(0, 6)) })
              : (names.get(g.name) ?? privacy.id(g.label || g.name));
          const state = status(g.name);
          const requests = g.total_requests;
          const tokens = g.tokens?.total_tokens;
          return (
            <li key={g.name}>
              <a
                href={id ? `#/usage?${new URLSearchParams({ account, device: id })}` : undefined}
                tabIndex={id ? undefined : -1}
                onClick={id ? () => list.leave(g.name) : undefined}
              >
                <span class="account-usage-name">
                  <span>{name}</span>
                  {state && <span class="dpane-quiet">{state}</span>}
                </span>
                <span class="account-usage-volume">
                  <span class="account-usage-count">
                    {t("requests", { count: requests, n: requests.toLocaleString() })}
                  </span>
                  {tokens !== undefined && tokens > 0 && (
                    <span class="dpane-quiet account-usage-count" title={tokens.toLocaleString()}>
                      {t("tokens", { count: tokens, n: shortCount(tokens) })}
                    </span>
                  )}
                </span>
                {id && <Icon name="chevron" size={13} />}
                <span class="usage-bar" aria-hidden="true">
                  <i style={{ width: `${(requests / top.total_requests) * 100}%` }} />
                </span>
              </a>
            </li>
          );
        })}
      </ul>
      {list.more}
    </section>
  );
}
