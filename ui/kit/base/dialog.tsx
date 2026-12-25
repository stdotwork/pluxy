import type { ComponentChildren } from "preact";
import { useEffect, useId, useRef } from "preact/hooks";
import { strings } from "../strings";

const t = strings("base.dialog", { close: "Close" });

export function Dialog(props: {
  open: boolean;
  onClose: () => void;
  title: string;
  description?: string;
  actions?: ComponentChildren;
  children?: ComponentChildren;
}) {
  const box = useRef<HTMLDialogElement>(null);
  const id = useId();
  useEffect(() => {
    const d = box.current;
    if (!d) return;
    if (props.open && !d.open) d.showModal();
    if (!props.open && d.open) d.close();
  }, [props.open]);
  return (
    // biome-ignore lint/a11y/useKeyWithClickEvents: the keyboard closes the dialog with Escape, through its cancel event
    <dialog
      ref={box}
      class="b-dialog b-glass"
      data-part="dialog"
      data-slot="dialog-popup"
      aria-labelledby={`${id}-t`}
      aria-describedby={props.description ? `${id}-d` : undefined}
      onCancel={(e) => {
        e.preventDefault();
        props.onClose();
      }}
      onClick={(e) => {
        if (e.target === box.current) props.onClose();
      }}
    >
      {props.open && (
        <div class="b-dialog-body">
          <div class="b-dialog-head">
            <h2 class="b-dialog-title" id={`${id}-t`}>
              {props.title}
            </h2>
            <button type="button" class="b-dialog-close" aria-label={t("close")} onClick={props.onClose}>
              <svg viewBox="0 0 16 16" width="14" height="14" aria-hidden="true" focusable="false">
                <path
                  d="M4 4l8 8M12 4l-8 8"
                  fill="none"
                  stroke="currentColor"
                  stroke-width="1.5"
                  stroke-linecap="round"
                />
              </svg>
            </button>
          </div>
          {props.description && (
            <p class="b-dialog-description" id={`${id}-d`}>
              {props.description}
            </p>
          )}
          {props.children}
        </div>
      )}
      {props.open && props.actions && <div class="b-dialog-actions">{props.actions}</div>}
    </dialog>
  );
}
