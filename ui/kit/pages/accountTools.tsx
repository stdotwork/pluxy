import { useEffect, useRef, useState } from "preact/hooks";
import { type Account, type AccountModel, type AccountTestResult, problem, type QuotaLimit } from "../api";
import { Button as BaseButton, ROW_COLUMNS, Select, SkeletonRows } from "../base";
import type { Reply } from "../host";
import { Icon } from "../icons";
import { isQuotaOnly, timeTaken } from "../parts";
import { priceText } from "../parts/cost";
import { accountIdentities, usePrivacy } from "../privacy";
import { failureWord } from "../states";
import { strings } from "../strings";
import { Button, Notice, useCopy, useKit, useLoad } from "../ui";
import {
  CheckedLimits,
  checkSubscriptionQuota,
  checksSubscriptionQuota,
  quotaCheckText,
} from "./accountQuotaCheck";

const t = strings("accountTools", {
  models: "Models it serves",
  loading: "Loading models…",
  noModels: "It serves no models. Check its settings.",
  turnedOff: "It is turned off. Turn it on to see the models it serves.",
  copyHint: "Click a model name to copy it.",
  copy: "Copy {model}",
  copied: "Copied",
  notCopied: "Not copied",
  uses: "uses {model}",
  pool: "pool: {models}",
  poolDoes: "A pool takes turns between its models, and moves to the next when one fails before answering.",
  hiddenCount: {
    one: "{count} model hidden by its settings.",
    other: "{count} models hidden by its settings.",
  },
  tryAgain: "Try again",
  testWith: "Test with",
  first: "The first model it serves",
  test: "Send a test request",
  costs: "Uses one request.",
  result: "Test request",
  succeeded: "Succeeded",
  missingResult: "pluxy sent back no result. Try again.",
  renew: "Renew sign-in now",
  renewed: "Signed in again.",
});

const NO_MODELS: Reply<{ models: AccountModel[] }> = { status: 200, body: { models: [] } };

