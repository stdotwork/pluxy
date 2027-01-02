import { useLayoutEffect, useRef } from "preact/hooks";
import type { ClientKey } from "../api/config";
import type { Package } from "../api/packages";
import type { UsageEvent } from "../api/usageEvents";
import { Button, LinkButton, TraceId } from "../base";
import { extensionHref } from "../extensions/links";
import { Slot } from "../extensions/slot";
import { Icon } from "../icons";
import { traceLogAddress } from "../nav";
import { accountHref, ProviderMark, providerName, ResultMark, requestSource, timeTaken } from "../parts";
import { estimatedCost, exactMoney, noTokens, priceLine, requestCost } from "../parts/cost";
import { usePrivacy } from "../privacy";
import { failureWord } from "../states";
import { strings } from "../strings";
import { formatTime, fullTime, parseTime } from "../time";
import { Facts, useKit } from "../ui";
import { decisionOf, shortCount, type traceMode, whyOf } from "./activity";
import { devicesHash } from "./computers";
import { NoServeHelp } from "./requestNoServe";
import { lastMissingLog } from "./requestsVisit";
import { RequestTimeline } from "./requestTimeline";

const t = strings("requests.pane", {
  fromExtensions: "From extensions",
  details: "Details: {title}",
  closeDetails: "Close details",
  succeeded: "Succeeded",
  replyEmpty: "The assistant reply was empty.",
  replyReasoning: "The reply contained reasoning only, with no final answer.",
  tiles: "The request in figures",
  time: "Took",
  firstTokenAfter: "first words after {time}",
  firstShort: "first\u00a0token {time}",
  tokens: "Tokens",
  tokensTo: "{input} → {output}",
  tokensCached: "sent → received · {cached} from cache",
  tokensInOut: "sent → received",
  tokensCachedShort: "{cached} cached",
  tokensInOutShort: "in → out",
  cost: "Cost",
  estimated: "Estimated cost",
  reported: "Reported cost",
  unknownSource: "{kind} · source unknown",
  atRates: "At API prices",
  extra: "paid extra usage beyond the plan",
  unsupportedRate: "no rate for this service tier, media or tool",
  costSubscription: "at API prices, covered by your subscription",
  noPriceWhy: "pluxy knows no price for this model",
  noCost: "—",
  noCostWhy: "no tokens were used",
  costNotRecorded: "pluxy did not record a cost for this request",
  costChargedShort: "Paid per use",
  extraShort: "Extra usage",
  costSubscriptionShort: "subscription",
  noPriceShort: "price unknown",
  noCostShort: "no tokens",
  notRecordedShort: "not recorded",
  back: "Back to the list",
  when: "Time",
  from: "From {name}",
  fromKey: "From key {id}",
  local: "Ran on this pluxy server",
  fromPackage: "From {name}, an extension",
  upstreamModel: "Upstream model",
  modelUsed: "Model used",
  path: "API route",
  tokenDetail: "Tokens",
  tokenParts: "{input} sent, {output} received",
  tokenCache: "{cached} of the sent read from cache",
  tokenWrite: "{written} written to cache",
  tokenReasoning: "{reasoning} of the received spent thinking",
  price: "Price",
  trace: "Trace",
  notTried: "pluxy did not try:",
  order: "Order & fallbacks",
  openAccount: "Open account",
  openAccountTitle: "Open {account}",
  checkLog: "Check for a log",
  logMissing: "No log found on this computer. To check again, paste the trace ID in Request logs.",
  logDefault: "By default, pluxy keeps logs for recent failures at an account.",
  logSuccess: "Successful requests have a log only if “Log every request” was on.",
  logUntried: "By default, pluxy skips the log when it tries no accounts.",
  nearby: "Nearby requests",
  handled: "Ran on {computer}",
  elsewhere: "Ran on another computer",
  checkThere:
    "On that computer, open Requests → All requests and paste this ID into Search requests. Choose Find in all requests. On older versions, use Show older to search more rows.",
  checkAccounts: "Check current accounts for {computer}",
  checkDevice: "View in Devices",
  given: "Reason given: {reason}",
  signIn: "{fix}: {account}",
});

const n = (v: number | undefined) => (v ?? 0).toLocaleString();

