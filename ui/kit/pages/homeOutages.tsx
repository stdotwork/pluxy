import { useState } from "preact/hooks";
import { problem } from "../api";
import type { Outage } from "../api/outages";
import { Button, MenuButton } from "../base";
import type { Reply } from "../host";
import { ProviderMark } from "../parts";
import { providerName } from "../parts/account";
import { offline } from "../parts/outages";
import { usePrivacy } from "../privacy";
import { strings } from "../strings";
import { clockText, parseTime } from "../time";
import { useKit } from "../ui";
import { NeedLine } from "./homeNeedLine";

const t = strings("home.outages", {
  failing: "{provider} is failing",
  failed: {
    one: "1 request failed since {since}.",
    other: "{count} requests failed since {since}.",
  },
  othersWork: "Your other providers work.",
  othersUnknown: "No other provider has answered since.",
  tries: "pluxy keeps trying it.",
  sentTo: "{model} answers its requests until {provider} recovers.",
  sendTo: "Send its requests to…",
  sendToOf: "Send {provider}'s requests to another model until it recovers",
  choice: "{model}, {provider}",
  paidChoice: "{model}, {provider}: costs per use",
  stop: "Stop",
  stopOf: "Send {provider}'s requests to it again",
  unreachable: "pluxy can't reach {providers}",
  unreachableWhy: "Check this computer's internet connection. pluxy keeps trying.",
  failedAction: "That did not work: {reason}",
});

const CHOICES = 8;

function OutageLine(props: { outage: Outage; reload: () => void; now: number }) {
  const { api } = useKit();
  const p = usePrivacy();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const o = props.outage;
  const provider = providerName(o.provider);
  const since = parseTime(o.since);
  const act = async (request: Promise<Reply<void>>) => {
    setBusy(true);
    setError(undefined);
    const failed = problem(await request);
    setBusy(false);
    if (failed !== undefined) setError(t("failedAction", { reason: p.text(failed) }));
    props.reload();
  };
  const choices = (o.stand_ins ?? []).slice(0, CHOICES).map((s) => ({
    label: t(s.costs_per_use ? "paidChoice" : "choice", {
      model: p.text(s.model),
      provider: providerName(s.provider),
    }),
    onSelect: () => void act(api.standIn(o.provider, s.model)),
  }));
  return (
    <NeedLine
      part="home-outage"
      mark={<ProviderMark extension={o.provider} />}
      name={<span class="home-need-name">{t("failing", { provider })}</span>}
      why={
        <>
          {since && t("failed", { count: o.failed_requests, since: clockText(since, props.now) })}{" "}
          {o.stand_in
            ? t("sentTo", { model: p.text(o.stand_in), provider })
            : `${o.others_work ? t("othersWork") : t("othersUnknown")} ${t("tries")}`}
          {error && (
            <span class="al-fix-error" role="alert">
              {" "}
              {error}
            </span>
          )}
        </>
      }
      fix={
        o.stand_in ? (
          <Button
            size="small"
            disabled={busy}
            label={t("stopOf", { provider })}
            onClick={() => void act(api.endStandIn(o.provider))}
          >
            {t("stop")}
          </Button>
        ) : choices.length > 0 ? (
          <MenuButton label={t("sendToOf", { provider })} text={t("sendTo")} busy={busy} items={choices} />
        ) : undefined
      }
    />
  );
}

export function OutageLines(props: { outages: readonly Outage[]; reload: () => void; now: number }) {
  const [unreached, down] = [props.outages.filter(offline), props.outages.filter((o) => !offline(o))];
  return (
    <>
      {unreached.length > 0 && (
        <NeedLine
          part="home-outage"
          mark={<ProviderMark extension={unreached[0]?.provider} />}
          name={
            <span class="home-need-name">
              {t("unreachable", { providers: unreached.map((o) => providerName(o.provider)).join(", ") })}
            </span>
          }
          why={t("unreachableWhy")}
        />
      )}
      {down.map((o) => (
        <OutageLine key={o.provider} outage={o} reload={props.reload} now={props.now} />
      ))}
    </>
  );
}
