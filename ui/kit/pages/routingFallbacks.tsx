import { useEffect, useId, useRef, useState } from "preact/hooks";
import { type Account, type Chain, problem, type ServedModel } from "../api";
import { Select } from "../base";
import type { Tagged } from "../host";
import { Icon } from "../icons";
import { ProviderMark, providerName, StatePane, tryAgainWord, useNaming } from "../parts";
import { accountIdentities, usePrivacy } from "../privacy";
import { strings } from "../strings";
import { Button, ConfirmButton, type Loaded, Notice, useKit } from "../ui";
import {
  accountsOf,
  addStep,
  canAddStep,
  changeStep,
  draftOf,
  draftProblem,
  type FallbackDraft,
  kindOption,
  kindsOf,
  MAX_STEPS,
  moveStep,
  newDraft,
  providerOfModel,
  removeStep,
  servingProviders,
  skipsItself,
  stepParts,
  stepsOf,
  withName,
} from "./routing.helpers";
import { same, sendOnVersion } from "./settingsWrite.rules";

const t = strings("routing.fallbacks", {
  heading: "Fallbacks",
  intro:
    "What pluxy tries when every account for a model is out: another model, or the same one on accounts you pick.",
  add: "+ Add a fallback",
  none: "No fallbacks yet. When every account for a model is out, its requests wait or fail until one is back.",
  loading: "Loading fallbacks…",
  failed: "Could not read the fallbacks.",
  managedOnHome: "Managed on your home {home}: change fallbacks there, and this pluxy follows.",
  yaml: "pluxy's settings file is CLIProxyAPI's config.yaml, which cannot hold fallbacks. Move it to pluxy's own format with pluxy import cpa, then add fallbacks here.",
  asked: "Asked for",
  chainFor: "Steps for {model}",
  edit: "Edit",
  editFor: "Edit the fallback for {model}",
  remove: "Remove…",
  removeFor: "Remove the fallback for {model}…",
  removeNow: "Remove",
  removeQuestion: "Remove the fallback for {model}? Requests for {model} go back to its own accounts only.",
  asks: "When a tool asks for",
  steps: "Try, in order:",
  model: "Model",
  modelFor: "Model, step {n}",
  provider: "Provider",
  providerFor: "Provider, step {n}",
  anyProvider: "Any provider",
  kind: "Account kind",
  kindFor: "Account kind, step {n}",
  anyKind: "Default kind",
  only: "Only some accounts",
  onlyFor: "Only some accounts, step {n}",
  upFor: "Move step {n} up",
  downFor: "Move step {n} down",
  removeStep: "Remove step",
  removeStepFor: "Remove step {n}",
  addStep: "+ Add a step",
  tooMany: "A fallback has at most {max} steps.",
  skips: "Requests for {model} will never reach {model} itself. Add it as step 1 to try it first.",
  save: "Save",
  cancel: "Cancel",
  changed: "This fallback changed elsewhere. Check its steps before editing it again.",
  notSaved: "Could not save the fallback for {model}",
  refused: "pluxy could not save this fallback: {message}",
  unserved:
    "pluxy could not save this fallback: {message}. Pick a model your accounts serve (Tools › Models lists them), or add an account that serves it first.",
  removeFailed: "pluxy could not remove this fallback: {message}",
  changedElsewhere:
    "This fallback was changed somewhere else since you opened it, so nothing was saved. The list now shows it as it is; save again to replace it with yours.",
  removedElsewhere:
    "This fallback was changed somewhere else since the list was read, so it was not removed. The list now shows it as it is.",
});

