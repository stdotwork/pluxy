import type { ComponentChildren } from "preact";
import { useId, useLayoutEffect, useRef, useState } from "preact/hooks";
import { Icon } from "./icons";
import { strings } from "./strings";
import { Notice } from "./ui";

const t = strings("loginProxy", {
  title: "Sign in through a proxy",
  address: "Proxy address",
  help: "Leave this blank unless your network requires a proxy. Paste the address your administrator gave you, or enter direct to sign in without a proxy. By default, pluxy uses it only for this sign-in.",
  invalid: "Use an http, https, socks5 or socks5h address, such as socks5://127.0.0.1:1080",
  keep: "Keep using it for this account's requests",
});

const PROXY_URL =
  /^(?:https?|socks5h?):\/\/(?:[\w\-.~!$&'()*+,;=%@:]*@)?(?:\[[\da-f:.]+(?:%25(?:[\w\-.~!$&'()*+,;=:<>"]|%[\da-f]{2})+)?\]|[^\s/?#@:[\]<>"\\^`{|}%]+)(?::(\d*))?\/?\??#?$/i;

export function validProxy(value: string): boolean {
  const address = value.trim();
  if (address === "" || /^(?:direct|none)$/i.test(address)) return true;
  const match = PROXY_URL.exec(address);
  if (!match || /%(?![\da-f]{2})/i.test(address)) return false;
  const port = match[1];
  return !port || (Number(port) >= 1 && Number(port) <= 65535);
}

export function useLoginProxy() {
  const [typed, setTyped] = useState("");
  const [keep, setKeep] = useState(false);
  const [refusals, setRefusals] = useState(0);
  return {
    typed,
    url: typed.trim(),
    keep,
    refusals,
    setKeep,
    type(value: string) {
      setTyped(value);
      setRefusals(0);
    },
    ready(): boolean {
      if (validProxy(typed)) return true;
      setRefusals((n) => n + 1);
      return false;
    },
    clear() {
      setTyped("");
      setKeep(false);
      setRefusals(0);
    },
  };
}

export function LoginProxy(props: {
  proxy: ReturnType<typeof useLoginProxy>;
  offerKeep?: boolean;
  children?: ComponentChildren;
}) {
  const { proxy } = props;
  const [open, setOpen] = useState(false);
  const field = useRef<HTMLInputElement>(null);
  const controlId = useId();
  const helpId = useId();
  useLayoutEffect(() => {
    if (proxy.refusals > 0) setOpen(true);
  }, [proxy.refusals]);
  useLayoutEffect(() => {
    if (proxy.refusals > 0 && open) field.current?.focus();
  }, [proxy.refusals, open]);
  return (
    <details class="login-more" data-part="login-proxy" open={open}>
      {/* biome-ignore lint/a11y/noStaticElementInteractions: a summary is the disclosure's own button, which Enter and Space click */}
      <summary
        onClick={(e) => {
          e.preventDefault();
          setOpen(!open);
        }}
      >
        <Icon name="server" size={14} />
        {t("title")}
        <span class="login-more-chevron" aria-hidden="true">
          <Icon name="chevron" size={14} />
        </span>
      </summary>
      {open && (
        <div class="stack">
          <label class="field" for={controlId}>
            <span class="label">{t("address")}</span>
            <input
              ref={field}
              id={controlId}
              data-slot="input"
              type="text"
              autocomplete="off"
              spellcheck={false}
              placeholder="socks5://127.0.0.1:1080"
              aria-describedby={helpId}
              aria-invalid={proxy.refusals > 0 ? "true" : undefined}
              value={proxy.typed}
              onInput={(e) => proxy.type(e.currentTarget.value)}
            />
          </label>
          <p class="hint" id={helpId}>
            {t("help")}
          </p>
          {proxy.refusals > 0 && <Notice tone="danger">{t("invalid")}</Notice>}
          {props.offerKeep && (
            <label class="check">
              <input
                type="checkbox"
                checked={proxy.keep}
                onChange={(e) => proxy.setKeep(e.currentTarget.checked)}
              />
              {t("keep")}
            </label>
          )}
          {props.children}
        </div>
      )}
    </details>
  );
}