export function costTile(e: UsageEvent) {
  const cost = requestCost(e);
  switch (cost.kind) {
    case "charged": {
      const source = e.cost_source === "upstream" ? "reported" : estimatedCost(e) ? "estimated" : "cost";
      const kind = t(e.paid_extra ? "extraShort" : "costChargedShort");
      return {
        label: t(source),
        value: exactMoney(cost.usd),
        sub: t(e.paid_extra ? "extra" : "costChargedShort"),
        short: source === "cost" ? t("unknownSource", { kind }) : kind,
        kind: cost.kind,
      };
    }
    case "subscription":
      return {
        label: t("atRates"),
        value: exactMoney(cost.usd),
        sub: t("costSubscription"),
        short: t("costSubscriptionShort"),
        kind: cost.kind,
      };
    case "unpriced":
      return {
        label: t("cost"),
        value: t("noCost"),
        sub: t(e.cost_reason ? "unsupportedRate" : "noPriceWhy"),
        short: t("noPriceShort"),
        kind: cost.kind,
      };
    case "none": {
      const unrecorded = !noTokens(e);
      return {
        label: t("cost"),
        value: t("noCost"),
        sub: unrecorded ? t("costNotRecorded") : t("noCostWhy"),
        short: unrecorded ? t("notRecordedShort") : t("noCostShort"),
        kind: cost.kind,
      };
    }
    default: {
      const _exhaustive: never = cost;
      return _exhaustive;
    }
  }
}

function tokenDetail(tokens: UsageEvent["tokens"]): string {
  const parts = [t("tokenParts", { input: n(tokens.input_tokens), output: n(tokens.output_tokens) })];
  if (tokens.cached_tokens) parts.push(t("tokenCache", { cached: n(tokens.cached_tokens) }));
  if (tokens.cache_creation_tokens) parts.push(t("tokenWrite", { written: n(tokens.cache_creation_tokens) }));
  if (tokens.reasoning_tokens) parts.push(t("tokenReasoning", { reasoning: n(tokens.reasoning_tokens) }));
  return parts.join(" · ");
}

const shownPath = (e: UsageEvent) => (e.endpoint && !e.package ? e.endpoint : undefined);

export interface SignIn {
  label: string;
  href: string;
}

