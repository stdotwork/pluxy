import { useEffect, useRef } from "preact/hooks";

const PULSE_MS = 1300;
const FIND_FOR_MS = 3000;
const TARGETS = ".setting-name, .switch .label, h2, h3, summary, legend";

export interface PulseTarget {
  title: string;
  n: number;
}

function findTarget(root: HTMLElement, title: string): HTMLElement | undefined {
  const want = title.trim().toLowerCase();
  for (const el of root.querySelectorAll<HTMLElement>(TARGETS)) {
    if ((el.textContent ?? "").trim().toLowerCase() !== want) continue;
    return el.closest<HTMLElement>('[data-part="setting-row"], .setting-group, section') ?? el;
  }
  return undefined;
}

export function usePulse(
  root: { current: HTMLElement | null },
  target: PulseTarget | undefined,
  page: string,
) {
  const shown = useRef(0);
  useEffect(() => {
    const el = root.current;
    if (!el || !target || shown.current === target.n) return;
    let timer: ReturnType<typeof setTimeout> | undefined;
    let lit: HTMLElement | undefined;
    const show = (): boolean => {
      const found = findTarget(el, target.title);
      if (!found) return false;
      shown.current = target.n;
      lit = found;
      for (let fold = found.closest("details"); fold; fold = fold.parentElement?.closest("details") ?? null)
        fold.open = true;
      found.scrollIntoView?.({ block: "center" });
      found.dataset.pulse = "";
      timer = setTimeout(() => delete found.dataset.pulse, PULSE_MS);
      return true;
    };
    const watch = show()
      ? undefined
      : new MutationObserver(() => {
          if (show()) watch?.disconnect();
        });
    watch?.observe(el, { childList: true, subtree: true });
    const stop = setTimeout(() => {
      shown.current = target.n;
      watch?.disconnect();
    }, FIND_FOR_MS);
    return () => {
      watch?.disconnect();
      clearTimeout(stop);
      clearTimeout(timer);
      if (lit) delete lit.dataset.pulse;
    };
  }, [root, target, page]);
}
