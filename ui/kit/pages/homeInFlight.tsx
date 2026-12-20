import { useCallback, useEffect, useRef, useState } from "preact/hooks";
import { type Account, type ActiveRequest, type ClientKey, type Package, problem } from "../api";
import type { EventSignal } from "../events";
import { answerWithin } from "../host";
import { requestSource, useNaming } from "../parts";
import { usePrivacy } from "../privacy";
import { strings } from "../strings";
import { useCoreEvents, useKit, usePoll } from "../ui";

const t = strings("home.inFlight", {
  title: "In flight now",
  nothing: "Nothing in flight",
  served: { one: "request being served", other: "requests being served" },
  tools: "Tools",
  accounts: "Accounts",
  noTool: "Not from a tool",
  noAccount: "No account yet",
  share: "{name} ({n})",
  readLate: "Core did not list the requests in time",
});

const SETTLE_MS = 500;
export const READ_MS = 15_000;
export const FINISHED_MEMORY_MS = 10_000;
export const FINISHED_MEMORY_MAX = 1_000;

export type InFlightChange = { kind: "started"; request: ActiveRequest } | { kind: "finished"; id: string };

const isRecord = (v: unknown): v is Record<string, unknown> => typeof v === "object" && v !== null;
const isOptionalString = (v: unknown): v is string | undefined => v === undefined || typeof v === "string";
const isOptionalBoolean = (v: unknown): v is boolean | undefined => v === undefined || typeof v === "boolean";

export function inFlightChange(signal: EventSignal): InFlightChange | undefined {
  if (signal.kind !== "event") return undefined;
  const { type, data } = signal.event;
  if (!isRecord(data) || typeof data.id !== "string" || data.id === "") return undefined;
  if (type === "request.finished") return { kind: "finished", id: data.id };
  if (type !== "request.started" || typeof data.started_at !== "string") return undefined;
  const { id, started_at, endpoint, stream, model, key_id } = data;
  if (
    !isOptionalString(endpoint) ||
    !isOptionalBoolean(stream) ||
    !isOptionalString(model) ||
    !isOptionalString(key_id)
  )
    return undefined;
  return { kind: "started", request: { id, started_at, endpoint, stream, model, key_id } };
}

export function applyInFlight(requests: ActiveRequest[], change: InFlightChange): ActiveRequest[] {
  if (change.kind === "finished")
    return requests.some((r) => r.id === change.id) ? requests.filter((r) => r.id !== change.id) : requests;
  return requests.some((r) => r.id === change.request.id) ? requests : [...requests, change.request];
}

export function rememberFinished(recent: Map<string, number>, id: string, now: number): void {
  recent.delete(id);
  recent.set(id, now);
  forgetFinished(recent, now);
}

function forgetFinished(recent: Map<string, number>, now: number): void {
  for (const [id, at] of recent) {
    if (recent.size <= FINISHED_MEMORY_MAX && now - at < FINISHED_MEMORY_MS) return;
    recent.delete(id);
  }
}

export function withoutFinished(
  requests: ActiveRequest[],
  recent: Map<string, number>,
  now: number,
): ActiveRequest[] {
  forgetFinished(recent, now);
  return recent.size === 0 || !requests.some((r) => recent.has(r.id))
    ? requests
    : requests.filter((r) => !recent.has(r.id));
}

export interface InFlightShare {
  name: string;
  n: number;
}

export interface InFlight {
  total: number;
  tools: InFlightShare[];
  accounts: InFlightShare[];
}

function tally(names: string[]): InFlightShare[] {
  const counts = new Map<string, number>();
  for (const name of names) counts.set(name, (counts.get(name) ?? 0) + 1);
  return [...counts]
    .map(([name, n]) => ({ name, n }))
    .sort((a, b) => b.n - a.n || a.name.localeCompare(b.name));
}

