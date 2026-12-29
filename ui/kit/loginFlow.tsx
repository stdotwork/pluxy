import type { ComponentChildren, TargetedInputEvent } from "preact";
import { useEffect, useId, useLayoutEffect, useRef, useState } from "preact/hooks";
import { type Login, type LoginError, type LoginInput, type LoginMethod, problem } from "./api";
import type { Reply } from "./host";
import { Icon } from "./icons";
import { providerName } from "./parts";
import { usePrivacy } from "./privacy";
import { strings } from "./strings";
import { Button, Notice, useCopy, useKit } from "./ui";

const t = strings("loginFlow", {
  moreOptions: "More options",
  loadFromFile: "Load from file",
  readFailed: "Could not read the file. Choose it again.",
  notText: "That file is not text. Choose a text file.",
  continue: "Continue",
  generating: "Generating sign-in link…",
  waiting: "Waiting for sign-in…",
  checking: "Checking it with the service…",
  authorize: "Open the sign-in page and sign in there.",
  device: "Enter this code on the sign-in page",
  copyCode: "Copy code",
  open: "Open sign-in page",
  copy: "Copy link",
  copied: "Copied",
  copyFailed: "Could not copy. Select and copy the text instead.",
  pasteAddress: "Paste the address you land on",
  stepSignIn: "Open the sign-in page and sign in.",
  stepPageFails:
    "Your browser then shows a page that cannot be reached. That is expected: pluxy runs on another computer.",
  stepPaste: "Copy that page's whole address from the address bar and paste it here.",
  pageAddress: "Address of the page that could not be reached",
  finish: "Finish sign-in",
  pageUnreachable: "Page could not be reached?",
  remaining: "Time left: {time}",
  failed: "Sign-in did not finish: {reason}",
  alreadyRunning: "A sign-in for this account is already running.",
  cancelFailed: "Could not cancel the sign-in that is still running: {reason}",
  cancelRunning: "Cancel the running sign-in and start again",
  differentAccount:
    "That was a different {provider} account, so this one keeps its old sign-in. To use the other one, add it as a new account.",
  sameAccount:
    "pluxy already has this {provider} account, so no second one was added. You can put this sign-in on the account pluxy has.",
  updateExisting: "Update its sign-in",
  updating: "Updating…",
  details: "Details",
  noReason: "No reason given.",
  wasCancelled: "It was cancelled.",
  invalidReply: "pluxy returned no sign-in data. Try again.",
  pollStopped: "Could not check the sign-in three times in a row. {reason}",
  tryAgain: "Try again",
  cancel: "Cancel",
  back: "Back",
  cancelling: "Cancelling…",
});

export function textOfFile(bytes: ArrayBuffer): string | undefined {
  try {
    const text = new TextDecoder("utf-8", { fatal: true }).decode(bytes);
    return text.includes("\0") ? undefined : text;
  } catch {
    return undefined;
  }
}

function LoginField(props: {
  field: LoginInput;
  value: string;
  disabled: boolean;
  onChange(value: string): void;
  onReading(reading: boolean): void;
}) {
  const file = useRef<HTMLInputElement>(null);
  const controlId = useId();
  const [reading, setReading] = useState(false);
  const [error, setError] = useState<string>();
  const label = props.field.label || props.field.name;
  const control = {
    id: controlId,
    autoComplete: props.field.secret ? "new-password" : "off",
    spellcheck: false,
    required: !props.field.optional,
    disabled: props.disabled || reading,
    value: props.value,
    onInput: (e: TargetedInputEvent<HTMLInputElement>) => props.onChange(e.currentTarget.value),
  };
  return (
    <div class="stack" data-part="field">
      <label class="field" for={controlId}>
        <span class="label">{label}</span>
        {props.field.secret ? (
          <input data-slot="input" type="password" {...control} />
        ) : (
          <input data-slot="input" type="text" {...control} />
        )}
      </label>
      {props.field.secret && (
        <div>
          <input
            ref={file}
            type="file"
            hidden
            aria-label={t("loadFromFile")}
            disabled={props.disabled || reading}
            onChange={async (e) => {
              const input = e.currentTarget;
              const selected = input.files?.[0];
              input.value = "";
              if (!selected) return;
              if (selected.size > 1024 * 1024) {
                setError(t("readFailed"));
                return;
              }
              setReading(true);
              props.onReading(true);
              setError(undefined);
              try {
                const text = textOfFile(await selected.arrayBuffer());
                if (text === undefined) setError(t("notText"));
                else props.onChange(text);
              } catch {
                setError(t("readFailed"));
              } finally {
                setReading(false);
                props.onReading(false);
              }
            }}
          />
          <Button variant="quiet" disabled={props.disabled || reading} onClick={() => file.current?.click()}>
            {t("loadFromFile")}
          </Button>
        </div>
      )}
      {error && <Notice tone="danger">{error}</Notice>}
    </div>
  );
}

