import type { ComponentChildren } from "preact";
import { useRef } from "preact/hooks";

export function Kept(props: { by: readonly unknown[]; children: () => ComponentChildren }) {
  const { by } = props;
  const had = useRef<{ by: readonly unknown[]; view: ComponentChildren }>(undefined);
  if (had.current?.by.length !== by.length || by.some((x, i) => !Object.is(x, had.current?.by[i])))
    had.current = { by, view: props.children() };
  return <>{had.current.view}</>;
}