function Editor(props: {
  draft: FallbackDraft;
  onChange: (d: FallbackDraft) => void;
  accounts: Account[];
  models?: ServedModel[];
  providers: string[];
  problem?: string;
  saving: boolean;
  inline?: boolean;
  onSave: () => void;
  onCancel: () => void;
}) {
  const d = props.draft;
  const list = useId();
  const naming = useNaming(props.accounts);
  const p = usePrivacy();
  const listed = props.models ? list : undefined;
  return (
    <form
      class="fallback-editor"
      data-part="fallback-editor"
      data-inline={props.inline ? "" : undefined}
      onSubmit={(e) => {
        e.preventDefault();
        props.onSave();
      }}
    >
      {props.models && (
        <datalist id={list}>
          {[...new Set(props.models.map((m) => m.id))].map((id) => (
            <option key={id} value={id} />
          ))}
        </datalist>
      )}
      <label class="field" data-part="field">
        <span class="label">{t("asks")}</span>
        <input
          type="text"
          data-slot="input"
          class="mono"
          list={listed}
          value={d.name}
          readOnly={d.existing}
          autocomplete="off"
          onInput={(e) => props.onChange(withName(d, e.currentTarget.value))}
        />
      </label>
      <p class="fallback-steps-label">{t("steps")}</p>
      <ol class="fallback-steps">
        {d.steps.map((s, i) => {
          const n = i + 1;
          const accounts = s.provider ? accountsOf(props.accounts, s.provider, s.accounts, s.kind) : [];
          const providers =
            props.providers.includes(s.provider) || !s.provider
              ? props.providers
              : [...props.providers, s.provider];
          return (
            <li key={s.id} class="fallback-step">
              <span class="fallback-n num" aria-hidden="true">
                {n}
              </span>
              <div class="fallback-fields">
                <label class="field" data-part="field">
                  <span class="label">{t("model")}</span>
                  <input
                    type="text"
                    data-slot="input"
                    class="mono"
                    aria-label={t("modelFor", { n })}
                    list={listed}
                    value={s.model}
                    autocomplete="off"
                    onInput={(e) => {
                      const model = e.currentTarget.value;
                      const provider = providerOfModel(model, props.models);
                      props.onChange(
                        changeStep(
                          d,
                          s.id,
                          provider !== undefined && provider !== s.provider
                            ? { model, provider, accounts: [] }
                            : { model },
                        ),
                      );
                    }}
                  />
                </label>
                <div class="field" data-part="field">
                  <span class="label" aria-hidden="true">
                    {t("provider")}
                  </span>
                  <Select
                    label={t("providerFor", { n })}
                    value={s.provider}
                    options={[
                      { value: "", label: t("anyProvider") },
                      ...providers.map((id) => ({ value: id, label: providerName(id) })),
                    ]}
                    onChange={(provider) => props.onChange(changeStep(d, s.id, { provider, accounts: [] }))}
                  />
                </div>
                <div class="field" data-part="field">
                  <span class="label" aria-hidden="true">
                    {t("kind")}
                  </span>
                  <Select
                    label={t("kindFor", { n })}
                    value={s.kind}
                    options={[
                      { value: "", label: t("anyKind") },
                      ...kindsOf(props.accounts, s.provider, s.kind).map((k) => ({
                        value: k,
                        label: kindOption(k),
                      })),
                    ]}
                    onChange={(kind) => {
                      const kept = kind
                        ? s.accounts.filter((id) => props.accounts.find((a) => a.id === id)?.kind === kind)
                        : s.accounts;
                      props.onChange(changeStep(d, s.id, { kind, accounts: kept }));
                    }}
                  />
                </div>
              </div>
              {s.provider && accounts.length > 0 && (
                <fieldset class="fallback-accounts" aria-label={t("onlyFor", { n })}>
                  <legend>{t("only")}</legend>
                  {accounts.map((a) => (
                    <label key={a.id} class="fallback-account">
                      <input
                        type="checkbox"
                        checked={s.accounts.includes(a.id)}
                        onChange={(e) =>
                          props.onChange(
                            changeStep(d, s.id, {
                              accounts: e.currentTarget.checked
                                ? [...s.accounts, a.id]
                                : s.accounts.filter((id) => id !== a.id),
                            }),
                          )
                        }
                      />
                      <span title={naming.of(a)}>{naming.of(a)}</span>
                    </label>
                  ))}
                </fieldset>
              )}
              <span class="fallback-step-actions">
                <span class="routing-arrow" data-direction="up">
                  <Button
                    variant="ghost"
                    disabled={i === 0}
                    label={t("upFor", { n })}
                    onClick={() => props.onChange(moveStep(d, s.id, "up"))}
                  >
                    <Icon name="chevron" size={14} />
                  </Button>
                </span>
                <span class="routing-arrow" data-direction="down">
                  <Button
                    variant="ghost"
                    disabled={i === d.steps.length - 1}
                    label={t("downFor", { n })}
                    onClick={() => props.onChange(moveStep(d, s.id, "down"))}
                  >
                    <Icon name="chevron" size={14} />
                  </Button>
                </span>
                <Button
                  variant="ghost"
                  label={t("removeStepFor", { n })}
                  onClick={() => props.onChange(removeStep(d, s.id))}
                >
                  {t("removeStep")}
                </Button>
              </span>
            </li>
          );
        })}
      </ol>
      <div class="fallback-add">
        <Button disabled={!canAddStep(d)} onClick={() => props.onChange(addStep(d))}>
          {t("addStep")}
        </Button>
        {!canAddStep(d) && <span class="muted">{t("tooMany", { max: MAX_STEPS })}</span>}
      </div>
      {skipsItself(d) && <p class="muted">{t("skips", { model: d.name.trim() })}</p>}
      {props.problem && (
        <Notice tone="danger">{p.text(props.problem, props.accounts.flatMap(accountIdentities))}</Notice>
      )}
      <div class="actions">
        <Button type="submit" variant="primary" busy={props.saving}>
          {t("save")}
        </Button>
        <Button onClick={props.onCancel}>{t("cancel")}</Button>
      </div>
    </form>
  );
}

