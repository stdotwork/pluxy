import type { ComponentChildren } from "preact";
import { useEffect, useId, useLayoutEffect, useRef } from "preact/hooks";

export function ConfigDialog(props: { title: string; close: () => void; children: ComponentChildren }) {
  const ref = useRef<HTMLDialogElement>(null);
  const id = useId();
  // Escape must reach this dialog before the surrounding Settings panel can handle it.
  useLayoutEffect(() => {
    const dialog = ref.current;
    const opener = document.activeElement;
    dialog?.showModal();
    return () => {
      dialog?.close();
      if (opener instanceof HTMLElement && opener !== document.body && opener.isConnected) opener.focus();
    };
  }, []);
  return (
    <dialog
      ref={ref}
      data-part="dialog"
      data-slot="dialog-popup"
      class="config-dialog"
      aria-labelledby={id}
      onCancel={(e) => {
        e.preventDefault();
        props.close();
      }}
    >
      <h2 id={id}>{props.title}</h2>
      {props.children}
    </dialog>
  );
}

export function ConfigDiff(props: { children: ComponentChildren }) {
  const diff = useRef<HTMLPreElement>(null);
  useEffect(() => {
    const first = diff.current?.querySelector<HTMLElement>("[data-change]");
    if (first && diff.current)
      diff.current.scrollTop = Math.max(
        0,
        first.offsetTop - diff.current.offsetTop - diff.current.clientHeight / 3,
      );
  }, []);
  return (
    <pre data-part="diff" class="config-diff" ref={diff}>
      {props.children}
    </pre>
  );
}
