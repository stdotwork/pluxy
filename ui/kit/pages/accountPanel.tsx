import { useEffect, useRef, useState } from "preact/hooks";
import type { Account, Device, QuotaLimit, UsageGroup } from "../api";
import { LinkButton, PlanPill } from "../base";
import { HistoryLine } from "../charts";
import { Icon } from "../icons";
import {
  accountHref,
  forgetWindow,
  keepWindow,
  Placeholder,
  ProviderMark,
  type RunFix,
  StateWord,
  type Windows,
  windowName,
  windowsGeneration,
} from "../parts";
import { money } from "../parts/cost";
import { quotaPace } from "../parts/pace";
import { accountIdentities, usePrivacy } from "../privacy";
import { strings } from "../strings";
import { clockText } from "../time";
import { Button, useKit, useLoad } from "../ui";
import { AccountComputers, ManagedOnHome, useAccountNetwork } from "./accountComputers";
import { AccountComputerUsage } from "./accountComputerUsage";
import {
  accountWeekStart,
  DAY_MS,
  historySpan,
  limitHistory,
  usageQuery,
  weekBars,
} from "./accountPanel.helpers";
import { Callout, kindIcon, kindLine, LimitList } from "./accountParts";
import type { Line } from "./accounts.helpers";
import type { TestState } from "./accountTest";
import { clientNames, ModelRate } from "./accountTools";
import { Panel, Section } from "./detailPane";
import { count, Hours } from "./hourly";
import { slug } from "./requestsRunning";
import { PanelActions, QuotaButton, type RowActionSet, RowTest } from "./rowActions";
import { ToolMark } from "./toolMark";
import { WhoMayUse, whoTitle } from "./whoMayUse";
import { canRule, ruleOf } from "./whoMayUse.helpers";

const TOOLS_SHOWN = 5;
const MODELS_SHOWN = 6;
const REREAD_MS = 60_000;

const t = strings("accountPanel", {
  back: "Back to the list",
  quota: "Quota",
  day: "Last 24 hours",
  week: "Last 7 days",
  now: "now",
  readAt: "{left} left · {time}",
  history: "{name} over the last {span}: from {first} to {last} left, lowest {least}.",
  spanDay: "24 hours",
  spanWeek: "7 days",
  used: "What used it",
  requests: { one: "{count} request in 7 days", other: "{count} requests in 7 days" },
  spent: "{requests} · ≈ {cost}",
  noRequests: "No requests in the last 7 days.",
  usedFailed: "Could not read what used it.",
  tryAgain: "Try again",
  bars: "Requests over the last 7 days in 6-hour blocks. The first and last may be shorter. The busiest block had {most}.",
  otherKey: "Another key",
  tools: "Tools",
  usedModels: "Models",
  seeRequests: "See its requests",
  seeUsage: "See its usage",
  models: "Models it serves",
  noModels: "It serves no models. Check its settings.",
  modelsFailed: "Could not read its models.",
  more: "Show all {count}",
  noKey: "Sent without a tool's key",
  order: "Its place in the order",
  change: "Change the order",
  full: "All settings",
});

function useAgain(reload: () => void, version: string) {
  const seen = useRef(version);
  useEffect(() => {
    if (seen.current === version) return;
    seen.current = version;
    reload();
  }, [version, reload]);
}

function LimitHistory(props: {
  limit: QuotaLimit;
  readings: Parameters<typeof limitHistory>[0];
  now: number;
}) {
  const { limit, now } = props;
  const points = limitHistory(props.readings, limit, now);
  const first = points[0];
  const last = points.at(-1);
  if (!first || !last) return null;
  const span = historySpan(limit);
  const left = (value: number) => `${Math.round(value)}%`;
  return (
    <HistoryLine
      points={points}
      from={now - span}
      to={now}
      top={100}
      label={t("history", {
        name: windowName(limit),
        span: t(span === DAY_MS ? "spanDay" : "spanWeek"),
        first: left(first.value),
        last: left(last.value),
        least: left(Math.min(...points.map((p) => p.value))),
      })}
      start={t(span === DAY_MS ? "day" : "week")}
      end={t("now")}
      read={(p) => t("readAt", { left: left(p.value), time: clockText(p.at, now) })}
    />
  );
}

function byTool(keys: readonly UsageGroup[]): UsageGroup[] {
  const tools = new Map<string, UsageGroup>();
  for (const k of keys) {
    const label = k.label?.trim() ?? "";
    const had = tools.get(label);
    tools.set(label, had ? { ...had, total_requests: had.total_requests + k.total_requests } : k);
  }
  return [...tools.values()];
}

