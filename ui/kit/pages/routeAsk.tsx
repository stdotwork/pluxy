import { useEffect, useMemo, useState } from "preact/hooks";
import {
  type Account,
  type Chain,
  type ClientKey,
  isRoutePlan,
  problem,
  type RoutePlan,
  type ServedModel,
} from "../api";
import type { UsageGroup } from "../api/usage";
import { Select } from "../base";
import { Icon } from "../icons";
import { providerName, type useNaming } from "../parts";
import { usePrivacy } from "../privacy";
import { isUnanswered, useTurnedSource } from "../refresh";
import { rich, strings } from "../strings";
import { useKit, usePoll } from "../ui";

const t = strings("routing.ask", {
  sentence: "When {tool} asks for {model}",
  tool: "Tool",
  anyTool: "any tool",
  model: "Model",
  unreadable: "pluxy sent a reply this page cannot read.",
  unknownKey:
    "This shows what {tool} asks for. Its key is not one of this pluxy's, so accounts kept for some tools are not left out.",
  ended: "{tool}'s key ended, so pluxy refuses its requests.",
  noUse: "{tool} asked for no model in the last 7 days, so pick one.",
  more: "Ask about another name, account or conversation",
  name: "Model name",
  nameHint: "Any name a tool could send",
  account: "Account",
  anyAccount: "Any account",
  conversation: "Conversation",
  conversationHint: "Session ID",
  requests: { one: "{count} request this week", other: "{count} requests this week" },
  hasFallback: "has a fallback",
});

export const ROUTE_POLL_MS = 15_000;

export interface Asked {
  tool: string;
  model: string;
  account: string;
  session: string;
}

interface RouteResult {
  plan: RoutePlan;
  at: number;
}

export type RouteState =
  | { kind: "idle" }
  | { kind: "loading"; key: string }
  | { kind: "ready"; key: string; result: RouteResult }
  | { kind: "failed"; key: string; error: string; result?: RouteResult };

export function useRoute({ model, account, session }: Asked, caller: string, version: unknown) {
  const { api, unauthorized } = useKit();
  const [state, setState] = useState<RouteState>({ kind: "idle" });
  const key = `${model}\n${account}\n${session}\n${caller}`;
  const kept = (s: RouteState) =>
    (s.kind === "ready" || s.kind === "failed") && s.key === key ? s.result : undefined;
  const result = kept(state);
  const { turn, next, settle } = useTurnedSource("route", result?.at);
  useEffect(() => {
    if (!model) {
      setState({ kind: "idle" });
      settle(turn, true);
      return;
    }
    let live = true;
    setState((s) => (s.kind !== "idle" && s.key === key ? s : { kind: "loading", key }));
    const fail = (error: string) => setState((s) => ({ kind: "failed", key, error, result: kept(s) }));
    api.route(model, account || undefined, session || undefined, caller || undefined).then(
      (r) => {
        if (!live) return;
        if (r.status === 401) return unauthorized();
        const error = problem(r);
        const body = r.body;
        settle(turn, !isUnanswered(r));
        if (error === undefined && isRoutePlan(body))
          setState({ kind: "ready", key, result: { plan: body, at: Date.now() } });
        else fail(error ?? t("unreadable"));
      },
      (err) => {
        if (!live) return;
        fail(err instanceof Error ? err.message : String(err));
        settle(turn, false);
      },
    );
    return () => {
      live = false;
    };
  }, [key, turn, version, api, unauthorized, settle]);
  const reload = () => void next();
  usePoll(reload, ROUTE_POLL_MS, model !== "");
  const error = state.kind === "failed" && state.key === key ? state.error : undefined;
  return { result, error, reload };
}

export interface ModelChoice {
  id: string;
  provider?: string;
  requests: number;
  chained: boolean;
}

export function modelChoices(input: {
  served: readonly ServedModel[] | undefined;
  used: readonly UsageGroup[] | undefined;
  chains: readonly Chain[] | undefined;
}): ModelChoice[] {
  const requests = new Map((input.used ?? []).map((m) => [m.name, m.total_requests]));
  const chained = new Set((input.chains ?? []).map((c) => c.name));
  const served = new Map((input.served ?? []).map((m) => [m.id, m.extension]));
  const ids = [...new Set([...(input.served ? served : requests).keys(), ...chained])];
  return ids
    .map((id) => ({
      id,
      provider: served.get(id),
      requests: requests.get(id) ?? 0,
      chained: chained.has(id),
    }))
    .sort((a, b) => b.requests - a.requests || a.id.localeCompare(b.id));
}

function useToolModels(tool: string) {
  const { api } = useKit();
  const [read, setRead] = useState<{ tool: string; models: UsageGroup[] }>();
  useEffect(() => {
    if (!tool) return;
    let live = true;
    api.usage(new URLSearchParams({ since: "7d", key: tool }).toString()).then(
      (r) => {
        if (live) setRead({ tool, models: r.body?.models ?? [] });
      },
      () => {
        if (live) setRead({ tool, models: [] });
      },
    );
    return () => {
      live = false;
    };
  }, [tool, api]);
  return read?.tool === tool ? read.models : undefined;
}