function LoginFields(props: {
  fields: LoginInput[];
  values: Record<string, string>;
  disabled: boolean;
  onChange(name: string, value: string): void;
  onReading(name: string, reading: boolean): void;
}) {
  const field = (f: LoginInput) => (
    <LoginField
      key={f.name}
      field={f}
      value={props.values[f.name] ?? ""}
      disabled={props.disabled}
      onChange={(value) => props.onChange(f.name, value)}
      onReading={(reading) => props.onReading(f.name, reading)}
    />
  );
  const aside = props.fields.filter((f) => f.optional && !f.secret);
  return (
    <>
      {props.fields.filter((f) => !f.optional || f.secret).map(field)}
      {aside.length > 0 && (
        <details class="login-more" data-part="more-options">
          <summary>{t("moreOptions")}</summary>
          <div class="stack">{aside.map(field)}</div>
        </details>
      )}
    </>
  );
}

function safeLink(raw?: string): string | undefined {
  if (!raw) return;
  try {
    const url = new URL(raw);
    if (url.protocol === "https:" || url.protocol === "http:") return raw;
  } catch {}
}

function CopyButton(props: { value: string; children: string }) {
  const { state, copy } = useCopy(props.value);
  return (
    <>
      <Button onClick={copy}>
        <Icon name={state === "copied" ? "check" : "copy"} size={14} />
        {state === "copied" ? t("copied") : props.children}
      </Button>
      {state === "failed" && <Notice tone="danger">{t("copyFailed")}</Notice>}
    </>
  );
}

export interface LoginFlowProps {
  extension: string;
  method: LoginMethod;
  existingAccountId?: string;
  identities?: readonly string[];
  keptInputs?: string[];
  quotaOnly?: boolean;
  onlyHere?: boolean;
  beforeSubmit?: ComponentChildren;
  loginProxy?: string;
  keepProxy?: boolean;
  replacing?: boolean;
  leave?: "cancel" | "back" | "none";
  beforeStart?(): boolean;
  onSuccess(accountId: string, updated?: boolean, login?: Login): void;
  onReset(): void;
}

const RESTART_TRIES = 15;

export function optionalInput(field: LoginInput, kept: string[]): boolean {
  return field.optional === true || (!field.secret && kept.includes(field.name));
}

export const needsForm = (method: LoginMethod): boolean =>
  !(method.inputs ?? []).every((field) => field.optional === true);

const isEnded = (login: Login | undefined) => login?.state === "failed" || login?.state === "cancelled";

export function signInRunning(r: Reply<unknown>): boolean {
  return r.status === 409 && r.error?.code === "login_running";
}

export function runningLogin(r: Reply<unknown>): string | undefined {
  return signInRunning(r) ? r.error?.login || undefined : undefined;
}

export function differentAccount(error?: LoginError): boolean {
  return error?.code === "different_account";
}

export function sameAccount(login?: Login): boolean {
  return login?.state === "failed" && login.error?.code === "same_account" && !!login.same_as;
}

export type BrowserView = "remote" | "finishes-itself" | "paste";

export function browserView(given: {
  fromThisComputer?: boolean;
  inputs: readonly LoginInput[];
}): BrowserView {
  const { fromThisComputer, inputs } = given;
  if (inputs.length === 0) return "paste";
  if (fromThisComputer === false) return "remote";
  return inputs.every((field) => field.optional === true) ? "finishes-itself" : "paste";
}

function pasteField(field: LoginInput): LoginInput {
  return { ...field, optional: false, label: field.name === "redirect_url" ? t("pageAddress") : field.label };
}

