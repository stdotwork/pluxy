import { useEffect, useState } from "preact/hooks";
import type { ActiveRequest, ClientKey, Package, UsageEvent } from "../api";
import { Icon } from "../icons";
import { ProviderMark, requestSource, timeTaken } from "../parts";
import { usePrivacy } from "../privacy";
import { strings } from "../strings";
import { formatTime, fullTime, parseTime } from "../time";
import { ToolMark } from "./tools";

const t = strings("requests.running", {
  heading: "Running",
  running: "Running",
  seconds: "{count} s",
});

export const slug = (name: string) =>
  name
    .trim()
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-|-$/g, "");

export function SourceMark(props: {
  event: Pick<UsageEvent, "key_id" | "label">;
  keys?: ClientKey[];
  name: string;
  kind: "key" | "package";
}) {
  const p = usePrivacy();
  const e = props.event;
  if (props.kind === "package") {
    return (
      <span class="req-mark" data-mark="package" aria-hidden="true">
        <Icon name="extensions" size={12} />
      </span>
    );
  }
  const labelled = !!(e.label?.trim() || props.keys?.find((k) => k.id === e.key_id)?.label?.trim());
  if (!labelled || p.on) {
    return (
      <span class="req-mark" data-mark="key" aria-hidden="true">
        <Icon name="key" size={12} />
      </span>
    );
  }
  return (
    <span class="req-mark" data-mark="tool">
      <ToolMark id={slug(props.name)} name={props.name} />
    </span>
  );
}

export function runningFor(startedAt: number, now: number): string {
  const seconds = Math.max(0, Math.floor((now - startedAt) / 1_000));
  return seconds < 60 ? t("seconds", { count: seconds }) : timeTaken(seconds * 1_000);
}

export function useSeconds() {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    const timer = setInterval(() => setNow(Date.now()), 1_000);
    return () => clearInterval(timer);
  }, []);
  return now;
}

export function RunningRows(props: {
  requests: ActiveRequest[];
  name: (account: string, stored?: string) => string;
  keys?: ClientKey[];
  packages?: Package[];
  priced: boolean;
}) {
  const p = usePrivacy();
  const now = useSeconds();
  const newest = [...props.requests].sort((a, b) => b.started_at.localeCompare(a.started_at));
  return (
    <>
      <tbody class="activity-day">
        <tr class="activity-day-row">
          <th scope="colgroup" colSpan={props.priced ? 5 : 4}>
            <div class="activity-day-line">
              <h2 class="activity-day-heading">{t("heading")}</h2>
              <span class="activity-day-meta">{newest.length.toLocaleString()}</span>
            </div>
          </th>
        </tr>
      </tbody>
      {newest.map((r) => {
        const started = parseTime(r.started_at);
        const model = p.text(r.model);
        const source = requestSource({ event: r, keys: props.keys, packages: props.packages, mask: p.id });
        const account = r.account ? props.name(r.account, r.account_name) : undefined;
        return (
          <tbody class="activity-request" key={r.id} data-part="request-running">
            <tr class="req-row" data-running="">
              <td class="req-time-cell">
                <span class="req-started">
                  <span class="req-status">
                    <span class="req-dot" role="img" aria-label={t("running")} />
                  </span>
                  <time
                    class="req-time"
                    dateTime={r.started_at}
                    title={started ? fullTime(started) : r.started_at}
                  >
                    {started ? formatTime(started, "clockSeconds") : r.started_at}
                  </time>
                </span>
              </td>
              <td class="req-what">
                <span class="req-from">
                  {source && (
                    <>
                      <SourceMark event={r} keys={props.keys} name={source.name} kind={source.kind} />
                      <span class="req-source" title={source.name}>
                        {source.name}
                      </span>
                      <span class="req-arrow" aria-hidden="true">
                        <Icon name="chevron" size={12} />
                      </span>
                    </>
                  )}
                </span>
                <span class="req-model" title={model}>
                  {model}
                </span>
                {account && (
                  <span class="req-line req-sub">
                    <ProviderMark extension={r.provider} size="small" />
                    <span class="req-account-name" title={account}>
                      {account}
                    </span>
                  </span>
                )}
              </td>
              <td class="num req-taken">{started && runningFor(started.getTime(), now)}</td>
              <td class="num req-tokens" />
              {props.priced && <td class="num req-cost" />}
            </tr>
          </tbody>
        );
      })}
    </>
  );
}
