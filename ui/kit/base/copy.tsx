import { useContext } from "preact/hooks";
import { Icon } from "../icons";
import { strings } from "../strings";
import { KitContext, useCopy } from "../ui";

const t = strings("base.copy", {
  copy: "Copy",
  copied: "Copied",
  failed: "Not copied",
  pressKeys: "Press {keys} to copy",
  copyTrace: "Copy trace ID {id}",
});

export const COPY_CHECK_MS = 1200;

const copyKeys = (): string =>
  typeof navigator !== "undefined" && /Mac|iPhone|iPad/.test(navigator.platform ?? "") ? "⌘C" : "Ctrl+C";

export function CopyButton(props: { value: string; name?: string; text?: string; compact?: boolean }) {
  const toasts = useContext(KitContext)?.toasts;
  const { state, copy } = useCopy(props.value, COPY_CHECK_MS);
  const said =
    state === "copied" ? t("copied") : state === "failed" ? t("failed") : (props.text ?? t("copy"));
  const press = async (e: Event) => {
    e.stopPropagation();
    const done = await copy();
    if (!toasts || done === undefined) return;
    toasts.show(
      done === "copied"
        ? { kind: "note", tone: "good", title: t("copied") }
        : { kind: "note", tone: "warn", title: t("pressKeys", { keys: copyKeys() }), select: props.value },
    );
  };
  const icon = <Icon name={state === "copied" ? "check" : "copy"} size={14} />;
  if (props.text !== undefined) {
    return (
      <button
        type="button"
        class="b-button b-copy"
        data-part="copy-button"
        data-slot="button"
        data-variant="secondary"
        data-size="small"
        data-state={state}
        aria-label={props.name}
        onClick={press}
      >
        {icon}
        <span class="b-button-text" aria-live={toasts ? undefined : "polite"}>
          {said}
        </span>
      </button>
    );
  }
  return (
    <button
      type="button"
      class="b-button b-copy"
      data-part="copy-button"
      data-slot="button"
      data-variant="ghost"
      data-size="small"
      data-icon-only=""
      data-compact={props.compact ? "" : undefined}
      data-state={state}
      title={t("copy")}
      aria-label={props.name ?? t("copy")}
      onClick={press}
    >
      {icon}
      <span class="b-hidden" aria-live={toasts ? undefined : "polite"}>
        {said}
      </span>
    </button>
  );
}

export function TraceId(props: { id: string; href?: string; compact?: boolean }) {
  return (
    <span class="trace-id" data-part="trace-id">
      {props.href ? (
        <a class="trace-id-text" href={props.href} title={props.id}>
          {props.id}
        </a>
      ) : (
        <span class="trace-id-text" title={props.id}>
          {props.id}
        </span>
      )}
      <CopyButton value={props.id} name={t("copyTrace", { id: props.id })} compact={props.compact} />
    </span>
  );
}