export function RequestPane(props: {
  event: UsageEvent;
  linked?: ReadonlyMap<string, string>;
  localName?: string;
  recordedComputer?: string;
  name: (account: string, stored?: string) => string;
  choiceName: (account: string) => string;
  idOf: (account: string) => string;
  editable: (account: string) => boolean;
  signIn: (account: string) => SignIn | undefined;
  identities?: string[];
  keys?: ClientKey[];
  packages?: Package[];
  trace: ReturnType<typeof traceMode>;
  grab?: boolean;
  leaving?: boolean;
  onNearby?: () => void;
  onClose: () => void;
  onStep?: (by: -1 | 1) => void;
}) {
  const p = usePrivacy();
  const reasonGiven = p.masker(props.identities);
  const ref = useRef<HTMLElement>(null);
  const e = props.event;
  const computer = e.device && props.linked?.get(e.device);
  const ranOn =
    props.trace === "remote"
      ? computer || props.recordedComputer || p.id(e.device_name)
      : p.id(props.localName);
  const { host } = useKit();
  const localTrace = props.trace !== "remote" && e.id;
  const logMissing = localTrace && lastMissingLog.get(host) === localTrace;
  const logHref = localTrace && !logMissing ? traceLogAddress(localTrace) : undefined;
  const tried = e.tried ?? [];
  const last = tried.at(-1);
  const name = (id: string) =>
    e.account_name && (id === e.account || id === last?.account) ? p.id(e.account_name) : props.name(id);
  const story = whyOf(e, name);
  const took = timeTaken(e.latency_ms);
  const decision = decisionOf(e, name, took);
  const model = p.text(e.model);
  const account = e.account ? name(e.account) : undefined;
  const source = requestSource({ event: e, keys: props.keys, packages: props.packages, mask: p.id });
  const tokens = e.tokens ?? {};
  const logHint = !e.failed
    ? "logSuccess"
    : e.attempts || tried.length || e.account
      ? "logDefault"
      : "logUntried";
  const when = parseTime(e.timestamp);
  const full = when ? fullTime(when) : e.timestamp;
  const reported = tokens.input_tokens !== undefined || tokens.output_tokens !== undefined;
  const lines = decision ? story.rest : story.lines;
  const cost = costTile(e);
  const path = shownPath(e);
  const signedOut =
    story.next?.kind === "signIn"
      ? story.next.accounts.find((a) => props.signIn(a) !== undefined)
      : undefined;
  const signIn = signedOut === undefined ? undefined : props.signIn(signedOut);
  useLayoutEffect(() => {
    const pane = ref.current;
    if (!pane) return;
    if (props.grab) pane.focus({ preventScroll: true });
    const top = pane.getBoundingClientRect().top;
    if (top < 0 || top > window.innerHeight / 2) pane.scrollIntoView?.({ block: "start" });
  }, [e.seq]);
  return (
    <aside
      class="detail req-pane"
      data-part="detail"
      data-failed={e.failed ? "" : undefined}
      data-leaving={props.leaving ? "" : undefined}
      aria-label={t("details", { title: model })}
      tabIndex={-1}
      ref={ref}
      onKeyDown={(ev) => {
        if (ev.defaultPrevented) return;
        if (ev.target instanceof Element && ev.target.closest("dialog")) return;
        const typing =
          ev.target instanceof Element && !!ev.target.closest("input, textarea, select, [contenteditable]");
        const plain = !ev.ctrlKey && !ev.metaKey && !ev.altKey;
        if ((ev.key === "j" || ev.key === "k") && plain && !typing && props.onStep) {
          ev.preventDefault();
          props.onStep(ev.key === "j" ? 1 : -1);
          return;
        }
        if (ev.key !== "Escape") return;
        ev.preventDefault();
        props.onClose();
      }}
    >
      <div class="dpane-back">
        <Button variant="ghost" icon="arrowLeft" onClick={props.onClose}>
          {t("back")}
        </Button>
      </div>
      <header class="req-pane-head">
        <p class="req-pane-status">
          <ResultMark failed={e.failed} />
          <strong>{e.failed ? failureWord(e) : t("succeeded")}</strong>
          <time dateTime={e.timestamp} title={full}>
            {when ? formatTime(when, "moment") : e.timestamp}
          </time>
        </p>
        <Button variant="ghost" size="small" icon="close" label={t("closeDetails")} onClick={props.onClose} />
      </header>
      <h2 class="req-pane-title mono" title={model}>
        {model}
      </h2>
      <div class="request-chips">
        {source?.kind === "package" ? (
          <a href={extensionHref(source.id)}>{t("fromPackage", { name: source.name })}</a>
        ) : source ? (
          <span>{t("from", { name: source.name })}</span>
        ) : e.key_id ? (
          <span>{t("fromKey", { id: e.key_id.slice(0, 6) })}</span>
        ) : null}
        <span class="request-provider">
          <Icon name="computer" size={14} />
          {ranOn ? t("handled", { computer: ranOn }) : t(props.trace === "remote" ? "elsewhere" : "local")}
        </span>
      </div>
      <div class="request-chips">
        {e.provider && (
          <span class="request-provider">
            <ProviderMark extension={e.provider} size="small" />
            {providerName(e.provider)}
          </span>
        )}
        {account && e.account && (
          <a class="request-account-name" href={accountHref(props.idOf(e.account))}>
            {account}
          </a>
        )}
      </div>
      {props.trace === "remote" && e.id && (
        <div class="request-remote">
          <span>{t("checkThere")}</span>
          <TraceId id={e.id} />
          <span>{t(logHint)}</span>
        </div>
      )}
      <div class="request-story" data-part="request-story">
        {decision && <p class="request-decision">{decision}</p>}
        {!e.failed && e.reply_note === "empty" && <p>{t("replyEmpty")}</p>}
        {!e.failed && e.reply_note === "reasoning_only" && <p>{t("replyReasoning")}</p>}
        {lines.map((line) => (
          <p key={line}>{p.text(line)}</p>
        ))}
        {story.given && <p class="request-reason">{t("given", { reason: reasonGiven(story.given) })}</p>}
        {computer && (
          <p>
            <a href={devicesHash({ pick: e.device })}>
              {e.failed && e.error_code === "not_found" ? t("checkAccounts", { computer }) : t("checkDevice")}
            </a>
          </p>
        )}
        {story.leftOut.length > 0 && tried.length > 0 && <p>{t("notTried")}</p>}
        {story.leftOut.length > 0 && (
          <ul class="request-left-out">
            {story.leftOut.map((l, i) => (
              <li key={i}>
                {l.account}: {l.text}
              </li>
            ))}
          </ul>
        )}
      </div>
      <div class="request-actions">
        {story.next?.kind === "account" && (
          <LinkButton
            size="small"
            variant="primary"
            href={accountHref(props.idOf(story.next.account))}
            title={t("openAccountTitle", { account: name(story.next.account) })}
          >
            {t("openAccount")}
          </LinkButton>
        )}
        {signIn && signedOut && (
          <LinkButton size="small" variant="primary" href={signIn.href}>
            {t("signIn", { fix: signIn.label, account: name(signedOut) })}
          </LinkButton>
        )}
        {when && props.onNearby && (
          <Button icon="clock" size="small" onClick={props.onNearby}>
            {t("nearby")}
          </Button>
        )}
      </div>
      {story.noServe && (
        <NoServeHelp model={e.model} name={props.choiceName} idOf={props.idOf} editable={props.editable} />
      )}
      <RequestTimeline
        event={e}
        name={name}
        idOf={props.idOf}
        shownModel={(shownModel) => p.text(shownModel)}
        why={
          story.reason && (
            <>
              {p.text(story.reason.text)}
              {story.reason.order && (
                <>
                  {" "}
                  <a href="#/routing">{t("order")}</a>
                </>
              )}
            </>
          )
        }
      />
      {(e.account || reported || tokens.total_tokens !== undefined || e.cost_usd !== undefined) && (
        <dl class="request-tiles" aria-label={t("tiles")}>
          <div>
            <dt>{t("time")}</dt>
            <dd>{took}</dd>
            {e.ttft_ms !== undefined && (
              <dd class="request-tile-sub" title={t("firstTokenAfter", { time: timeTaken(e.ttft_ms) })}>
                {t("firstShort", { time: timeTaken(e.ttft_ms) })}
              </dd>
            )}
          </div>
          <div>
            <dt>{t("tokens")}</dt>
            <dd>
              {reported
                ? t("tokensTo", {
                    input: shortCount(tokens.input_tokens ?? 0),
                    output: shortCount(tokens.output_tokens ?? 0),
                  })
                : tokens.total_tokens !== undefined
                  ? shortCount(tokens.total_tokens)
                  : "—"}
            </dd>
            {reported && (
              <dd
                class="request-tile-sub"
                title={
                  tokens.cached_tokens
                    ? t("tokensCached", { cached: shortCount(tokens.cached_tokens) })
                    : t("tokensInOut")
                }
              >
                {tokens.cached_tokens
                  ? t("tokensCachedShort", { cached: shortCount(tokens.cached_tokens) })
                  : t("tokensInOutShort")}
              </dd>
            )}
          </div>
          <div data-cost={cost.kind}>
            <dt>{cost.label}</dt>
            <dd title={e.cost_usd !== undefined ? exactMoney(e.cost_usd) : undefined}>{cost.value}</dd>
            <dd class="request-tile-sub" title={cost.sub}>
              {cost.short}
            </dd>
          </div>
        </dl>
      )}
      {localTrace && (
        <p class="muted">
          {logMissing ? t("logMissing") : t(logHint)} {logHref && <a href={logHref}>{t("checkLog")}</a>}
        </p>
      )}
      <Facts
        rows={[
          [t("when"), full],
          [
            t("upstreamModel"),
            e.upstream_model && e.upstream_model !== e.served_model && e.upstream_model !== last?.model ? (
              <span class="mono">{p.text(e.upstream_model)}</span>
            ) : undefined,
          ],
          [
            t("modelUsed"),
            e.served_model && (e.served_model !== e.model || e.upstream_model) ? (
              <span class="mono">{p.text(e.served_model)}</span>
            ) : undefined,
          ],
          [t("path"), path && <span class="mono">{path}</span>],
          [t("tokenDetail"), reported ? tokenDetail(tokens) : undefined],
          [t("price"), priceLine(e)],
          [
            t("trace"),
            localTrace ? (
              <TraceId id={localTrace} href={props.trace === "link" ? logHref : undefined} compact />
            ) : undefined,
          ],
        ]}
      />
      {e.id && (
        <Slot slot="request.detail" context={{ request: e.id }} title={t("fromExtensions")} layout="stack" />
      )}
    </aside>
  );
}
