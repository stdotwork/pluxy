import { type Choice, Search, SegmentedControl } from "../base";
import { Icon } from "../icons";
import { strings } from "../strings";
import { COMPUTER_FILTERS, type Computer, type ComputerFilter, passes } from "./computers";
import { count, HereTag, Hours, problemText, StateLine, Tools } from "./devicesMap";

const t = strings("devicesList", {
  title: "All computers",
  show: "Show",
  all: "All",
  online: "Online",
  offline: "Offline",
  attention: "Needs attention",
  find: "Find a computer",
  none: "No computer matches.",
  showAll: "Show all",
  running: "{count} running",
  day: "in 24 h",
  version: "pluxy {version}",
  home: "Home",
});

export function ComputerList(props: {
  computers: readonly Computer[];
  filter: ComputerFilter;
  find: string;
  pick?: string;
  show: (change: { filter?: ComputerFilter; find?: string }) => void;
  onPick: (id: string | undefined) => void;
}) {
  const { computers, filter, find } = props;
  const rows = computers.filter((c) => passes(c, filter, find));
  const top = Math.max(1, ...computers.flatMap((c) => c.traffic?.hourly ?? []));
  const choices = COMPUTER_FILTERS.map(
    (value): Choice<ComputerFilter> => ({
      value,
      label: `${t(value)} ${computers.filter((c) => passes(c, value)).length}`,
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
      {rows.length === 0 ? (
        <p class="dlist-none">
          {t("none")}{" "}
          <button type="button" class="link" onClick={() => props.show({ filter: "all", find: "" })}>
            {t("showAll")}
          </button>
        </p>
      ) : (
        <ul class="dlist-rows">
          {rows.map((c) => {
            const running = c.traffic?.running.length ?? 0;
            const problem = problemText(c);
            return (
              <li key={c.id}>
                <button
                  type="button"
                  class="dlist-row"
                  data-state={c.state}
                  aria-pressed={c.id === props.pick}
                  onClick={() => props.onPick(c.id === props.pick ? undefined : c.id)}
                >
                  <span class="dnet-state" />
                  <span class="dlist-name">
                    <strong>{c.shown}</strong>
                    {c.isHome && <span class="dnet-tag">{t("home")}</span>}
                    {c.here && !c.isHome && <HereTag />}
                  </span>
                  <span class="dlist-status">
                    {problem ? (
                      <span class="dnet-problem">
                        <Icon name="alert" size={13} />
                        <span>{problem}</span>
                      </span>
                    ) : running > 0 ? (
                      <span class="dnet-running">{t("running", { count: running })}</span>
                    ) : (
                      <span class="dnet-muted">
                        <StateLine computer={c} />
                      </span>
                    )}
                  </span>
                  <span class="dlist-tools">
                    <Tools computer={c} />
                  </span>
                  <span class="dlist-version" data-old={c.outdated ? "" : undefined}>
                    {c.version && t("version", { version: c.version })}
                  </span>
                  {c.traffic ? <Hours hourly={c.traffic.hourly} top={top} /> : <span />}
                  <span class="dlist-count">
                    {c.traffic && (
                      <>
                        <strong>{count(c.traffic.requests)}</strong>{" "}
                        <span class="dnet-muted">{t("day")}</span>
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
