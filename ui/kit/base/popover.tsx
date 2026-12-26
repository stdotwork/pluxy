import type { ComponentChildren, RefObject } from "preact";
import { useEffect, useLayoutEffect, useRef, useState } from "preact/hooks";

const GAP = 6;
const EDGE = 8;

export interface Placement {
  top: number;
  left: number;
  side: "below" | "above" | "right" | "left";
}

interface Box {
  top: number;
  bottom: number;
  left: number;
  right: number;
  width: number;
}

export function place(
  anchor: { top: number; bottom: number; left: number; width: number },
  panel: { width: number; height: number },
  view: { width: number; height: number },
): Placement {
  const below = anchor.bottom + GAP;
  const fitsBelow = below + panel.height <= view.height - EDGE;
  const above = anchor.top - GAP - panel.height;
  const side = fitsBelow || above < EDGE ? "below" : "above";
  const centre = anchor.left + anchor.width / 2 - panel.width / 2;
  const left = Math.min(Math.max(EDGE, centre), Math.max(EDGE, view.width - EDGE - panel.width));
  return { top: side === "below" ? below : above, left, side };
}

export function placeClear(
  anchor: Box,
  clear: Box,
  panel: { width: number; height: number },
  view: { width: number; height: number },
): Placement | undefined {
  const top = Math.min(Math.max(EDGE, anchor.top), Math.max(EDGE, view.height - EDGE - panel.height));
  if (clear.right + GAP + panel.width <= view.width - EDGE)
    return { top, left: clear.right + GAP, side: "right" };
  if (clear.left - GAP - panel.width >= EDGE)
    return { top, left: clear.left - GAP - panel.width, side: "left" };
  const across = place({ ...clear, left: anchor.left, width: anchor.width }, panel, view);
  const fits = across.side === "below" ? across.top + panel.height <= view.height - EDGE : across.top >= EDGE;
  return fits ? across : undefined;
}

export function Popover(props: {
  anchor: RefObject<HTMLElement | null>;
  open: boolean;
  onClose: () => void;
  label: string;
  clear?: string;
  onPointerEnter?: () => void;
  onPointerLeave?: () => void;
  children: ComponentChildren;
}) {
  const panel = useRef<HTMLDivElement>(null);
  const [at, setAt] = useState<Placement | undefined>(undefined);
  const { anchor, open, onClose, clear } = props;

  useLayoutEffect(() => {
    if (!open) {
      setAt(undefined);
      return;
    }
    panel.current?.showPopover?.();
    const measure = () => {
      const a = anchor.current?.getBoundingClientRect();
      const p = panel.current?.getBoundingClientRect();
      if (!a || !p) return;
      const view = { width: window.innerWidth, height: window.innerHeight };
      const keep = clear ? anchor.current?.closest(clear)?.getBoundingClientRect() : undefined;
      setAt((keep && placeClear(a, keep, p, view)) ?? place(a, p, view));
    };
    measure();
    window.addEventListener("resize", measure);
    window.addEventListener("scroll", measure, true);
    return () => {
      window.removeEventListener("resize", measure);
      window.removeEventListener("scroll", measure, true);
    };
  }, [open, anchor, clear]);

  useEffect(() => {
    if (!open) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") onClose();
    };
    const onDown = (e: PointerEvent) => {
      const target = e.target instanceof Node ? e.target : null;
      if (panel.current?.contains(target) || anchor.current?.contains(target)) return;
      onClose();
    };
    document.addEventListener("keydown", onKey);
    document.addEventListener("pointerdown", onDown, true);
    return () => {
      document.removeEventListener("keydown", onKey);
      document.removeEventListener("pointerdown", onDown, true);
    };
  }, [open, onClose, anchor]);

  if (!open) return null;
  return (
    <div
      ref={panel}
      class="b-popover b-glass"
      data-part="popover"
      popover="manual"
      role="dialog"
      aria-label={props.label}
      data-side={at?.side}
      data-placed={at ? "" : undefined}
      style={at ? { top: `${at.top}px`, left: `${at.left}px` } : undefined}
      onPointerEnter={props.onPointerEnter}
      onPointerLeave={props.onPointerLeave}
    >
      {props.children}
    </div>
  );
}

export const HOVER_OPEN_MS = 120;
export const HOVER_CLOSE_MS = 160;

export function useHoverOpen(): {
  open: boolean;
  setOpen: (open: boolean) => void;
  enter: () => void;
  leave: () => void;
} {
  const [open, setOpenState] = useState(false);
  const timer = useRef<number | undefined>(undefined);
  const clear = () => {
    if (timer.current !== undefined) window.clearTimeout(timer.current);
    timer.current = undefined;
  };
  useEffect(() => clear, []);
  const later = (value: boolean, ms: number) => {
    clear();
    timer.current = window.setTimeout(() => {
      timer.current = undefined;
      setOpenState(value);
    }, ms);
  };
  return {
    open,
    setOpen: (value) => {
      clear();
      setOpenState(value);
    },
    enter: () => later(true, HOVER_OPEN_MS),
    leave: () => later(false, HOVER_CLOSE_MS),
  };
}
