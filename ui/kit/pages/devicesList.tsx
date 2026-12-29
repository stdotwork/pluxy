import { type Choice, Search, SegmentedControl } from "../base";
import { Kept } from "../kept";
import { usePrivacy } from "../privacy";
import { strings } from "../strings";
import { COMPUTER_FILTERS, type Computer, type ComputerFilter, needsUpdate, passes } from "./computers";
import { accessSummary } from "./deviceAccess";
import { ComputerTags, failedText, Problem, requestCount, StateLine, Tools } from "./devicesMap";
import { Hours } from "./hourly";

const t = strings("devicesList", {
  title: "All computers",
  show: "Show",
  all: "All",
  online: "Online",
  offline: "Offline",
  connecting: "Connecting",
  unknown: "Unknown",
  never: "Not connected yet",
  attention: "Needs attention",
  routing: "Routing pending",
  waiting: "Waiting for a routing report",
  applying: "Applying routing…",
  failed: "Computers with failures",
  incomplete: "Only computers with request history can appear here.",
  unavailable: "Request history unavailable.",
  find: "Find a computer or group",
  allAccounts: "All shared accounts",
  none: "No computer matches.",
  showAll: "Show all",
  active: "{count} running",
  running: "Running now",
  old: "Older pluxy",
  version: "pluxy {version}",
});

export function ComputerList(props: {
  computers: readonly Computer[];
  filter: ComputerFilter;
  find: string;
  pick?: string;
  show: (change: { filter?: ComputerFilter; find?: string }) => void;
  onPick: (id: string | undefined) => void;
}) {
  const { computers, find } = props;
  const stale = computers.every((c) => c.state === "unknown");
  const filter = stale && props.filter !== "failed" ? "all" : props.filter;
  const privacy = usePrivacy();
  const matches = computers.filter((c) => passes(c, "all", find, privacy));
  const rows = matches.filter((c) => passes(c, filter));
  const unavailable = matches.length > 0 && !matches.some((c) => c.traffic);
  const top = Math.max(1, ...computers.flatMap((c) => c.traffic?.hourly ?? []));
  const choices = COMPUTER_FILTERS.filter(
    (value) =>
      value === "all" ||
      value === "failed" ||
      (!stale &&
        (value === filter ||
          value === "online" ||
          value === "offline" ||
          value === "attention" ||
          computers.some((c) => passes(c, value)))),
  ).map(
    (value): Choice<ComputerFilter> => ({
      value,
      label: `${t(value)} ${value === "failed" && unavailable ? "—" : matches.filter((c) => passes(c, value)).length}`,
    }),
  );
  return (
    <section class="dlist" aria-label={t("title")} data-part="devices-list">
      <header class="dlist-head">
        <h2 tabIndex={-1}>{t("title")}</h2>
        <SegmentedControl
          label={t("show")}
          choices={choices}
          value={filter}
          onChange={(next) => props.show({ filter: next })}
        />
        <Search label={t("find")} value={find} onInput={(next) => props.show({ find: next })} />
      </header>
      {filter === "failed" && !unavailable && matches.some((c) => !c.traffic) && (
        <p class="dnet-caption">{t("incomplete")}</p>
      )}
      {rows.length === 0 ? (
        <p class="dlist-none">
          {t(filter === "failed" && unavailable ? "unavailable" : "none")}{" "}
          <button type="button" class="link" onClick={() => props.show({ filter: "all", find: "" })}>
            {t("showAll")}
          </button>
        </p>
      ) : (
        <ul class="dlist-rows">
          {rows.map((c) => {
            const hourly = c.traffic?.hourly;
            const running = c.traffic?.running.length ?? 0;
            const group = c.device?.group;
            const access =
              c.device && c.problem?.kind !== "noAccounts"
                ? (accessSummary(c.device.limited_to) ?? t("allAccounts"))
                : undefined;
            return (
              <li key={c.id}>
                <button
                  type="button"
                  class="dlist-row"
                  data-state={c.state}
                  data-computer={c.id}
                  aria-pressed={c.id === props.pick}
                  onClick={() => props.onPick(c.id === props.pick ? undefined : c.id)}
                  onKeyDown={(e) => {
                    if (e.key !== "Escape" || !props.pick || e.defaultPrevented) return;
                    e.preventDefault();
                    props.onPick(undefined);
                  }}
                >
                  <span class="dnet-state" />
                  <span class="dlist-identity">
                    <span class="dlist-name">
                      <strong>{c.shown}</strong>
                      <ComputerTags computer={c} />
                    </span>
                    {(group || access) && (
                      <span class="dlist-access">
                        {[group && privacy.id(group), access].filter(Boolean).join(" · ")}
                      </span>
                    )}
                  </span>
                  <span class="dlist-status">
                    <span class="dnet-muted">
                      <Kept by={[c.state, c.since, c.isHome]}>{() => <StateLine computer={c} />}</Kept>
                    </span>
                    {c.routing?.pending && <span class="dnet-muted">{t(c.routing.state)}</span>}
                    {c.routing?.issue && <span class="dnet-problem">{c.routing.issue}</span>}
                    {c.problem ? (
                      <Problem computer={c} />
                    ) : running > 0 ? (
                      <span class="dnet-running">{t("active", { count: running })}</span>
                    ) : null}
                    {needsUpdate(c) && <span class="dnet-problem">{t("old")}</span>}
                  </span>
                  <span class="dlist-tools">
                    <Tools computer={c} />
                  </span>
                  <span class="dlist-version">{c.version && t("version", { version: c.version })}</span>
                  {hourly ? (
                    <Kept by={[top, ...hourly]}>{() => <Hours hourly={hourly} top={top} />}</Kept>
                  ) : (
                    <span class="dnet-hours" />
                  )}
                  <span class="dlist-count">
                    {c.traffic && (
                      <>
                        <strong>{requestCount(c.traffic.requests)}</strong>
                        <span class="device-failed">{failedText(c)}</span>
                      </>
                    )}
                  </span>
                </button>
              </li>
            );
          })}
        </ul>
      )}
    </section>
  );
}
