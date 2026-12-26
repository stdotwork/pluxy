import { useLayoutEffect, useRef, useState } from "preact/hooks";

export const LINES_DRAWN = 200;
const AT_END_PX = 32;

export function drawnFrom(ids: readonly number[], top: number | undefined): number {
  const latest = Math.max(0, ids.length - LINES_DRAWN);
  if (top === undefined) return latest;
  const at = ids.findIndex((id) => id >= top);
  return at < 0 ? latest : Math.min(at, latest);
}

export function useLogWindow(ids: readonly number[], follow: boolean, wrap: boolean) {
  const box = useRef<HTMLElement>(null);
  const atEnd = useRef(true);
  const fromEnd = useRef<number>(undefined);
  const [top, setTop] = useState<number>();
  const start = drawnFrom(ids, top);
  const last = ids[ids.length - 1];
  useLayoutEffect(() => {
    const el = box.current;
    if (el && fromEnd.current !== undefined) el.scrollTop = el.scrollHeight - fromEnd.current;
    fromEnd.current = undefined;
  }, [start]);
  useLayoutEffect(() => {
    if (!follow) setTop((now) => now ?? ids[start]);
  }, [follow]);
  useLayoutEffect(() => {
    const el = box.current;
    if (el && follow && atEnd.current) el.scrollTop = el.scrollHeight;
  }, [ids.length, last, start, follow, wrap]);
  const drawFrom = (at: number) => {
    const el = box.current;
    if (el) fromEnd.current = el.scrollHeight - el.scrollTop;
    setTop(ids[at]);
  };
  const onScroll = () => {
    const el = box.current;
    if (!el) return;
    atEnd.current = el.scrollHeight - el.scrollTop - el.clientHeight < AT_END_PX;
    if (atEnd.current && follow) setTop(undefined);
    else if (start > 0 && el.scrollTop < el.clientHeight) drawFrom(Math.max(0, start * 2 - ids.length));
    else if (top === undefined) setTop(ids[start]);
  };
  const onKeyDown = (e: KeyboardEvent) => {
    if (e.key !== "Home" || e.target !== box.current || start === 0) return;
    atEnd.current = false;
    drawFrom(0);
    fromEnd.current = Number.POSITIVE_INFINITY;
  };
  const toEnd = () => {
    atEnd.current = true;
  };
  return { box, start, onScroll, onKeyDown, toEnd };
}
