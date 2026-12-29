import { isInView, keepPlace, scrollParent } from "../scroll";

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

const rowFor = (list: HTMLElement, provider: string): HTMLElement | undefined =>
  [...list.querySelectorAll<HTMLElement>("[data-part=home-provider]")].find(
    (at) => at.dataset.provider === provider,
  );

function scrollToPlace(row: HTMLElement, top: number): void {
  scrollParent(row)?.scrollBy(0, row.getBoundingClientRect().top - top);
  if (!isInView(row)) row.scrollIntoView({ block: "nearest" });
}

export function keepHomePlace(list: HTMLElement): () => void {
  const left = leftAt(history.state);
  return keepPlace({
    row: left && rowFor(list, left.provider),
    page: list.closest(".home"),
    restore: (row) => scrollToPlace(row, left?.top ?? 0),
    forget: forgetPlace,
  });
}
