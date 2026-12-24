import { isInView, scrollParent } from "../scroll";

export interface LeftAt {
  provider: string;
  top: number;
}

const isRecord = (v: unknown): v is Record<string, unknown> => typeof v === "object" && v !== null;

export function leftAt(state: unknown): LeftAt | undefined {
  const mark = isRecord(state) ? state.home : undefined;
  if (!isRecord(mark) || typeof mark.provider !== "string" || typeof mark.top !== "number") return undefined;
  return { provider: mark.provider, top: mark.top };
}

export function leaveHomeAt(row: HTMLElement, provider: string): void {
  const kept = isRecord(history.state) ? history.state : {};
  const home: LeftAt = { provider, top: row.getBoundingClientRect().top };
  history.replaceState({ ...kept, home }, "");
}

const isFocusFree = (at: Element | null): boolean =>
  at === null || at === document.body || at.tagName === "H1";

export function returnHomeTo(list: HTMLElement): void {
  const left = leftAt(history.state);
  if (!left || !isFocusFree(document.activeElement)) return;
  const row = [...list.querySelectorAll<HTMLElement>("[data-part=home-provider]")].find(
    (at) => at.dataset.provider === left.provider,
  );
  if (!row) return;
  scrollParent(row)?.scrollBy(0, row.getBoundingClientRect().top - left.top);
  row.focus({ preventScroll: true });
  if (!isInView(row)) row.scrollIntoView({ block: "nearest" });
}
