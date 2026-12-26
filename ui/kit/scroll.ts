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
