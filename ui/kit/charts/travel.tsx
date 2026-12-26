import type { ComponentChildren } from "preact";
import { useLayoutEffect, useRef } from "preact/hooks";

const STEPS = 24;
const SIZE = 10;
const GROWN = 0.08;
const SMALL = 0.4;

export interface Travel {
  path: string;
  ms: number;
  part?: number;
  grows?: boolean;
  size?: number;
  once?: boolean;
}

export type Measure = (path: string) => {
  length: number;
  at: (distance: number) => { x: number; y: number };
};

const measured: Measure = (path) => {
  const line = document.createElementNS("http://www.w3.org/2000/svg", "path");
  line.setAttribute("d", path);
  return { length: line.getTotalLength(), at: (distance) => line.getPointAtLength(distance) };
};

const sizeAt = (offset: number) => {
  const end = Math.min(offset, 1 - offset);
  return end >= GROWN ? 1 : SMALL + ((1 - SMALL) * end) / GROWN;
};

export function framesAlong(path: string, grows = false, measure = measured, size = SIZE) {
  const { length, at } = measure(path);
  const steps = Array.from({ length: STEPS + 1 }, (_, i) => i / STEPS);
  const offsets = grows ? [...steps, GROWN, 1 - GROWN].sort((a, b) => a - b) : steps;
  return offsets.map((offset) => {
    const { x, y } = at(offset * length);
    const place = `translate(${(x - size / 2).toFixed(1)}px, ${(y - size / 2).toFixed(1)}px)`;
    return { offset, transform: grows ? `${place} scale(${sizeAt(offset).toFixed(2)})` : place };
  });
}

export function TravellingDot(
  props: Travel & {
    class: string;
    style: Record<string, string>;
    "data-on"?: boolean;
    "data-tool"?: string;
    children?: ComponentChildren;
  },
) {
  const { path, ms, part = 0, grows, once, size, ...rest } = props;
  const dot = useRef<HTMLElement>(null);
  useLayoutEffect(() => {
    const el = dot.current;
    if (!el?.animate) return;
    const still = matchMedia("(prefers-reduced-motion: reduce)").matches;
    const gone = () => {
      el.hidden = true;
    };
    if (still && once) return gone();
    const run = el.animate(framesAlong(path, grows, measured, size), {
      duration: ms,
      iterations: once ? 1 : Number.POSITIVE_INFINITY,
      easing: once ? "ease-in-out" : "linear",
    });
    if (still) {
      run.pause();
      run.currentTime = ms * (0.5 + part * 0.36);
    } else if (once) run.onfinish = gone;
    else run.startTime = -part * ms;
    return () => run.cancel();
  }, [path, ms, part, grows, once, size]);
  return <i aria-hidden="true" ref={dot} {...rest} />;
}