const ranked = (groups: readonly UsageGroup[]) =>
  groups
    .filter((g) => g.total_requests > 0)
    .sort((a, b) => b.total_requests - a.total_requests)
    .slice(0, TOOLS_SHOWN);

function Used(props: { account: Account; requests?: number; now: number; devices?: Device[] }) {
  const { api } = useKit();
  const p = usePrivacy();
  const { account: a, now } = props;
  const start = accountWeekStart(new Date(now));
  const usage = useLoad("usage", () => api.usage(usageQuery({ hourly: true, account: a.id })));
  useAgain(usage.reload, `${start.getTime()}/${props.requests}`);
  const ids = accountIdentities(a);
  const u = usage.data;
  const cost = u?.cost_usd;
  const total = u && u.total_requests > 0 ? t("requests", { count: u.total_requests }) : undefined;
  const bars = u?.bucket_seconds === 3600 ? weekBars(u.series ?? [], now) : [];
  const top = Math.max(0, ...bars);
  const keyless = u ? u.total_requests - u.keys.reduce((n, k) => n + k.total_requests, 0) : 0;
  return (
    <Section
      title={t("used")}
      end={
        total && (
          <span class="dpane-total">{cost ? t("spent", { requests: total, cost: money(cost) }) : total}</span>
        )
      }
    >
      {!u ? (
        usage.phase === "failed" ? (
          <p class="dpane-quiet" role="alert">
            {t("usedFailed")} <Button onClick={usage.reload}>{t("tryAgain")}</Button>
          </p>
        ) : (
          <Placeholder rows={3} />
        )
      ) : !total ? (
        <p class="dpane-quiet">{t("noRequests")}</p>
      ) : (
        <>
          {top > 0 && (
            <div class="dpane-hours" role="img" aria-label={t("bars", { most: top })}>
              <Hours hourly={bars} top={top} />
              <span class="dpane-axis" aria-hidden="true">
                <span>{clockText(start, now)}</span>
                <span>{t("now")}</span>
              </span>
            </div>
          )}
          <AccountComputerUsage account={a.id} usage={u} devices={props.devices} />
          <ul class="dpane-list" aria-label={t("tools")}>
            {ranked(byTool(u.keys)).map((k) => {
              const label = k.label?.trim();
              return (
                <li key={k.name}>
                  <span class="dnet-tool">
                    {label && !p.on ? (
                      <ToolMark id={slug(label)} name={label} />
                    ) : (
                      <Icon name="key" size={12} />
                    )}
                  </span>
                  <span class="dpane-main">{label ? p.id(label) : t("otherKey")}</span>
                  <span class="dpane-end">{count(k.total_requests)}</span>
                </li>
              );
            })}
            {keyless > 0 && (
              <li>
                <span class="dnet-tool">
                  <Icon name="off" size={12} />
                </span>
                <span class="dpane-main">{t("noKey")}</span>
                <span class="dpane-end">{count(keyless)}</span>
              </li>
            )}
          </ul>
          <ul class="dpane-list ap-used-models" aria-label={t("usedModels")}>
            {ranked(u.models).map((m) => (
              <li key={m.name}>
                <span class="dpane-main mono" title={p.text(m.name, ids)}>
                  {p.text(m.name, ids)}
                </span>
                <span class="dpane-end">{count(m.total_requests)}</span>
              </li>
            ))}
          </ul>
        </>
      )}
      {total && (
        <p class="dpane-links">
          <a href={`#/requests?account=${encodeURIComponent(a.id)}`}>
            {t("seeRequests")}
            <Icon name="arrowUpRight" size={13} />
          </a>
          <a href={`#/usage?account=${encodeURIComponent(a.id)}`}>
            {t("seeUsage")}
            <Icon name="arrowUpRight" size={13} />
          </a>
        </p>
      )}
    </Section>
  );
}

