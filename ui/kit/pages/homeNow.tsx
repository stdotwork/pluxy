import { useRef } from "preact/hooks";
import type { SetupClient } from "../api/setup";
import type { UsageEvent } from "../api/usageEvents";
import { DEVICES_ADDRESS } from "../homeLink";
import { Icon } from "../icons";
import { rich, strings } from "../strings";
import { clockText } from "../time";
import { type Counts, toolToConnect, type Verdict, type VerdictKind } from "./home.helpers";

const t = strings("home.now", {
  title: "Right now",
  running: { one: "1 request running", other: "{count} requests running" },
  idle: "Nothing is running",
  ready: { one: "{ready} of 1 account ready", other: "{ready} of {count} accounts ready" },
  back: "The next one is back {when}.",
  noTool: "No coding tool uses pluxy yet.",
  first: "Your first request went through. {account} answered it.",
  firstAny: "Your first request went through.",
  connect: "Connect {tool}",
  connectTool: "Connect a tool",
  linked: "Uses the accounts of {home}.",
});

const COUNTED: readonly VerdictKind[] = ["needs-you", "waiting", "provider-out", "nothing-serving"];

export function HomeNow(props: {
  verdict: Verdict;
  counts: Counts;
  firstBack?: number;
  home?: string;
  running: number;
  quiet: boolean;
  clients?: SetupClient[];
  newest?: UsageEvent;
  account: (id: string) => string;
  now: number;
}) {
  const { verdict, now } = props;
  const waited = useRef(false);
  if (props.quiet) waited.current = true;
  const first = waited.current && props.newest && !props.newest.failed ? props.newest : undefined;
  const { serving, waiting, needs } = props.counts;
  const headline = COUNTED.includes(verdict.kind)
    ? t("ready", { ready: serving, count: serving + waiting + needs })
    : verdict.headline;
  const tool = props.quiet && verdict.tone !== "bad" ? toolToConnect(props.clients ?? []) : undefined;
  return (
    <section class="home-now" data-part="home-now" aria-label={t("title")}>
      <p class="hn-verdict" data-tone={verdict.tone} data-verdict={verdict.kind}>
        <i aria-hidden="true" />
        <strong>{headline}</strong>
      </p>
      <p class="hn-note">
        {verdict.kind === "unchecked" && <span>{verdict.note}</span>}
        {props.firstBack !== undefined && props.firstBack > now && (
          <span>{t("back", { when: clockText(props.firstBack, now) })}</span>
        )}
        {props.home !== undefined && (
          <span>{rich(t("linked"), { home: <a href={DEVICES_ADDRESS}>{props.home}</a> })}</span>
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
        <span class="hn-lane" aria-hidden="true">
          <i />
        </span>
        {props.running > 0 ? t("running", { count: props.running }) : t("idle")}
        <Icon name="chevron" size={12} />
      </a>
    </section>
  );
}
