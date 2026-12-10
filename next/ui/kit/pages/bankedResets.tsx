import { useEffect, useRef, useState } from "preact/hooks";
import { type Account, problem, type QuotaReply, type QuotaReset, type UseResetReply } from "../api";
import { usePrivacy } from "../privacy";
import { rich, strings } from "../strings";
import { Button, Notice, useKit, when } from "../ui";
import { ConfigDialog } from "./configDialog";

const t = strings("bankedResets", {
  title: "Banked resets",
  fallbackName: "Reset",
  left: "{count} uses left",
  expires: "Expires {date}",
  use: "Use",
  confirmTitle: "Use this reset?",
  confirmText: "{reset} will reset limits on {account}. It cannot be undone.",
  confirm: "Use reset",
  cancel: "Cancel",
  tryAgain: "Try again",
  unknown: "pluxy does not know whether the reset was used. Try again: it is never used twice.",
  used: "The reset was used.",
  usedWith: "The reset was used: {message}",
  notNeeded: "Nothing to reset right now; the reset was not used.",
  unavailable: "This reset can't be used now",
  unavailableWith: "This reset can't be used now: {message}",
});

type Result = { tone: "ok" | "info" | "warn"; text: string };

export function resetName(r: QuotaReset): string {
  return r.label?.trim() || r.id || t("fallbackName");
}

export function resultOf(r: UseResetReply): Result {
  const message = r.message?.trim();
  switch (r.outcome) {
    case "used":
    case "already_used":
      return { tone: "ok", text: message ? t("usedWith", { message }) : t("used") };
    case "not_needed":
      return { tone: "info", text: t("notNeeded") };
    case "unavailable":
      return { tone: "warn", text: message ? t("unavailableWith", { message }) : t("unavailable") };
  }
}

export function BankedResets(props: {
  account: Account;
  name: string;
  resets: QuotaReset[];
  done: (quota: QuotaReply | null) => void;
}) {
  const [choosing, setChoosing] = useState<QuotaReset>();
  const [result, setResult] = useState<Result>();
  return (
    <section class="account-resets" aria-labelledby={`resets-${props.account.id}`}>
      <h3 id={`resets-${props.account.id}`}>{t("title")}</h3>
      <ul class="account-reset-list">
        {props.resets.map((r) => (
          <li key={r.id} class="account-reset">
            <span class="account-reset-text">
              <strong>{resetName(r)}</strong>
              {r.left !== undefined && r.left > 1 && (
                <span class="muted">{t("left", { count: r.left.toLocaleString() })}</span>
              )}
              {r.expires_at !== undefined && (
                <span class="muted">{rich(t("expires"), { date: when(r.expires_at) })}</span>
              )}
              {!r.usable && r.reason && <span class="muted">{r.reason}</span>}
            </span>
            <Button disabled={!r.usable} onClick={() => setChoosing(r)}>
              {t("use")}
            </Button>
          </li>
        ))}
      </ul>
      {result && <Notice tone={result.tone}>{result.text}</Notice>}
      {choosing && (
        <UseResetDialog
          account={props.account}
          name={props.name}
          reset={choosing}
          close={() => setChoosing(undefined)}
          done={(reply) => {
            setChoosing(undefined);
            setResult(resultOf(reply));
            props.done(reply.quota);
          }}
        />
      )}
    </section>
  );
}

export function UseResetDialog(props: {
  account: Account;
  name: string;
  reset: QuotaReset;
  close: () => void;
  done: (reply: UseResetReply) => void;
}) {
  const { api, unauthorized } = useKit();
  const p = usePrivacy();
  const [requestId] = useState(() => crypto.randomUUID());
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const [unknown, setUnknown] = useState(false);
  const cancel = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    cancel.current?.focus();
  }, []);
  const send = async () => {
    setBusy(true);
    setError(undefined);
    const r = await api.useReset(props.account.id, props.reset.id, requestId);
    setBusy(false);
    if (r.status === 401) return unauthorized();
    const failed = problem(r);
    if (failed !== undefined || !r.body) {
      setUnknown(r.status === 502);
      return setError(p.text(failed ?? "", [props.account.id]));
    }
    props.done(r.body);
  };
  return (
    <ConfigDialog title={t("confirmTitle")} close={props.close}>
      <p>{t("confirmText", { reset: resetName(props.reset), account: props.name })}</p>
      {error !== undefined && <Notice tone="danger">{error}</Notice>}
      {unknown && <p class="muted">{t("unknown")}</p>}
      <div class="actions">
        <Button variant="primary" busy={busy} disabled={busy} onClick={send}>
          {unknown ? t("tryAgain") : t("confirm")}
        </Button>
        <Button buttonRef={cancel} onClick={props.close}>
          {t("cancel")}
        </Button>
      </div>
    </ConfigDialog>
  );
}
