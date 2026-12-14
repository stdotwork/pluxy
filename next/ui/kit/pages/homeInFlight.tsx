import { useCallback, useEffect, useRef, useState } from "preact/hooks";
import { type Account, type ActiveRequest, type ClientKey, type Package, problem } from "../api";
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
});

const AFTER_FINISH_MS = 500;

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
  const live = useRef(true);
  const soon = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  useEffect(() => {
    live.current = true;
    return () => {
      live.current = false;
      clearTimeout(soon.current);
    };
  }, []);
  const load = useCallback((): Promise<void> => {
    if (busy.current) return busy.current;
    const read = api
      .requestsNow()
      .then((r) => {
        if (!live.current) return;
        if (r.status === 401) return unauthorized();
        const list = r.body?.requests;
        if (problem(r) === undefined && Array.isArray(list)) setRequests(list);
      })
      .catch(() => {})
      .finally(() => {
        busy.current = undefined;
      });
    busy.current = read;
    return read;
  }, [api, unauthorized]);
  useEffect(() => {
    void load();
  }, [load, props.refreshed]);
  usePoll(load, props.pollMs);
  useCoreEvents(["request.finished"], () => {
    if (soon.current !== undefined) return;
    soon.current = setTimeout(() => {
      soon.current = undefined;
      void load();
    }, AFTER_FINISH_MS);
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
      <h2 class="home-flight-title">{t("title")}</h2>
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
