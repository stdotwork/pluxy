import type { SetupClient, UsageEvent } from "../api";
import { Spark, slotColour, toolSlug, useColourBook } from "../charts";
import { ProviderMark, providerName, ResultMark, requestHref } from "../parts";
import { usePrivacy } from "../privacy";
import { strings } from "../strings";
import { Time } from "../time";
import { useKit, useLoad } from "../ui";
import {
  ACTIVITY_QUERY,
  activityOf,
  answeringAccounts,
  type ToolActivity,
  useToolRequests,
} from "./toolActivity";

const t = strings("toolRow", {
  startsWith: "starts with {model}",
  answered: "{account} answered",
  failed: "Last request failed",
  quiet: "Nothing sent through pluxy yet. Send it a message, or press Test.",
  none: "Nothing sent yet",
  requests: "requests",
  request: "request",
  inDay: "in the last 24 hours",
  noneInDay: "No requests in the last 24 hours",
  chart: "{tool}: {count} requests in the last 24 hours, by hour",
  also: "Also answered by {names}",
  see: "See {tool}'s requests",
});

export const startsWithText = (model: string) => t("startsWith", { model });

const MARKS = 4;

export function LastAnswer(props: { tool: string; events?: readonly UsageEvent[] }) {
  const p = usePrivacy();
  if (!props.events) return null;
  const last = props.events[0];
  if (!last) return <p class="tool-last">{t("quiet")}</p>;
  const nameOf = (e: UsageEvent) =>
    e.account_name || e.account ? p.id(e.account_name || (e.account as string)) : providerName(e.provider);
  const others = answeringAccounts(props.events).filter((e) => e.account !== last.account);
  return (
    <p class="tool-last" data-part="tool-last" data-tone={last.failed ? "bad" : undefined}>
      {last.failed ? <ResultMark failed size={14} /> : <ProviderMark extension={last.provider ?? ""} />}
      <a href={requestHref(last.id)}>
        {last.failed ? t("failed") : t("answered", { account: nameOf(last) })}
      </a>
      <Time value={last.timestamp} />
      {others.length > 0 && (
        <span
          class="tool-last-others"
          role="img"
          aria-label={t("also", { names: others.map(nameOf).join(", ") })}
        >
          {others.slice(0, MARKS).map((e) => (
            <span key={e.account} title={nameOf(e)}>
              <ProviderMark extension={e.provider ?? ""} />
            </span>
          ))}
        </span>
      )}
    </p>
  );
}

export function ToolActivityChart(props: { tool: string; keyId?: string; activity?: ToolActivity }) {
  const book = useColourBook();
  const activity = props.activity;
  if (!activity) return <span class="tool-activity" />;
  const quiet = activity.day === 0;
  return (
    <a
      class="tool-activity"
      data-part="tool-activity"
      data-quiet={quiet ? "" : undefined}
      href={`#/requests?key=${encodeURIComponent(props.keyId ?? "")}`}
      title={t("see", { tool: props.tool })}
    >
      <Spark
        values={activity.hours}
        label={t("chart", { tool: props.tool, count: activity.day })}
        colour={slotColour(book.slotOf("tool", toolSlug(props.tool)))}
        height={28}
      />
      <span class="tool-activity-count" aria-hidden="true">
        {quiet ? (
          t("noneInDay")
        ) : (
          <>
            <strong class="num">{activity.day}</strong> {t(activity.day === 1 ? "request" : "requests")}{" "}
            <span class="tool-activity-when">{t("inDay")}</span>
          </>
        )}
      </span>
    </a>
  );
}

export function ToolPageActivity(props: { client: SetupClient }) {
  const { api } = useKit();
  const { client } = props;
  const usage = useLoad("usage", () => api.usage(ACTIVITY_QUERY));
  const requests = useToolRequests([client], usage.reload);
  return (
    <div class="tool-card tool-page-activity" data-part="tool-page-activity">
      <LastAnswer tool={client.name} events={client.key_id ? requests.get(client.key_id) : undefined} />
      <ToolActivityChart
        tool={client.name}
        keyId={client.key_id}
        activity={activityOf(usage.data, client.key_id, Date.now())}
      />
    </div>
  );
}
