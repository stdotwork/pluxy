import { useRef } from "preact/hooks";
import { Icon } from "../icons";
import { strings } from "../strings";

const t = strings("base.search", { clear: "Clear search" });

export function Search(props: {
  label: string;
  value: string;
  onInput: (value: string) => void;
  placeholder?: string;
  width?: string;
  onKeyDown?: (event: KeyboardEvent) => void;
}) {
  const input = useRef<HTMLInputElement>(null);
  return (
    <span class="b-search" data-part="search" style={props.width ? { width: props.width } : undefined}>
      <Icon name="search" size={15} />
      <input
        ref={input}
        type="search"
        data-slot="input"
        aria-label={props.label}
        placeholder={props.placeholder ?? props.label}
        value={props.value}
        onInput={(e) => props.onInput(e.currentTarget.value)}
        onKeyDown={(e) => {
          if (e.key === "Escape" && props.value !== "") {
            e.preventDefault();
            props.onInput("");
            return;
          }
          props.onKeyDown?.(e);
        }}
      />
      {props.value !== "" && (
        <button
          type="button"
          class="b-search-clear"
          aria-label={t("clear")}
          onClick={() => {
            props.onInput("");
            input.current?.focus();
          }}
        >
          <Icon name="close" size={12} />
        </button>
      )}
    </span>
  );
}