export function ModelRate({ models, members }: { models: readonly AccountModel[]; members: string[] }) {
  const rows = models.filter((m) => members.includes(m.id));
  const p = usePrivacy();
  return (
    <>
      {rows.map((m) => {
        const price = m.price;
        if (!price && !m.price_missing) return null;
        return (
          <small class="model-rate" key={m.id}>
            {members.length > 1 && <span class="mono">{p.id(m.id)} · </span>}
            {price ? priceText(price) : m.price_missing}
            {price &&
              m.price_tiers?.map((r) => <span key={r.above_tokens}>{priceText({ ...price, ...r })}</span>)}
          </small>
        );
      })}
    </>
  );
}
export function AccountTools(props: { account: Account; onChanged(): void }) {
  const { api, unauthorized } = useKit();
  const p = usePrivacy();
  const a = props.account;
  const quotaCheck = checksSubscriptionQuota(a);
  const ids = [...accountIdentities(a), a.id];
  const owner = accountIdentities(a);
  const models = useLoad("accountModels", () =>
    a.disabled ? Promise.resolve(NO_MODELS) : api.accountModels(a.id),
  );
  const changed = `${a.version ?? ""}/${a.updated_at ?? ""}/${a.disabled ? "off" : "on"}`;
  const seen = useRef(changed);
  useEffect(() => {
    if (seen.current === changed) return;
    seen.current = changed;
    models.reload();
  }, [changed, models.reload]);
  const served = (models.data?.models ?? []).filter((m) => !m.excluded);
  const names = clientNames(served);
  const hidden = (models.data?.models ?? []).length - served.length;
  const [model, setModel] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const [notice, setNotice] = useState<string>();
  const [result, setResult] = useState<AccountTestResult>();
  const [limits, setLimits] = useState<QuotaLimit[]>();
  const run = async (action: () => Promise<void>) => {
    if (busy) return;
    setBusy(true);
    setError(undefined);
    setNotice(undefined);
    try {
      await action();
    } finally {
      setBusy(false);
    }
  };
  const test = () =>
    run(async () => {
      setResult(undefined);
      if (quotaCheck) {
        setLimits(undefined);
        const check = await checkSubscriptionQuota(api, a.id);
        if (check.kind === "unauthorized") return unauthorized();
        if (check.kind === "failed") {
          setError(
            check.code === "permission" ? `${quotaCheckText("denied")}. ${check.message}` : check.message,
          );
        } else {
          setLimits(check.limits);
        }
        return;
      }
      const r = await api.testAccount(a.id, model || undefined);
      if (r.status === 401) return unauthorized();
      const why = problem(r);
      if (why) setError(why);
      else if (r.body?.result) setResult(r.body.result);
      else setError(t("missingResult"));
    });
  const renew = () =>
    run(async () => {
      const r = await api.refresh(a.id);
      if (r.status === 401) return unauthorized();
      const why = problem(r);
      setError(why);
      if (!why) {
        setNotice(t("renewed"));
        props.onChanged();
      }
    });
  return (
    <div class="account-tools stack" data-part="account-tools">
      <section class="stack" data-part="account-models" aria-labelledby="account-models">
        <h3 id="account-models">{t("models")}</h3>
        {models.phase === "loading" && <SkeletonRows label={t("loading")} rows={3} columns={ROW_COLUMNS} />}
        {models.phase === "failed" && (
          <Notice tone="danger">
            {p.text(models.error, ids)} <Button onClick={models.reload}>{t("tryAgain")}</Button>
          </Notice>
        )}
        {a.disabled && <p class="muted">{t("turnedOff")}</p>}
        {models.data &&
          !a.disabled &&
          (served.length === 0 ? (
            <p class="muted">{t("noModels")}</p>
          ) : (
            <>
              <ul class="account-model-list">
                {names.map((n) => (
                  <li key={n.name} data-pool={n.members.length > 1 ? "" : undefined}>
                    <ModelName name={n.name} shown={p.text(n.name, owner)} />
                    {n.members.length > 1 ? (
                      <span class="account-model-from">
                        {t("pool", { models: n.members.map((m) => p.text(m, owner)).join(", ") })}
                      </span>
                    ) : (
                      n.members[0] !== n.name && (
                        <span class="account-model-from">
                          {t("uses", { model: p.text(n.members[0] ?? "", owner) })}
                        </span>
                      )
                    )}
                    <ModelRate models={served} members={n.members} />
                  </li>
                ))}
              </ul>
              <div class="account-model-notes">
                {names.some((n) => n.members.length > 1) && <p class="hint">{t("poolDoes")}</p>}
                <p class="hint">{t("copyHint")}</p>
                {hidden > 0 && <p class="hint">{t("hiddenCount", { count: hidden })}</p>}
              </div>
            </>
          ))}
      </section>
      {!isQuotaOnly(a) && (
        <section class="stack" aria-labelledby="account-test">
          <h3 id="account-test" class="sr-only">
            {quotaCheck ? quotaCheckText("check") : t("result")}
          </h3>
          <div class="account-test-row">
            {!quotaCheck && (
              <Select
                label={t("testWith")}
                prefix={t("testWith")}
                size="small"
                disabled={busy}
                value={model}
                options={[
                  { value: "", label: t("first") },
                  ...served.map((m) => ({ value: m.id, label: p.text(m.id, owner) ?? m.id })),
                ]}
                onChange={setModel}
              />
            )}
            <BaseButton size="small" icon="zap" disabled={busy || (quotaCheck && a.disabled)} onClick={test}>
              {quotaCheck ? quotaCheckText("check") : t("test")}
            </BaseButton>
          </div>
          <p class="hint" data-part="account-test-hint">
            {quotaCheck ? quotaCheckText("hint") : t("costs")}
          </p>
          {limits && limits.length === 0 && <Notice tone="warn">{quotaCheckText("empty")}</Notice>}
          {limits && limits.length > 0 && (
            <div class="account-test-result" data-part="account-test-result" aria-live="polite">
              <span class="request-result" data-result="ok">
                <Icon name="check" />
                <span>{quotaCheckText("checked")}</span>
              </span>
              <CheckedLimits limits={limits} />
            </div>
          )}
          {result && (
            <div class="account-test-result" data-part="account-test-result" aria-live="polite">
              {result.ok ? (
                <span class="request-result" data-result="ok">
                  <Icon name="check" />
                  <span>{t("succeeded")}</span>
                </span>
              ) : (
                <span class="request-result" data-result="failed">
                  <Icon name="needsYou" />
                  <span>{failureWord(result.error?.code, result.error?.status)}</span>
                </span>
              )}
              <span class="mono">{p.text(result.served_model || result.model, owner)}</span>
              <span>{timeTaken(result.latency_ms)}</span>
              {result.error?.message && <span class="muted">{p.text(result.error.message, ids)}</span>}
              {result.reply && (
                <pre class="mono" data-part="account-test-reply">
                  {p.text(result.reply, ids)}
                </pre>
              )}
            </div>
          )}
        </section>
      )}
      {a.source === "login" && a.refreshable && (
        <div class="actions">
          <Button disabled={busy} onClick={renew}>
            {t("renew")}
          </Button>
        </div>
      )}
      {error && <Notice tone="danger">{p.text(error, ids)}</Notice>}
      {notice && <Notice tone="ok">{notice}</Notice>}
    </div>
  );
}

export function clientNames(models: readonly AccountModel[]): { name: string; members: string[] }[] {
  const byName = new Map<string, string[]>();
  for (const m of models) {
    const names = m.names?.length ? m.names : [m.id];
    for (const name of names) {
      const members = byName.get(name) ?? [];
      if (!members.includes(m.id)) members.push(m.id);
      byName.set(name, members);
    }
  }
  return [...byName].map(([name, members]) => ({ name, members }));
}

function ModelName(props: { name: string; shown: string }) {
  const { state, copy } = useCopy(props.name);
  return (
    <>
      <button
        type="button"
        class="account-model-copy mono"
        aria-label={t("copy", { model: props.shown })}
        onClick={() => void copy()}
      >
        {props.shown}
      </button>
      <span class="account-model-copied" aria-live="polite">
        {state === "copied" ? t("copied") : state === "failed" ? t("notCopied") : ""}
      </span>
    </>
  );
}