export function RouteAsk(props: {
  asked: Asked;
  ask: (next: Asked) => void;
  tools: readonly UsageGroup[] | undefined;
  used: readonly UsageGroup[] | undefined;
  served: readonly ServedModel[] | undefined;
  chains: readonly Chain[] | undefined;
  keys: readonly ClientKey[] | undefined;
}) {
  const { asked } = props;
  const { tool } = asked;
  const p = usePrivacy();
  const own = useToolModels(tool);
  const choices = useMemo(
    () => modelChoices({ served: props.served, used: tool ? own : props.used, chains: props.chains }),
    [props.served, props.used, props.chains, tool, own],
  );
  const top = tool && own ? choices.find((c) => c.requests > 0)?.id : undefined;
  useEffect(() => {
    if (top) props.ask({ ...asked, model: top });
  }, [top, tool]);
  const used = (props.tools ?? []).filter((k) => k.label && k.total_requests > 0);
  const tools = [
    ...used.map((k) => ({ id: k.name, label: k.label ?? k.name, requests: k.total_requests })),
    ...(props.keys ?? [])
      .filter((k) => k.label?.trim() && !used.some((u) => u.name === k.id))
      .map((k) => ({ id: k.id, label: k.label ?? k.id, requests: 0 })),
  ];
  const toolName = tools.find((k) => k.id === tool)?.label ?? "";
  const key = props.keys?.find((k) => k.id === tool);
  const hint = (c: ModelChoice) =>
    c.requests > 0
      ? t("requests", { count: c.requests })
      : c.chained
        ? t("hasFallback")
        : c.provider && providerName(c.provider);
  const options = choices.map((c) => ({ value: c.id, label: c.id, hint: hint(c) }));
  if (asked.model && !options.some((o) => o.value === asked.model))
    options.unshift({ value: asked.model, label: asked.model, hint: undefined });
  return (
    <div class="rp-ask">
      <p class="rp-sentence">
        {rich(t("sentence"), {
          tool: (
            <Select
              label={t("tool")}
              value={tool}
              options={[
                { value: "", label: t("anyTool") },
                ...tools.map((k) => ({
                  value: k.id,
                  label: p.id(k.label),
                  hint: t("requests", { count: k.requests }),
                })),
              ]}
              onChange={(next) => props.ask({ ...asked, tool: next })}
            />
          ),
          model: (
            <Select
              label={t("model")}
              value={asked.model}
              options={options}
              onChange={(model) => props.ask({ ...asked, model })}
            />
          ),
        })}
      </p>
      {tool && props.keys && !key && <p class="rp-note">{t("unknownKey", { tool: p.id(toolName) })}</p>}
      {key?.ended && <p class="rp-note">{t("ended", { tool: p.id(toolName) })}</p>}
      {tool && own && !top && <p class="rp-note">{t("noUse", { tool: p.id(toolName) })}</p>}
    </div>
  );
}

function AskField(props: { label: string; hint: string; value: string; commit: (value: string) => void }) {
  const [typed, setTyped] = useState<string>();
  return (
    <label class="field" data-part="field">
      <span class="label">{props.label}</span>
      <input
        type="text"
        class="mono"
        data-slot="input"
        placeholder={props.hint}
        autocomplete="off"
        spellcheck={false}
        value={typed ?? props.value}
        onInput={(e) => setTyped(e.currentTarget.value)}
        onChange={(e) => {
          setTyped(undefined);
          props.commit(e.currentTarget.value.trim());
        }}
        onBlur={() => setTyped(undefined)}
      />
    </label>
  );
}

export function AskMore(props: {
  asked: Asked;
  ask: (next: Asked) => void;
  accounts: readonly Account[];
  naming: ReturnType<typeof useNaming>;
}) {
  const { asked, ask } = props;
  const accounts = props.accounts
    .filter((a) => !a.quota_only)
    .map((a) => ({ value: a.id, label: props.naming.of(a) }))
    .sort((a, b) => a.label.localeCompare(b.label));
  return (
    <details class="rp-fold rp-more">
      <summary>
        <Icon name="chevron" size={14} />
        {t("more")}
      </summary>
      <form class="rp-more-fields" onSubmit={(e) => e.preventDefault()}>
        <AskField
          label={t("name")}
          hint={t("nameHint")}
          value={asked.model}
          commit={(model) => model && ask({ ...asked, model })}
        />
        <div class="field" data-part="field">
          <span class="label" aria-hidden="true">
            {t("account")}
          </span>
          <Select
            label={t("account")}
            value={asked.account}
            options={[{ value: "", label: t("anyAccount") }, ...accounts]}
            onChange={(account) => ask({ ...asked, account })}
          />
        </div>
        <AskField
          label={t("conversation")}
          hint={t("conversationHint")}
          value={asked.session}
          commit={(session) => ask({ ...asked, session })}
        />
      </form>
    </details>
  );
}