export function LoginFlow(props: LoginFlowProps) {
  const leave = props.leave ?? "cancel";
  const { api, unauthorized } = useKit();
  const p = usePrivacy();
  const [values, setValues] = useState<Record<string, string>>({});
  const [reading, setReading] = useState<Record<string, boolean>>({});
  const [answer, setAnswer] = useState<Record<string, string>>({});
  const [retried, setRetried] = useState(false);
  const [lead, setLead] = useState<string>();
  const answered = useRef(false);
  const [login, setLogin] = useState<Login>();
  const [busy, setBusy] = useState(false);
  const [cancelling, setCancelling] = useState(false);
  const [starting, setStarting] = useState(false);
  const [error, setError] = useState<string>();
  const [pollError, setPollError] = useState<string>();
  const [pollStopped, setPollStopped] = useState<{ reason: string; repeated: boolean }>();
  const [startError, setStartError] = useState<string>();
  const [blocking, setBlocking] = useState<string>();
  const [deadline, setDeadline] = useState<number>();
  const [now, setNow] = useState(Date.now());
  const live = useRef(true);
  const operation = useRef(0);
  const started = useRef(false);
  const promptKey = useRef("");
  const succeeded = useRef<string | undefined>(undefined);
  const updated = useRef(false);
  const locked = useRef(false);
  const success = useRef(props.onSuccess);
  const waiting = useRef<string | undefined>(undefined);
  const cancelApi = useRef(api);
  cancelApi.current = api;
  const root = useRef<HTMLElement>(null);
  success.current = props.onSuccess;
  const identities = [...(props.identities ?? []), props.existingAccountId, login?.account, login?.same_as];
  const mask = (text: string | undefined) => p.text(text, identities);
  const kept = props.keptInputs ?? [];
  const inputs = (props.method.inputs ?? []).map((field) => ({
    ...field,
    optional: optionalInput(field, kept),
  }));
  const startsAtOnce = !needsForm(props.method);
  const readingFile = Object.values(reading).some(Boolean);
  const fileReading = (name: string, active: boolean) => setReading((all) => ({ ...all, [name]: active }));

  useEffect(() => {
    live.current = true;
    const leave = () => {
      const running = waiting.current;
      if (!running) return;
      waiting.current = undefined;
      void Promise.resolve(cancelApi.current.cancelLogin(running)).catch(() => {});
    };
    addEventListener("pagehide", leave);
    return () => {
      removeEventListener("pagehide", leave);
      live.current = false;
      operation.current++;
      leave();
    };
  }, []);

  const accept = (next: Login) => {
    waiting.current = next.state === "pending" ? next.id : undefined;
    setLogin(next);
    if (!isEnded(next)) setValues({});
    const key = JSON.stringify(next.prompt) ?? "";
    if (key !== promptKey.current) {
      promptKey.current = key;
      const again = answered.current && next.prompt !== undefined;
      answered.current = false;
      setRetried(again);
      if (!again) setLead(next.prompt?.message);
      setAnswer({});
      setDeadline(next.prompt?.expires_in ? Date.now() + next.prompt.expires_in * 1000 : undefined);
      setNow(Date.now());
    }
    if (next.state === "done" && succeeded.current !== next.id) {
      succeeded.current = next.id;
      success.current(next.account, updated.current, next);
    }
  };
  const replyError = (reply: Reply<unknown>) => {
    if (reply.status === 401) {
      unauthorized();
      return true;
    }
    return false;
  };

  const send = () =>
    props.existingAccountId
      ? api.signInAgain(props.existingAccountId, props.method.method, values, props.loginProxy)
      : api.startLogin({
          extension: props.extension,
          method: props.method.method,
          input: values,
          ...(props.onlyHere ? { only_here: true } : {}),
          ...(props.quotaOnly ? { quota_only: true } : {}),
          ...(props.loginProxy ? { login_proxy_url: props.loginProxy } : {}),
          ...(props.loginProxy && props.keepProxy ? { proxy_url: props.loginProxy } : {}),
        });

  const start = async () => {
    if (locked.current || (login && !isEnded(login)) || readingFile || props.beforeStart?.() === false)
      return;
    locked.current = true;
    setStarting(true);
    setLogin(undefined);
    setStartError(undefined);
    setBlocking(undefined);
    const version = ++operation.current;
    try {
      let r = await send();
      for (let tries = 0; props.replacing && signInRunning(r) && tries < RESTART_TRIES; tries++) {
        const running = runningLogin(r);
        if (running) {
          const cancelled = await api.cancelLogin(running);
          if (!live.current || version !== operation.current || replyError(cancelled)) return;
          const refusal = cancelled.status === 404 ? undefined : problem(cancelled);
          if (refusal) {
            setBlocking(running);
            setStartError(t("cancelFailed", { reason: refusal }));
            return;
          }
        }
        await new Promise((resolve) => setTimeout(resolve, 1000));
        if (!live.current || version !== operation.current) return;
        r = await send();
      }
      if (!live.current) {
        if (r.body?.login?.state === "pending") void api.cancelLogin(r.body.login.id);
        return;
      }
      if (version !== operation.current) return;
      if (replyError(r)) return;
      const why = problem(r);
      if (why || !r.body?.login) {
        setStartError(signInRunning(r) ? t("alreadyRunning") : (why ?? t("invalidReply")));
        if (props.replacing) setBlocking(runningLogin(r));
      } else accept(r.body.login);
    } finally {
      if (live.current && version === operation.current) {
        setStarting(false);
        locked.current = false;
      }
    }
  };

  useEffect(() => {
    if (!started.current && startsAtOnce) {
      started.current = true;
      void start();
    }
  }, []);

  useEffect(() => {
    if (login?.state !== "pending" || pollStopped) return;
    let disposed = false;
    let timer: ReturnType<typeof setTimeout> | undefined;
    let fetching = false;
    let failures = 0;
    let stopped = false;
    const poll = async () => {
      if (disposed || stopped || document.visibilityState !== "visible" || fetching) return;
      fetching = true;
      const version = operation.current;
      try {
        const r = await api.login(login.id);
        if (disposed || !live.current || version !== operation.current) return;
        if (replyError(r)) return;
        const why = problem(r) ?? (!r.body?.login ? t("invalidReply") : undefined);
        if (why) {
          failures++;
          if (r.status === 404 || failures >= 3) {
            stopped = true;
            setPollStopped({ reason: why, repeated: r.status !== 404 });
            setPollError(undefined);
          } else setPollError(why);
        } else if (r.body?.login) {
          failures = 0;
          setPollError(undefined);
          stopped = r.body.login.state !== "pending";
          accept(r.body.login);
        }
      } finally {
        fetching = false;
        if (!disposed && !stopped && document.visibilityState === "visible")
          timer = setTimeout(poll, 2000 * 2 ** failures);
      }
    };
    const visibility = () => {
      clearTimeout(timer);
      if (document.visibilityState === "visible") {
        setNow(Date.now());
        void poll();
      }
    };
    if (document.visibilityState === "visible") timer = setTimeout(poll, 2000);
    document.addEventListener("visibilitychange", visibility);
    return () => {
      disposed = true;
      clearTimeout(timer);
      document.removeEventListener("visibilitychange", visibility);
    };
  }, [login?.id, login?.state, pollStopped, api, unauthorized]);

  useEffect(() => {
    if (!deadline || login?.state !== "pending" || pollStopped) return;
    const timer = setInterval(() => {
      if (document.visibilityState === "visible") setNow(Date.now());
    }, 1000);
    return () => clearInterval(timer);
  }, [deadline, login?.state, pollStopped]);

  const submit = async () => {
    if (!login || locked.current || readingFile) return;
    locked.current = true;
    setBusy(true);
    setError(undefined);
    const version = ++operation.current;
    answered.current = true;
    try {
      const r = await api.submitLoginInput(login.id, answer);
      if (!live.current || version !== operation.current || replyError(r)) return;
      const why = problem(r);
      setError(why);
      if (why) answered.current = false;
      else setAnswer({});
    } finally {
      if (live.current && version === operation.current) {
        setBusy(false);
        locked.current = false;
      }
    }
  };
  const cancel = async () => {
    if (!login || locked.current) return;
    locked.current = true;
    setBusy(true);
    setCancelling(true);
    setError(undefined);
    const version = ++operation.current;
    try {
      const r = await api.cancelLogin(login.id);
      if (!live.current || version !== operation.current || replyError(r)) return;
      const why = problem(r);
      setError(why);
      if (why) return;
      waiting.current = undefined;
      const after = await api.login(login.id);
      if (!live.current || version !== operation.current || replyError(after)) return;
      if (after.body?.login?.state === "done" && !problem(after)) accept(after.body.login);
      else props.onReset();
    } finally {
      if (live.current && version === operation.current) {
        setBusy(false);
        setCancelling(false);
        locked.current = false;
      }
    }
  };

  const updateExisting = async () => {
    if (!login || locked.current) return;
    locked.current = true;
    setBusy(true);
    setError(undefined);
    const version = ++operation.current;
    try {
      const r = await api.updateAccountFromLogin(login.id);
      if (!live.current || version !== operation.current || replyError(r)) return;
      const why = problem(r) ?? (!r.body?.login ? t("invalidReply") : undefined);
      if (why) setError(why);
      else if (r.body?.login) {
        updated.current = true;
        accept(r.body.login);
      }
    } finally {
      if (live.current && version === operation.current) {
        setBusy(false);
        locked.current = false;
      }
    }
  };

  const prompt = login?.state === "pending" && !pollStopped ? login.prompt : undefined;
  const url =
    safeLink(prompt?.kind === "browser" ? prompt.url : prompt?.verification_uri_complete) ??
    safeLink(prompt?.verification_uri);
  const promptInputs =
    prompt?.inputs ??
    (prompt?.kind === "browser" ? [{ name: "redirect_url", label: t("pasteAddress") }] : []);
  const view =
    prompt?.kind === "browser"
      ? browserView({ fromThisComputer: login?.from_this_computer, inputs: promptInputs })
      : undefined;
  const pasting = view === "remote" || view === "finishes-itself";
  const answering = promptInputs.length > 0 && view !== "finishes-itself";
  const remaining = Math.max(0, Math.ceil(((deadline ?? now) - now) / 1000));
  const ended = isEnded(login);
  const terminalFailure = ended || startError || pollStopped;
  const reason =
    pollStopped?.reason ??
    startError ??
    (login?.state === "cancelled" ? t("wasCancelled") : login?.error?.message);
  const other = ended && !!props.existingAccountId && differentAccount(login?.error);
  const same = !props.existingAccountId && sameAccount(login);
  const formAgain = !startsAtOnce && !other && !same && !pollStopped && (ended || !!startError) && !starting;
  const showForm = !startsAtOnce && !starting && !pollStopped && (!login || formAgain) && !other && !same;
  const failure = terminalFailure && (
    <Notice tone={same ? "muted" : "danger"}>
      {other
        ? t("differentAccount", { provider: providerName(props.extension) })
        : same
          ? t("sameAccount", { provider: providerName(props.extension) })
          : pollStopped?.repeated
            ? t("pollStopped", { reason: mask(reason) ?? t("noReason") })
            : t("failed", { reason: mask(reason) ?? t("noReason") })}
    </Notice>
  );
  const focusState = [
    starting,
    login?.state,
    promptKey.current,
    error,
    pollError,
    startError,
    pollStopped,
  ].join("/");
  useLayoutEffect(() => {
    const element = root.current;
    if (!element) return;
    const focused = element.ownerDocument.activeElement;
    if (focused?.tagName === "INPUT" && focused.closest?.('[data-part="login-proxy"]')) return;
    const target =
      (error || pollError) && !terminalFailure
        ? element.querySelector<HTMLElement>('[role="alert"]')
        : ([...element.querySelectorAll<HTMLElement>("input:not([hidden]):not(:disabled)")].find(
            (input) => !input.closest("details:not([open])"),
          ) ??
          (prompt?.kind === "device"
            ? element.querySelector<HTMLElement>("[data-login-cancel] button")
            : null) ??
          element.querySelector<HTMLElement>("button:not(:disabled)") ??
          element.querySelector<HTMLElement>('[role="status"], [role="alert"]'));
    if (target) {
      if (target.matches('[role="status"], [role="alert"]')) target.tabIndex = -1;
      target.focus();
    }
  }, [focusState]);
  const timeLeft = deadline !== undefined && (
    <p class="login-time muted">
      <Icon name="clock" size={14} />
      {t("remaining", {
        time: `${Math.floor(remaining / 60)}:${String(remaining % 60).padStart(2, "0")}`,
      })}
    </p>
  );
  const answerForm = promptInputs.length > 0 && (
    <form
      class="stack"
      data-part={prompt?.kind === "browser" ? "paste-redirect" : undefined}
      onSubmit={(e) => {
        e.preventDefault();
        void submit();
      }}
    >
      {pasting && retried && prompt?.message && <Notice tone="danger">{mask(prompt.message)}</Notice>}
      <LoginFields
        key={promptKey.current}
        fields={pasting ? promptInputs.map(pasteField) : promptInputs}
        values={answer}
        disabled={busy}
        onReading={fileReading}
        onChange={(name, value) => setAnswer((all) => ({ ...all, [name]: value }))}
      />
      <div>
        <Button type="submit" variant="primary" disabled={busy || readingFile}>
          {t(pasting ? "finish" : "continue")}
        </Button>
      </div>
    </form>
  );
  return (
    <section ref={root} class="login-flow stack" data-part="flow">
      {showForm && (
        <form
          class="stack"
          onSubmit={(e) => {
            e.preventDefault();
            void start();
          }}
        >
          {formAgain && failure}
          <LoginFields
            fields={inputs}
            values={values}
            disabled={starting}
            onReading={fileReading}
            onChange={(name, value) => setValues((all) => ({ ...all, [name]: value }))}
          />
          {props.beforeSubmit}
          <div class="actions">
            <Button type="submit" variant="primary" disabled={readingFile}>
              {t("continue")}
            </Button>
            {leave !== "none" && <Button onClick={props.onReset}>{t(leave)}</Button>}
          </div>
        </form>
      )}
      {starting && (
        <div class="login-wait">
          <Notice tone="muted">
            {t(
              props.method.kind === "browser"
                ? "generating"
                : props.method.kind === "api_key"
                  ? "checking"
                  : "waiting",
            )}
          </Notice>
          <div data-login-cancel="">
            <Button onClick={props.onReset}>{t("cancel")}</Button>
          </div>
        </div>
      )}
      {prompt && (
        <>
          {view === "remote" ? (
            <ol class="login-steps">
              <li>{t("stepSignIn")}</li>
              <li>{t("stepPageFails")}</li>
              <li>{t("stepPaste")}</li>
            </ol>
          ) : view === "finishes-itself" ? (
            <p>{lead ? mask(lead) : t("authorize")}</p>
          ) : prompt.message ? (
            <p>{mask(prompt.message)}</p>
          ) : (
            (prompt.kind === "browser" || prompt.kind === "device") && (
              <p>{t(prompt.kind === "browser" ? "authorize" : "device")}</p>
            )
          )}
          {prompt.kind === "device" && prompt.user_code && (
            <div class="login-code">
              <strong class="mono" data-part="device-code" aria-live="polite" aria-atomic="true">
                {prompt.user_code}
              </strong>
              <CopyButton value={prompt.user_code}>{t("copyCode")}</CopyButton>
            </div>
          )}
          <div class="actions">
            {url && (
              <>
                <Button
                  variant={answering ? undefined : "primary"}
                  onClick={() => {
                    window.open(url, "_blank", "noopener,noreferrer");
                  }}
                >
                  <Icon name="external" size={14} />
                  {t("open")}
                </Button>
                {prompt.kind === "browser" && <CopyButton value={url}>{t("copy")}</CopyButton>}
              </>
            )}
          </div>
          {view !== "remote" && timeLeft}
          {view === "finishes-itself" ? (
            <details key={retried ? promptKey.current : "first"} class="login-more" open={retried}>
              <summary>{t("pageUnreachable")}</summary>
              {answerForm}
            </details>
          ) : (
            answerForm
          )}
          {view === "remote" && timeLeft}
        </>
      )}
      {login?.state === "pending" && !pollStopped && (
        <div class="login-wait">
          {view !== "remote" && <Notice tone="muted">{t("waiting")}</Notice>}
          <div data-login-cancel="">
            <Button onClick={() => void cancel()} disabled={busy}>
              {cancelling ? t("cancelling") : t("cancel")}
            </Button>
          </div>
        </div>
      )}
      {error && <Notice tone="danger">{mask(error)}</Notice>}
      {pollError && <Notice tone="danger">{mask(pollError)}</Notice>}
      {terminalFailure && !formAgain && (
        <>
          {failure}
          {(other || same) && reason && (
            <details class="login-details" data-part="login-details">
              <summary>{t("details")}</summary>
              <pre class="mono">{mask(reason)}</pre>
            </details>
          )}
          <div class="actions">
            {same && (
              <Button variant="primary" onClick={() => void updateExisting()} disabled={busy}>
                {busy ? t("updating") : t("updateExisting")}
              </Button>
            )}
            {blocking && <Button onClick={() => void start()}>{t("cancelRunning")}</Button>}
            <Button onClick={props.onReset}>{t(same ? "cancel" : "tryAgain")}</Button>
          </div>
        </>
      )}
    </section>
  );
}
