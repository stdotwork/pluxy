import { useEffect, useRef, useState } from "preact/hooks";
import { scrollParent } from "../scroll";

const MOVE_PX = 4;
const EDGE_PX = 48;
const SCROLL_STEP = 12;

interface Grip {
  id: string;
  pointer: number;
  y: number;
  row: HTMLElement;
  moved: boolean;
  stop: () => void;
}

export function useRowDrag(dropped: (id: string, target: string) => void) {
  const [dragging, setDragging] = useState<string>();
  const [over, setOver] = useState<string>();
  const grip = useRef<Grip | undefined>(undefined);
  const drop = useRef(dropped);
  drop.current = dropped;
  useEffect(() => () => grip.current?.stop(), []);

  const targetAt = (g: Grip, x: number, y: number): string | undefined => {
    const list = g.row.closest("[data-drag-list]");
    const zone = document
      .elementsFromPoint(x, y)
      .find(
        (el): el is HTMLElement =>
          el instanceof HTMLElement &&
          !g.row.contains(el) &&
          el.dataset.drop !== undefined &&
          list?.contains(el) === true,
      );
    if (!zone) return undefined;
    if (zone.dataset.halves === undefined) return zone.dataset.drop;
    const box = zone.getBoundingClientRect();
    return `${y < box.top + box.height / 2 ? "before" : "after"}:${zone.dataset.drop}`;
  };

  const release = (at?: { x: number; y: number }) => {
    const g = grip.current;
    if (!g) return;
    grip.current = undefined;
    g.stop();
    g.row.style.transform = "";
    setDragging(undefined);
    setOver(undefined);
    const target = at && g.moved ? targetAt(g, at.x, at.y) : undefined;
    if (target !== undefined) drop.current(g.id, target);
  };

  const start = (id: string) => (e: PointerEvent) => {
    if (e.button !== 0 || grip.current) return;
    const row = e.currentTarget instanceof HTMLElement ? e.currentTarget.closest<HTMLElement>("li") : null;
    if (!row) return;
    e.preventDefault();
    const scroller = scrollParent(row);
    const startScroll = scroller?.scrollTop ?? 0;
    const mine = (ev: PointerEvent) => ev.pointerId === grip.current?.pointer;
    const move = (ev: PointerEvent) => {
      const g = grip.current;
      if (!g || !mine(ev)) return;
      if (scroller) {
        const box = scroller.getBoundingClientRect();
        if (ev.clientY < box.top + EDGE_PX) scroller.scrollTop -= SCROLL_STEP;
        else if (ev.clientY > box.bottom - EDGE_PX) scroller.scrollTop += SCROLL_STEP;
      }
      const dy = ev.clientY - g.y + ((scroller?.scrollTop ?? 0) - startScroll);
      if (!g.moved && Math.abs(dy) < MOVE_PX) return;
      g.moved = true;
      g.row.style.transform = `translateY(${dy}px)`;
      setOver(targetAt(g, ev.clientX, ev.clientY));
    };
    const up = (ev: PointerEvent) => {
      if (mine(ev)) release({ x: ev.clientX, y: ev.clientY });
    };
    const cancel = (ev: PointerEvent) => {
      if (mine(ev)) release();
    };
    const key = (ev: KeyboardEvent) => {
      if (ev.key !== "Escape") return;
      ev.preventDefault();
      ev.stopPropagation();
      release();
    };
    window.addEventListener("pointermove", move);
    window.addEventListener("pointerup", up);
    window.addEventListener("pointercancel", cancel);
    window.addEventListener("keydown", key, true);
    grip.current = {
      id,
      pointer: e.pointerId,
      y: e.clientY,
      row,
      moved: false,
      stop: () => {
        window.removeEventListener("pointermove", move);
        window.removeEventListener("pointerup", up);
        window.removeEventListener("pointercancel", cancel);
        window.removeEventListener("keydown", key, true);
      },
    };
    setDragging(id);
  };

  return { dragging, over, start };
}
