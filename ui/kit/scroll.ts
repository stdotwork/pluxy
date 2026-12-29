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

interface Place {
  row: HTMLElement | undefined;
  page: Element | null;
  restore: (row: HTMLElement) => void;
  forget: () => void;
}

function holdPlace({ row, page, restore }: Place): () => void {
  if (!row || !isFocusFree(document.activeElement)) return () => {};
  row.focus({ preventScroll: true });
  restore(row);
  if (!page || typeof ResizeObserver === "undefined") return () => {};
  const resized = new ResizeObserver(() => {
    if (row.isConnected) restore(row);
  });
  resized.observe(page);
  return () => resized.disconnect();
}

export function forgetOnInteraction(forget: () => void, release?: () => void): () => void {
  const listening = new AbortController();
  const on = { capture: true, passive: true, signal: listening.signal };
  if (release) {
    for (const moved of ["wheel", "pointerdown", "keydown", "focusin"])
      document.addEventListener(moved, release, on);
  }
  document.addEventListener("click", forget, on);
  document.addEventListener(
    "keydown",
    (e) => {
      if (!e.altKey && !e.metaKey && !e.ctrlKey) forget();
    },
    on,
  );
  return () => {
    listening.abort();
    release?.();
  };
}

export function keepPlace(place: Place): () => void {
  return forgetOnInteraction(place.forget, holdPlace(place));
}
