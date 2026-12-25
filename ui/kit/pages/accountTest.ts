import { useCallback, useEffect, useRef, useState } from "preact/hooks";
import { type Account, type Api, problem } from "../api";
import { type AccountStatus, providerName, timeTaken } from "../parts";
import { failureWord } from "../states";
import { strings } from "../strings";
import { useKit } from "../ui";
import { checkSubscriptionQuota, checksSubscriptionQuota } from "./accountQuotaCheck";

const t = strings("accountTest", {
  answered: "Works. It answered in {time}.",
  signInWorks: "Works. {provider} accepted its sign-in.",
  failed: "{reason}. {message}",
  noResult: "pluxy sent back no result. Test it again.",
});

export type TestState =
  { phase: "running" } | { phase: "ok"; text: string } | { phase: "failed"; text: string };

const AT_ONCE = 3;

export const canTest = (a: Account, status: AccountStatus): boolean =>
  !a.disabled && !status.shared && status.group !== "needs" && status.group !== "off";

export async function testAccount(api: Api, a: Account): Promise<TestState | "unauthorized"> {
  if (checksSubscriptionQuota(a) || a.quota_only) {
    const check = await checkSubscriptionQuota(api, a.id);
    if (check.kind === "unauthorized") return "unauthorized";
    return check.kind === "failed"
      ? { phase: "failed", text: check.message }
      : { phase: "ok", text: t("signInWorks", { provider: providerName(a.extension) }) };
  }
  const r = await api.testAccount(a.id);
  if (r.status === 401) return "unauthorized";
  const why = problem(r);
  if (why !== undefined) return { phase: "failed", text: why };
  const result = r.body?.result;
  if (!result) return { phase: "failed", text: t("noResult") };
  if (result.ok) return { phase: "ok", text: t("answered", { time: timeTaken(result.latency_ms) }) };
  const reason = failureWord(result.error?.code, result.error?.status);
  const message = result.error?.message;
  if (!message) return { phase: "failed", text: reason };
  return {
    phase: "failed",
    text: t("failed", { reason, message: message.charAt(0).toUpperCase() + message.slice(1) }),
  };
}

export function useTests(done: () => unknown) {
  const { api, unauthorized } = useKit();
  const [results, setResults] = useState<ReadonlyMap<string, TestState>>(new Map());
  const live = useRef(true);
  useEffect(() => {
    live.current = true;
    return () => {
      live.current = false;
    };
  }, []);
  const latest = useRef(done);
  latest.current = done;
  const run = useCallback(
    async (accounts: readonly Account[]) => {
      const set = (ids: readonly string[], state: TestState) => {
        if (live.current) setResults((old) => new Map([...old, ...ids.map((id) => [id, state] as const)]));
      };
      set(
        accounts.map((a) => a.id),
        { phase: "running" },
      );
      const left = [...accounts];
      let refused = false;
      const work = async () => {
        while (live.current && !refused) {
          const a = left.shift();
          if (!a) return;
          const result = await testAccount(api, a).catch(
            (err: unknown): TestState => ({
              phase: "failed",
              text: err instanceof Error ? err.message : String(err),
            }),
          );
          if (result === "unauthorized") {
            refused = true;
            return unauthorized();
          }
          set([a.id], result);
        }
      };
      await Promise.all(Array.from({ length: Math.min(AT_ONCE, accounts.length) }, work));
      if (live.current && !refused) await latest.current();
    },
    [api, unauthorized],
  );
  const clear = useCallback(() => setResults(new Map()), []);
  return { results, run, clear };
}