export function Fallbacks(props: {
  chains: Loaded<Tagged<{ chains: Chain[]; home?: string }>>;
  accounts: Account[];
  models?: ServedModel[];
  running?: ReadonlySet<string>;
  yaml: boolean;
  onYaml: () => void;
  wanted?: { model: string };
  onRetry?: () => void;
}) {
  const { api, unauthorized, toasts } = useKit();
  const p = usePrivacy();
  const naming = useNaming(props.accounts);
  const [draft, setDraft] = useState<FallbackDraft>();
  const section = useRef<HTMLElement>(null);
  const [why, setWhy] = useState<string>();
  const [saving, setSaving] = useState(false);
  const [removeError, setRemoveError] = useState<string>();
  const [base, setBase] = useState<{ etag?: string; steps?: Chain["steps"] }>({});
  const names = props.chains.data?.chains.map((c) => c.name) ?? [];
  const home = props.chains.data?.home;
  const identities = props.accounts.flatMap(accountIdentities);
  const providers = servingProviders(props.accounts)
    .filter((id) => !props.running || props.running.has(id))
    .sort((a, b) => providerName(a).localeCompare(providerName(b)));

  const stepsNow = (list: Chain[] | undefined, name: string) => list?.find((c) => c.name === name)?.steps;
  // The editor can change or close while a write or its version check is in flight.
  const revision = useRef(0);
  const edit = (next?: FallbackDraft) => {
    revision.current++;
    setSaving(false);
    setDraft(next);
  };
  const open = (next: FallbackDraft) => {
    setWhy(undefined);
    setBase({
      etag: props.chains.data?.etag,
      steps: next.existing ? stepsNow(props.chains.data?.chains, next.name) : undefined,
    });
    edit(next);
  };
  const { wanted } = props;
  useEffect(() => {
    if (!wanted) return;
    const steps = stepsNow(props.chains.data?.chains, wanted.model);
    open(steps ? draftOf(wanted.model, steps) : withName(newDraft(), wanted.model));
    requestAnimationFrame(() => {
      const editor = section.current?.querySelector<HTMLElement>(".fallback-editor");
      editor?.scrollIntoView({ block: "nearest" });
      editor?.querySelector<HTMLInputElement>('.fallback-step:last-child input[type="text"]')?.focus();
    });
  }, [wanted]);
  const reread = async (name: string, was: Chain["steps"] | undefined, goneIsFine = false) => {
    const r = await api.chains();
    if (!r.body) return undefined;
    const now = stepsNow(r.body.chains, name);
    return { etag: r.body.etag, unchanged: same(now, was) || (goneIsFine && now === undefined), now };
  };
  const save = async () => {
    if (!draft || saving) return;
    const bad = draftProblem(draft, names);
    if (bad) return setWhy(bad);
    const submitted = revision.current;
    setSaving(true);
    try {
      const name = draft.name.trim();
      let fresh: Awaited<ReturnType<typeof reread>>;
      const sent = await sendOnVersion({
        etag: base.etag,
        send: (ifMatch) => api.saveChain(name, stepsOf(draft), ifMatch),
        reread: async () => (fresh = await reread(name, base.steps)),
      });
      if (sent.kind === "sent" && sent.reply.status === 401) return unauthorized();
      if (submitted !== revision.current) {
        const error = sent.kind === "changed" ? t("changed") : problem(sent.reply);
        if (error !== undefined)
          toasts?.show({
            kind: "note",
            tone: "bad",
            title: t("notSaved", { model: name }),
            body: p.text(error, identities),
          });
        return props.chains.reload();
      }
      if (sent.kind === "changed") {
        setBase({ etag: fresh?.etag, steps: fresh?.now });
        if (fresh?.now !== undefined && !draft.existing) setDraft({ ...draft, name, existing: true });
        setWhy(t("changedElsewhere"));
        return props.chains.reload();
      }
      const reply = sent.reply;
      if (reply.status === 409) {
        setDraft(undefined);
        return props.onYaml();
      }
      const error = problem(reply);
      if (error !== undefined)
        return setWhy(
          reply.error?.code === "unserved"
            ? t("unserved", { message: error.replace(/^chain [^:]*: /, "") })
            : t("refused", { message: error }),
        );
      setDraft(undefined);
      props.chains.reload();
    } finally {
      if (submitted === revision.current) setSaving(false);
    }
  };
  const remove = async (name: string) => {
    setRemoveError(undefined);
    const shown = stepsNow(props.chains.data?.chains, name);
    const sent = await sendOnVersion({
      etag: props.chains.data?.etag,
      send: (ifMatch) => api.deleteChain(name, ifMatch),
      reread: () => reread(name, shown, true),
    });
    if (sent.kind === "changed") {
      setRemoveError(t("removedElsewhere"));
      return props.chains.reload();
    }
    const reply = sent.reply;
    if (reply.status === 401) return unauthorized();
    const error = reply.status === 404 ? undefined : problem(reply);
    if (error !== undefined) setRemoveError(t("removeFailed", { message: error }));
    props.chains.reload();
  };

  const editingInline = !!(draft?.existing && names.includes(draft.name));
  const renderEditor = (inline: boolean) =>
    draft ? (
      <Editor
        draft={draft}
        onChange={edit}
        accounts={props.accounts}
        models={props.models}
        providers={providers}
        problem={why}
        saving={saving}
        inline={inline}
        onSave={save}
        onCancel={() => edit()}
      />
    ) : null;

  return (
    <section ref={section} class="routing-fallbacks" aria-labelledby="routing-fallbacks-h">
      <div class="routing-section-head">
        <h2 id="routing-fallbacks-h">{t("heading")}</h2>
        {!props.yaml && !home && (
          <Button disabled={props.chains.data === undefined || !!draft} onClick={() => open(newDraft())}>
            {t("add")}
          </Button>
        )}
      </div>
      <p class="routing-section-intro">{t("intro")}</p>
      {props.yaml && <Notice tone="warn">{t("yaml")}</Notice>}
      {home && <Notice tone="info">{t("managedOnHome", { home: p.id(home) })}</Notice>}
      {removeError && <Notice tone="danger">{p.text(removeError, identities)}</Notice>}
      {props.chains.phase === "loading" ? (
        <StatePane kind="loading" title={t("loading")} />
      ) : props.chains.data === undefined ? (
        <StatePane
          kind="failed"
          title={t("failed")}
          details={props.chains.error}
          primary={{ label: tryAgainWord(), onClick: props.onRetry ?? props.chains.reload }}
        />
      ) : props.chains.data.chains.length === 0 ? (
        <div class="fallback-empty card">
          <p class="muted">{t("none")}</p>
        </div>
      ) : (
        <div class="fallback-list card">
          {props.chains.data.chains.map((chain) => {
            const isOpen = draft?.existing && draft.name === chain.name;
            return (
              <div key={chain.name} class="fallback" data-part="fallback" data-open={isOpen ? "" : undefined}>
                <div class="fallback-head">
                  <div class="fallback-line">
                    <span class="fallback-asked">
                      <span class="fallback-asked-label">{t("asked")}</span>
                      <span class="fallback-ask mono" title={chain.name}>
                        {chain.name}
                      </span>
                    </span>
                    <ol class="fallback-chain" aria-label={t("chainFor", { model: chain.name })}>
                      {chain.steps.map((s, i) => {
                        const parts = stepParts(s, naming.byId);
                        return (
                          <li key={`${i}:${s.model}`} class="fallback-node">
                            <span class="fallback-link" aria-hidden="true">
                              <Icon name="chevron" size={12} />
                            </span>
                            <span class="fallback-chip">
                              {s.provider ? (
                                <ProviderMark extension={s.provider} size="small" />
                              ) : (
                                <span class="fallback-any" aria-hidden="true" />
                              )}
                              <span class="fallback-step-text">
                                <span class="fallback-chip-model mono">{parts.model}</span>
                                {parts.detail && <span class="fallback-chip-detail">{parts.detail}</span>}
                              </span>
                            </span>
                          </li>
                        );
                      })}
                    </ol>
                  </div>
                  {!home && (
                    <span class="fallback-actions">
                      <Button
                        variant="ghost"
                        label={t("editFor", { model: chain.name })}
                        onClick={() => open(draftOf(chain.name, chain.steps))}
                      >
                        {t("edit")}
                      </Button>
                      <ConfirmButton
                        label={t("removeFor", { model: chain.name })}
                        confirmLabel={t("removeNow")}
                        question={t("removeQuestion", { model: chain.name })}
                        variant="ghost"
                        onConfirm={() => remove(chain.name)}
                      >
                        {t("remove")}
                      </ConfirmButton>
                    </span>
                  )}
                </div>
                {isOpen && renderEditor(true)}
              </div>
            );
          })}
        </div>
      )}
      {draft && !editingInline && renderEditor(false)}
    </section>
  );
}
