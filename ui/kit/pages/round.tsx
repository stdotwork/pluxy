import { useCallback, useEffect, useRef, useState } from "preact/hooks";
import { problem } from "../api";
import { Button } from "../base";
import { answerWithin, type Reply } from "../host";
import { staleWords, tryAgainWord } from "../parts";
import { usePrivacy } from "../privacy";
import { isReadName, type ReadName } from "../reads";
import { type RefreshOutcome, type Unread, useRefreshSource, useSaidInHeader } from "../refresh";
import { strings } from "../strings";
import { Notice, useKit, usePoll } from "../ui";
import { failedReads, READ_MS, type Read, staleOf } from "./home.helpers";

const t = strings("round", { readLate: "pluxy did not answer in time." });

export const unreachable = (error: unknown): Reply<never> => ({
  status: 0,
  error: { code: "unreachable", message: error instanceof Error ? error.message : String(error) },
});

function settleRead<T>(prev: Read<T>, r: Reply<T>, at: number): Read<T> {
  const error = problem(r);
  if (error === undefined) return { phase: "ready", data: r.body, at };
  return { phase: "failed", data: prev.data, error, status: r.status, at: prev.at };
}

export type Reads<T> = { [K in keyof T]: Read<T[K]> };

export function useRound<T extends Partial<Record<ReadName, unknown>>>(
  loads: { [K in keyof T]: () => Promise<Reply<T[K]>> },
  ms: number,
  active = true,
  due?: (key: keyof T, previous: Read<unknown>) => boolean,
) {
  const { unauthorized } = useKit();
  const [reads, setReads] = useState<Reads<T>>(
    () => Object.fromEntries(Object.keys(loads).map((k) => [k, { phase: "loading" }])) as Reads<T>,
  );
  const loadsRef = useRef(loads);
  loadsRef.current = loads;
  const inflight = useRef<Promise<RefreshOutcome>>(undefined);
  const live = useRef(true);
  useEffect(() => {
    live.current = true;
    return () => {
      live.current = false;
    };
  }, []);
  const read = useCallback(
    (include?: (key: keyof T) => boolean): Promise<RefreshOutcome> => {
      if (inflight.current) return inflight.current;
      const p = (async () => {
        const now = loadsRef.current;
        const keys: (keyof T & ReadName)[] = [];
        for (const key in now) {
          if (isReadName(key) && (!include || include(key))) keys.push(key);
        }
        if (!keys.length) return true;
        const replies = await Promise.all(
          keys.map(async (key) => ({
            key,
            reply: await answerWithin(now[key](), READ_MS, t("readLate")).catch(unreachable),
          })),
        );
        if (!live.current) return false;
        if (replies.some(({ reply }) => reply.status === 401)) {
          unauthorized();
          return false;
        }
        const at = Date.now();
        setReads((prev) => {
          const next = { ...prev };
          for (const { key, reply } of replies) next[key] = settleRead(prev[key], reply, at);
          return next;
        });
        const unread: Unread[] = replies
          .filter(({ reply }) => problem(reply) !== undefined)
          .map(({ key }) => ({ what: key }));
        answered(
          unread,
          replies.map(({ key }) => key),
        );
        return unread;
      })().finally(() => {
        inflight.current = undefined;
      });
      inflight.current = p;
      return p;
    },
    [unauthorized],
  );
  const run = useCallback(() => read(), [read]);
  const again = useCallback(async () => {
    await inflight.current;
    return live.current && (await run());
  }, [run]);
  const answered = useRefreshSource("accounts", async (progress) => {
    if (!inflight.current) return run();
    await inflight.current;
    progress();
    return again();
  });
  useEffect(() => {
    void run();
  }, [run]);
  usePoll(() => read(due && ((key) => due(key, reads[key]))), ms, active);
  return { reads, run, again };
}

export function RoundNotice(props: {
  reads: Partial<Record<ReadName, Read<unknown>>>;
  unread: string[];
  ids: readonly string[];
  onRetry: () => unknown;
}) {
  const p = usePrivacy();
  const reads = Object.values(props.reads);
  const said = useSaidInHeader(failedReads(props.reads).map((read) => read.what));
  const stale = said ? undefined : staleOf(reads);
  if (!stale && props.unread.length === 0) return null;
  const error = stale?.error ?? reads.find((r) => r.phase === "failed")?.error;
  const words = [stale && staleWords(stale.at), ...props.unread].filter(Boolean).join(" ");
  return (
    <div class="stale-notice" data-part="round-notice" title={p.text(error, props.ids)}>
      <Notice tone="warn">
        {words} <Button onClick={props.onRetry}>{tryAgainWord()}</Button>
      </Notice>
    </div>
  );
}
