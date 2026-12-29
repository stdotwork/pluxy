export function scrollParent(from: HTMLElement): HTMLElement | undefined {
  for (let at = from.parentElement; at; at = at.parentElement) {
    const overflow = getComputedStyle(at).overflowY;
    if ((overflow === "auto" || overflow === "scroll") && at.scrollHeight > at.clientHeight) return at;
  }
  return undefined;
}

export function isInView(el: HTMLElement | null): boolean {
  if (!el?.isConnected) return true;
  const box = el.getBoundingClientRect();
  const frame = scrollParent(el)?.getBoundingClientRect();
  return box.bottom >= (frame?.top ?? 0) && box.top <= (frame?.bottom ?? window.innerHeight);
}

const isFocusFree = (at: Element | null): boolean =>
  at === null || at === document.body || at.tagName === "H1";

function scrollToPlace(row: HTMLElement, top: number): void {
  scrollParent(row)?.scrollBy(0, row.getBoundingClientRect().top - top);
  if (!isInView(row)) row.scrollIntoView({ block: "nearest" });
}

function holdPlace(row: HTMLElement, top: number, page: Element | null): () => void {
  if (!isFocusFree(document.activeElement)) return () => {};
  row.focus({ preventScroll: true });
  scrollToPlace(row, top);
  if (!page || typeof ResizeObserver === "undefined") return () => {};
  const resized = new ResizeObserver(() => {
    if (row.isConnected) scrollToPlace(row, top);
  });
  resized.observe(page);
  return () => resized.disconnect();
}

export function keepPlace(
  row: HTMLElement | undefined,
  top: number,
  page: Element | null,
  forgetPlace: () => void,
): () => void {
  const release = row ? holdPlace(row, top, page) : () => {};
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
