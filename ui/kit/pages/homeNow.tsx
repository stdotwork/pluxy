import type { ComponentChildren } from "preact";
import { useRef } from "preact/hooks";
import type { SetupClient } from "../api/setup";
import type { UsageEvent } from "../api/usageEvents";
import { Icon } from "../icons";
import { strings } from "../strings";
import { clockText } from "../time";
import { type Counts, toolToConnect, type Verdict } from "./home.helpers";

const t = strings("home.now", {
  title: "Right now",
  running: { one: "1 request running", other: "{count} requests running" },
  idle: "Nothing is running",
  quiet: "No running requests reported",
  ready: { one: "{ready} of 1 account ready", other: "{ready} of {count} accounts ready" },
  back: "{count} waiting · Next back {when}",
  waiting: "{count} waiting",
  readyHere: { one: "1 account ready here", other: "{count} accounts ready here" },
  readyCount: { one: "1 account ready", other: "{count} accounts ready" },
  noTool: "No coding tool uses pluxy yet.",
  first: "Your first request went through. {account} answered it.",
  firstAny: "Your first request went through.",
  connect: "Connect {tool}",
  connectTool: "Connect a tool",
});

export function HomeNow(props: {
  verdict: Verdict;
  linked: boolean;
  counts: Counts;
  firstBack?: number;
  computers: ComponentChildren;
  running: number;
  quiet: boolean;
  clients?: SetupClient[];
  onlyRequest?: UsageEvent;
  account: (id: string) => string;
  now: number;
}) {
  const { verdict, now } = props;
  const waited = useRef(false);
  if (props.quiet) waited.current = true;
  const first = waited.current && !props.onlyRequest?.failed ? props.onlyRequest : undefined;
  const { serving, waiting, needs } = props.counts;
  const available = serving > 0 && verdict.tone !== "bad" && verdict.kind !== "unchecked";
  const headline =
    available && waiting + needs > 0
      ? t("ready", { ready: serving, count: serving + waiting + needs })
      : verdict.kind === "serving" && (props.linked || serving !== props.counts.total)
        ? t(props.linked ? "readyHere" : "readyCount", { count: serving })
        : verdict.headline;
  const tool = props.quiet && verdict.tone !== "bad" ? toolToConnect(props.clients ?? []) : undefined;
  return (
    <section class="home-now" data-part="home-now" aria-label={t("title")}>
      {props.computers}
      <div class="hn-accounts">
        <p
          class="hn-verdict"
          role={verdict.tone === "bad" ? "alert" : undefined}
          data-part={verdict.tone === "bad" ? "home-status" : undefined}
          data-tone={verdict.tone}
          data-verdict={verdict.kind}
        >
          <i aria-hidden="true" />
          {available ? (
            <a href="#/accounts?show=serving">
              {headline}
              <Icon name="chevron" size={14} />
            </a>
          ) : (
            <strong>{headline}</strong>
          )}
        </p>
        <p class="hn-note">
          {(verdict.tone === "bad" || verdict.kind === "unchecked" || verdict.kind === "quota-only") && (
            <span>{verdict.note}</span>
          )}
          {waiting > 0 && verdict.tone !== "bad" && (
            <a href="#/accounts?show=waiting">
              {props.firstBack !== undefined && props.firstBack > now
                ? t("back", { count: waiting, when: clockText(props.firstBack, now) })
                : t("waiting", { count: waiting })}
            </a>
          )}
          {first && (
            <span class="hn-first" role="status">
              <Icon name="check" size={14} />
              {first.account ? t("first", { account: props.account(first.account) }) : t("firstAny")}
            </span>
          )}
          {tool && (
            <span>
              {t("noTool")}{" "}
              <a href="#/tools">{tool.name ? t("connect", { tool: tool.name }) : t("connectTool")}</a>
            </span>
          )}
        </p>
        <a class="hn-running" href="#/requests" data-live={props.running > 0 ? "" : undefined}>
          <Icon name="activity" size={14} />
          {props.running > 0 ? t("running", { count: props.running }) : t(props.computers ? "quiet" : "idle")}
          <Icon name="chevron" size={12} />
        </a>
      </div>
    </section>
  );
}