export function inFlightOf(args: {
  requests: ActiveRequest[];
  keys?: ClientKey[];
  packages?: Pick<Package, "id" | "title">[];
  tool?: (label: string) => string;
  account: (id: string, stored?: string) => string;
}): InFlight {
  const { requests } = args;
  return {
    total: requests.length,
    tools: tally(
      requests.map(
        (r) =>
          requestSource({
            event: { key_id: r.key_id, package: undefined, label: undefined },
            keys: args.keys,
            packages: args.packages,
            mask: args.tool,
          })?.name ?? t("noTool"),
      ),
    ),
    accounts: tally(
      requests.map((r) => (r.account ? args.account(r.account, r.account_name) : t("noAccount"))),
    ),
  };
}

const sharesText = (shares: InFlightShare[]) =>
  shares.map((s) => t("share", { name: s.name, n: s.n.toLocaleString() })).join(", ");

export function InFlightNow(props: {
  keys?: ClientKey[];
  packages?: Package[];
  accounts?: Account[];
  refreshed: number;
  pollMs: number;
}) {
  const { api, unauthorized } = useKit();
  const p = usePrivacy();
  const naming = useNaming(props.accounts);
  const [requests, setRequests] = useState<ActiveRequest[]>();
  const busy = useRef<Promise<void>>(undefined);
  const during = useRef<InFlightChange[]>([]);
  const finished = useRef(new Map<string, number>());
  const live = useRef(true);
  const soon = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const reading = useRef<AbortController | undefined>(undefined);
  useEffect(() => {
    live.current = true;
    return () => {
      live.current = false;
      clearTimeout(soon.current);
      reading.current?.abort();
    };
  }, []);
  const load = useCallback((): Promise<void> => {
    if (busy.current) return busy.current;
    during.current = [];
    const control = new AbortController();
    reading.current = control;
    const read = answerWithin(api.requestsNow(control.signal), READ_MS, t("readLate"))
      .then((r) => {
        if (!live.current) return;
        if (r.status === 401) return unauthorized();
        const list = r.body?.requests;
        if (problem(r) === undefined && Array.isArray(list))
          setRequests(
            withoutFinished(during.current.reduce(applyInFlight, list), finished.current, Date.now()),
          );
      })
      .catch(() => {})
      .finally(() => {
        control.abort();
        busy.current = undefined;
      });
    busy.current = read;
    return read;
  }, [api, unauthorized]);
  useEffect(() => {
    void load();
  }, [load, props.refreshed]);
  usePoll(load, props.pollMs);
  useCoreEvents(["request.started", "request.finished"], (signal) => {
    const change = inFlightChange(signal);
    if (change) {
      if (change.kind === "finished") rememberFinished(finished.current, change.id, Date.now());
      else finished.current.delete(change.request.id);
      if (busy.current) during.current.push(change);
      setRequests((now) => now && applyInFlight(now, change));
    }
    if (soon.current !== undefined) return;
    soon.current = setTimeout(() => {
      soon.current = undefined;
      void load();
    }, SETTLE_MS);
  });
  if (!requests) return null;
  const now = inFlightOf({
    requests,
    keys: props.keys,
    packages: props.packages,
    tool: (label) => p.text(label) ?? label,
    account: naming.byId,
  });
  return (
    <section class="home-flight" data-part="home-inflight" data-busy={now.total > 0 ? "" : undefined}>
      <h2 class={now.total > 0 ? "home-flight-title" : "sr-only"}>{t("title")}</h2>
      {now.total === 0 ? (
        <p class="home-flight-line">{t("nothing")}</p>
      ) : (
        <>
          <p class="home-flight-line">
            <span class="num home-flight-count">{now.total.toLocaleString()}</span>{" "}
            {t("served", { count: now.total })}
          </p>
          <p class="home-flight-by">
            {t("tools")}: {sharesText(now.tools)}
            <span aria-hidden="true"> · </span>
            {t("accounts")}: {sharesText(now.accounts)}
          </p>
        </>
      )}
    </section>
  );
}
