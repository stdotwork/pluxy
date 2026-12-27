import { isInView, scrollParent } from "../scroll";

export interface LeftAt {
  provider: string;
  top: number;
  expanded: boolean;
}

const isRecord = (v: unknown): v is Record<string, unknown> => typeof v === "object" && v !== null;

export function leftAt(state: unknown): LeftAt | undefined {
  const mark = isRecord(state) ? state.home : undefined;
  if (!isRecord(mark) || typeof mark.provider !== "string" || typeof mark.top !== "number") return undefined;
  return { provider: mark.provider, top: mark.top, expanded: mark.expanded === true };
}

export function leaveHomeAt(row: HTMLElement, provider: string, expanded: boolean): void {
  const kept = isRecord(history.state) ? history.state : {};
  const home: LeftAt = { provider, expanded, top: row.getBoundingClientRect().top };
  history.replaceState({ ...kept, home }, "");
}

function forgetPlace(): void {
  if (!leftAt(history.state)) return;
  const { home: _, ...kept } = history.state;
  history.replaceState(kept, "");
}

const isFocusFree = (at: Element | null): boolean =>
  at === null || at === document.body || at.tagName === "H1";

const rowFor = (list: HTMLElement, provider: string): HTMLElement | undefined =>
  [...list.querySelectorAll<HTMLElement>("[data-part=home-provider]")].find(
    (at) => at.dataset.provider === provider,
  );

function scrollToPlace(row: HTMLElement, top: number): void {
  scrollParent(row)?.scrollBy(0, row.getBoundingClientRect().top - top);
  if (!isInView(row)) row.scrollIntoView({ block: "nearest" });
}

function holdPlace(list: HTMLElement, { provider, top }: LeftAt): () => void {
  const row = rowFor(list, provider);
  if (!row || !isFocusFree(document.activeElement)) return () => {};
  row.focus({ preventScroll: true });
  scrollToPlace(row, top);
  const page = list.closest(".home");
  if (!page || typeof ResizeObserver === "undefined") return () => {};
  const resized = new ResizeObserver(() => {
    if (row.isConnected) scrollToPlace(row, top);
  });
  resized.observe(page);
  return () => resized.disconnect();
}

export function keepHomePlace(list: HTMLElement): () => void {
  const left = leftAt(history.state);
  const release = left ? holdPlace(list, left) : () => {};
  const listening = new AbortController();
  const on = { capture: true, passive: true, signal: listening.signal };
  for (const moved of ["wheel", "pointerdown", "keydown", "focusin"])
    document.addEventListener(moved, release, on);
  document.addEventListener("click", forgetPlace, on);
  document.addEventListener(
    "keydown",
    (e) => {
      if (!e.altKey && !e.metaKey && !e.ctrlKey) forgetPlace();
    },
    on,
  );
  return () => {
    listening.abort();
    release();
  };
}