function Models(props: { account: Account }) {
  const { api } = useKit();
  const p = usePrivacy();
  const a = props.account;
  const models = useLoad("accountModels", () => api.accountModels(a.id));
  useAgain(models.reload, `${a.version ?? ""}/${a.updated_at ?? ""}`);
  const [all, setAll] = useState(false);
  const ids = accountIdentities(a);
  const served = (models.data?.models ?? []).filter((m) => !m.excluded);
  const names = clientNames(served);
  const shown = all ? names : names.slice(0, MODELS_SHOWN);
  return (
    <Section title={t("models")} end={names.length > 0 && <span class="dpane-total">{names.length}</span>}>
      {!models.data ? (
        models.phase === "failed" ? (
          <p class="dpane-quiet" role="alert">
            {t("modelsFailed")} <Button onClick={models.reload}>{t("tryAgain")}</Button>
          </p>
        ) : (
          <Placeholder rows={2} />
        )
      ) : names.length === 0 ? (
        <p class="dpane-quiet">{t("noModels")}</p>
      ) : (
        <>
          <ul class="ap-models">
            {shown.map(({ name, members }) => (
              <li key={name}>
                <span class="mono">{p.text(name, ids)}</span>
                <ModelRate models={served} members={members} />
              </li>
            ))}
          </ul>
          {names.length > shown.length && (
            <p class="dpane-links">
              <button type="button" class="link" onClick={() => setAll(true)}>
                {t("more", { count: names.length })}
              </button>
            </p>
          )}
        </>
      )}
    </Section>
  );
}

export function AccountPanel(props: {
  line: Line;
  model?: string;
  quota?: Windows;
  now: number;
  requests?: number;
  test?: TestState;
  actions: RowActionSet;
  run: RunFix;
  reread: () => void;
  close: () => void;
}) {
  const { api } = useKit();
  const p = usePrivacy();
  const { line, now, quota: w } = props;
  const { account: a, status: s } = line;
  const ids = [...accountIdentities(a), a.id];
  const cached = windowsGeneration(a.id);
  const read = useLoad("quotaHistory", () => api.quotaHistory(a.id, "7d"));
  useAgain(read.reload, String(Math.floor((w?.at ?? 0) / REREAD_MS)));
  const network = useAccountNetwork(a);
  const broken = s.kind === "unreadable";
  return (
    <Panel
      name={line.name}
      back={t("back")}
      close={props.close}
      head={
        <>
          <h2>
            <ProviderMark extension={a.extension} size="small" named />
            <span>{line.name}</span>
          </h2>
          <p class="dpane-state">
            <StateWord status={s} turn={line.turn} model={props.model} ids={ids} />
            {line.plan && <PlanPill name={line.plan.name} step={line.plan.step} about={line.plan.about} />}
          </p>
          <p class="dpane-state">
            <Icon name={kindIcon(a)} size={13} />
            <span>{kindLine(a)}</span>
          </p>
          {!p.on && !!a.tags?.length && <p class="dpane-state">{a.tags.join(" · ")}</p>}
          {a.source === "home" && <ManagedOnHome data={network.link} compact />}
        </>
      }
    >
      {s.kind !== "off" && <Callout account={a} status={s} name={line.name} ids={ids} run={props.run} />}
      {s.kind === "kept_aside" && s.sentence && (
        <p class="dpane-quiet">
          {p.text(s.sentence, ids)} <a href="#/routing">{t("change")}</a>
        </p>
      )}
      <div class="ap-acts">
        <PanelActions account={a} name={line.name} actions={props.actions} />
        <RowTest state={props.test} mask={(text) => p.text(text, ids)} />
      </div>
      {a.source !== "home" && <AccountComputers account={a} read={network} compact />}
      {!broken && (
        <>
          {w && (
            <Section
              title={t("quota")}
              end={<QuotaButton account={a} name={line.name} actions={props.actions} />}
            >
              <LimitList
                w={w}
                name={line.name}
                account={a}
                exhausted={s.condition.kind === "exhausted"}
                ids={ids}
                now={now}
                after={(l) => {
                  const pace = w.missed ? undefined : quotaPace(a, l, now);
                  return (
                    <>
                      {pace && (
                        <span class="quota-pace" data-short={pace.short || undefined}>
                          {pace.estimate}
                        </span>
                      )}
                      <LimitHistory limit={l} readings={read.data?.readings} now={now} />
                    </>
                  );
                }}
                resetDone={(quota) => {
                  if (cached !== windowsGeneration(a.id)) return;
                  if (quota) keepWindow(a.id, { status: 200, body: quota });
                  else forgetWindow(a.id);
                  props.reread();
                }}
              />
            </Section>
          )}
          <Used devices={network.sharing?.devices} account={a} requests={props.requests} now={now} />
          {!a.disabled && <Models account={a} />}
          {!a.quota_only && (canRule(a) || ruleOf(a).kind !== "every") && (
            <Section title={whoTitle()}>
              <WhoMayUse account={a} onChanged={props.reread} />
            </Section>
          )}
        </>
      )}
      <footer class="dpane-foot ap-foot">
        <a class="ap-order" href="#/routing">
          {t("order")}
        </a>
        <LinkButton href={accountHref(a.id)} size="small" icon="settings">
          {t("full")}
        </LinkButton>
      </footer>
    </Panel>
  );
}
