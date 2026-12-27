import { useEffect, useId, useLayoutEffect, useRef, useState } from "preact/hooks";
import { strings } from "../strings";
import type { Toast, Toasts } from "./toasts";

const t = strings("base.toast", { dismiss: "Dismiss", undo: "Undo", notifications: "Notifications" });

const ROOM_GAP = 8;

function useToastList(store: Toasts): readonly Toast[] {
  const [list, setList] = useState(store.list);
  useEffect(() => {
    setList(store.list);
    return store.subscribe(() => setList(store.list));
  }, [store]);
  return list;
}

function SelectedValue(props: { value: string }) {
  const box = useRef<HTMLParagraphElement>(null);
  useLayoutEffect(() => {
    const el = box.current;
    if (el) window.getSelection?.()?.selectAllChildren(el);
  }, [props.value]);
  return (
    <p class="b-toast-value" data-part="toast-value" ref={box}>
      {props.value}
    </p>
  );
}

function ToastCard(props: { toast: Toast; undo: () => void; dismiss: () => void }) {
  const { toast } = props;
  const titleId = useId();
  const tone = toast.kind === "undo" ? "info" : toast.tone;
  return (
    <div
      class="b-toast b-glass"
      data-part="toast"
      data-tone={tone}
      data-kind={toast.kind}
      role={tone === "bad" ? "alert" : "status"}
    >
      <span class="b-toast-mark" aria-hidden="true" />
      <div class="b-toast-text">
        {toast.kind === "note" && toast.source && (
          <p class="b-toast-source" data-part="toast-source">
            {toast.source}
          </p>
        )}
        <p class="b-toast-title" id={titleId}>
          {toast.title}
        </p>
        {toast.body && <p class="b-toast-body">{toast.body}</p>}
        {toast.kind === "note" && toast.select !== undefined && <SelectedValue value={toast.select} />}
      </div>
      <div class="b-toast-actions">
        {toast.kind === "undo" && (
          <button type="button" class="b-toast-undo" aria-describedby={titleId} onClick={props.undo}>
            {t("undo")}
          </button>
        )}
        <button type="button" class="b-toast-dismiss" aria-label={t("dismiss")} onClick={props.dismiss}>
          <svg viewBox="0 0 16 16" width="12" height="12" aria-hidden="true" focusable="false">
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
    </div>
  );
}

function useRoom(stack: { current: HTMLElement | null }, shown: number) {
  useLayoutEffect(() => {
    const el = stack.current;
    const root = document.documentElement;
    if (!el || shown === 0 || typeof ResizeObserver !== "function") return;
    const measure = () =>
      root.style.setProperty("--toast-room", `${Math.ceil(el.offsetHeight + ROOM_GAP)}px`);
    measure();
    const kept = document.activeElement;
    if (kept && kept !== document.body && !el.contains(kept)) kept.scrollIntoView?.({ block: "nearest" });
    const sized = new ResizeObserver(measure);
    sized.observe(el);
    return () => {
      sized.disconnect();
      root.style.removeProperty("--toast-room");
    };
  }, [shown]);
}

export function ToastStack(props: { store: Toasts }) {
  const { store } = props;
  const list = useToastList(store);
  const stack = useRef<HTMLElement>(null);
  useRoom(stack, list.length);
  const hovered = useRef(false);
  useLayoutEffect(() => () => store.resume(), [store]);
  useLayoutEffect(() => {
    if (!list.length) hovered.current = false;
    if (!hovered.current && !stack.current?.contains(document.activeElement)) store.resume();
  }, [list, store]);
  const cameFrom = useRef<HTMLElement>(undefined);
  const giveFocusBack = () => {
    if (!stack.current?.contains(document.activeElement)) return;
    const back = cameFrom.current?.isConnected ? cameFrom.current : document.querySelector<HTMLElement>("h1");
    back?.focus({ preventScroll: true });
  };
  return (
    <section
      ref={stack}
      class="b-toast-stack"
      data-part="toast-stack"
      aria-label={t("notifications")}
      onPointerEnter={() => {
        hovered.current = true;
        store.pause();
      }}
      onPointerLeave={(e) => {
        hovered.current = false;
        if (!e.currentTarget.contains(document.activeElement)) store.resume();
      }}
      onFocusIn={(e) => {
        const from = e.relatedTarget;
        if (from instanceof HTMLElement && !e.currentTarget.contains(from)) cameFrom.current = from;
        store.pause();
      }}
      onFocusOut={(e) => {
        if (e.relatedTarget instanceof Node && e.currentTarget.contains(e.relatedTarget)) return;
        if (!hovered.current) store.resume();
      }}
    >
      {list.map((toast) => (
        <ToastCard
          key={toast.id}
          toast={toast}
          undo={() => {
            giveFocusBack();
            store.undo(toast.id);
          }}
          dismiss={() => {
            giveFocusBack();
            store.dismiss(toast.id);
          }}
        />
      ))}
    </section>
  );
}
