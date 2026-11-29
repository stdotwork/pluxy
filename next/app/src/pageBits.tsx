import type { ComponentChildren } from "preact";
import { useId } from "preact/hooks";
import type { Reply } from "../../ui/kit/host";
import { usePrivacy } from "../../ui/kit/privacy";
import { strings } from "../../ui/kit/strings";

const t = strings("pageBits", { details: "Details" });

export function Intro(props: { children: ComponentChildren }) {
  return <p class="page-intro">{props.children}</p>;
}

export function Details(props: { text: string }) {
  const p = usePrivacy();
  return (
    <details class="page-details">
      <summary>{t("details")}</summary>
      <pre class="mono">{p.text(props.text)}</pre>
    </details>
  );
}

export function TextField(props: {
  label: string;
  value: string;
  onInput: (value: string) => void;
  lines?: boolean;
  placeholder?: string;
  data?: string;
}) {
  const id = useId();
  const onInput = (e: { currentTarget: HTMLInputElement | HTMLTextAreaElement }) =>
    props.onInput(e.currentTarget.value);
  return (
    <div class="field" data-part="field">
      <label class="label" for={id}>
        {props.label}
      </label>
      {props.lines ? (
        <textarea id={id} rows={3} spellcheck={false} value={props.value} onInput={onInput} />
      ) : (
        <input
          id={id}
          type="text"
          data-part={props.data}
          autocomplete="off"
          spellcheck={false}
          placeholder={props.placeholder}
          value={props.value}
          onInput={onInput}
        />
      )}
    </div>
  );
}

export const wasCancelled = (message?: string): boolean => !!message && /\bcancell?ed\b/i.test(message);

export const askFirst = (call: () => Promise<Reply<unknown>>) => async (): Promise<Reply<unknown>> => {
  const r = await call();
  return wasCancelled(r.error?.message) ? { status: 200 } : r;
};
