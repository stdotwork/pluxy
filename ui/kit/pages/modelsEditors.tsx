import type { ComponentChildren } from "preact";
import { useContext, useEffect, useId, useRef, useState } from "preact/hooks";
import { type Api, problem } from "../api";
import type { CoreSettings, ModelNamesEntry, SettingsChange } from "../api/settings";
import { Button as IconButton, Select } from "../base";
import { Icon } from "../icons";
import { matchesSearch, providerName, SettingsSearchContext } from "../parts";
import { usePrivacy } from "../privacy";
import { strings } from "../strings";
import { Button, Choices, Notice, useKit } from "../ui";
import { ConfigDialog } from "./configDialog";
import { HiddenModels } from "./hiddenModels";
import {
  buildModelNamesPatch,
  buildPayloadRule,
  channelOf,
  extraConditionCount,
  type FlatPayloadRule,
  findPayloadRuleIndex,
  formatPayloadValue,
  isRawPayloadKind,
  modelNamesChanged,
  modelNamesDraft,
  modelNamesValid,
  type PayloadChoice,
  type PayloadFieldDraft,
  type PayloadKind,
  type PayloadModelDraft,
  payloadChoiceOf,
  payloadModelHasCondition,
  payloadModelToDraft,
  type RenameDraft,
  sameJson,
  savePayloadRule,
} from "./models.helpers";

const t = strings("models.editors", {
  modelNamesTitle: "Model names for {service}",
  renamed: "Renamed",
  model: "Model",
  newName: "New name",
  displayName: "Display name",
  displayNamePlaceholder: "Display name (optional)",
  keepOldName: "Keep the old name too",
  inReplies: "Show the new name in replies",
  inRepliesHint:
    "Show the new name in replies: replies tell your tool the model is the new name, not the name the AI service gives. Turn it on for a tool that checks which model answered.",
  removeRename: "Remove rename of {model}",
  addRename: "Add a rename",
  hidden: "Hidden",
  save: "Save",
  cancel: "Cancel",
  remove: "Remove",
  removeRule: "Remove this rule",
  removeRuleQuestion: "Remove this rule?",
  keep: "Keep",
  newRuleTitle: "Change requests",
  editRuleTitle: "Edit rule",
  whatItDoes: "What it does",
  fillIn: "Fill in when missing",
  alwaysSet: "Always set",
  removeFields: "Remove",
  rawJsonHint: "Values are raw JSON text.",
  forModels: "For models",
  modelName: "Name",
  modelPattern: "Model pattern",
  modelPatternPlaceholder: "claude-*",
  aiService: "AI service",
  anyService: "Any AI service",
  removeModel: "Remove model",
  addModel: "Add a model",
  moreConditions: {
    one: "Also: {count} more condition, set in Config file.",
    other: "Also: {count} more conditions, set in Config file.",
  },
  fields: "Fields",
  field: "Field",
  fieldPath: "Field path",
  fieldPathPlaceholder: "thinking.budget_tokens",
  fieldValue: "Value",
  fieldValuePlaceholder: "8192",
  removeField: "Remove field",
  addField: "Add a field",
  ruleChangedElsewhere:
    "This rule was changed elsewhere since you opened it. Close this and open it again to see it as it is now.",
  noSettings: "pluxy sent no settings back. Try again.",
  modelNamesChangedElsewhere:
    "The model names for {service} were changed elsewhere since you opened this. Close it and open it again to see them.",
});

export function ModelSettingRow(props: {
  name: ComponentChildren;
  searchText: string;
  description?: string;
  detail?: ComponentChildren;
  lead?: ComponentChildren;
  disabled?: ComponentChildren;
  error?: string;
  children: ComponentChildren;
}) {
  const p = usePrivacy();
  const id = useId();
  const search = useContext(SettingsSearchContext);
  if (search && !matchesSearch(search, props.searchText, props.description)) return null;
  const detail = props.detail ?? props.description;
  const about = (
    <>
      <span class="setting-name" id={`${id}-name`}>
        {props.name}
      </span>
      {detail && <span class="setting-description">{detail}</span>}
    </>
  );
  return (
    <div class="setting-row" data-part="setting-row" data-disabled={props.disabled ? "" : undefined}>
      <div class="setting-grid">
        {props.lead ? (
          <div class="setting-about models-about">
            <span class="models-lead" aria-hidden="true">
              {props.lead}
            </span>
            <span class="models-about-text">{about}</span>
          </div>
        ) : (
          <div class="setting-about">{about}</div>
        )}
        <div class="setting-control">
          <fieldset
            disabled={!!props.disabled}
            aria-labelledby={`${id}-name`}
            aria-describedby={props.disabled ? `${id}-why` : undefined}
          >
            {props.children}
          </fieldset>
          {props.disabled && (
            <span class="setting-why" id={`${id}-why`}>
              {typeof props.disabled === "string" ? p.text(props.disabled) : props.disabled}
            </span>
          )}
        </div>
      </div>
      {props.error && (
        <div class="setting-error">
          <Notice tone="danger">{p.text(props.error)}</Notice>
        </div>
      )}
    </div>
  );
}

let turn: Promise<void> = Promise.resolve();
let queued = 0;

export function inTurn(write: () => Promise<void>): Promise<void> {
  queued++;
  const mine = turn.then(write, write).finally(() => {
    queued--;
  });
  turn = mine.catch(() => {});
  return mine;
}

export function writesPending(): boolean {
  return queued > 0;
}

export function afterWrites(): Promise<void> {
  return turn;
}

const MAX_SENDS = 3;

export type WholeWriteResult =
  | { kind: "aborted" }
  | { kind: "unauthorized" }
  | { kind: "no_body" }
  | { kind: "changed" }
  | { kind: "error"; status: number; message: string }
  | { kind: "saved"; body: CoreSettings | undefined };

export async function patchWholeSettings(
  api: Pick<Api, "coreSettings" | "changeCoreSettings">,
  build: (fresh: CoreSettings) => SettingsChange | undefined,
  startIfLive: () => boolean = () => true,
): Promise<WholeWriteResult> {
  if (!startIfLive()) return { kind: "aborted" };
  let read = await api.coreSettings();
  if (!startIfLive()) return { kind: "aborted" };
  for (let sends = 1; ; sends++) {
    if (read.status === 401) return { kind: "unauthorized" };
    const readWhy = problem(read);
    if (readWhy !== undefined) return { kind: "error", status: read.status, message: readWhy };
    if (!read.body) return { kind: "no_body" };
    const change = build(read.body);
    if (!change) return { kind: "changed" };
    const baseHash = read.body.hash;
    const reply = await api.changeCoreSettings(baseHash ? { ...change, base_hash: baseHash } : change);
    if (reply.status === 401) return { kind: "unauthorized" };
    const why = problem(reply);
    if (why === undefined) return { kind: "saved", body: reply.body };
    const refused: WholeWriteResult = { kind: "error", status: reply.status, message: why };
    if (reply.status !== 409 || !baseHash || sends === MAX_SENDS) return refused;
    read = await api.coreSettings();
    if (read.body?.hash === baseHash) return refused;
  }
}

export function RemoveRuleButton(props: {
  disabled?: boolean;
  rules: string;
  onConfirm: () => Promise<void> | void;
}) {
  const [asking, setAsking] = useState(false);
  const [working, setWorking] = useState(false);
  const live = useRef(true);
  useEffect(() => {
    live.current = true;
    return () => {
      live.current = false;
    };
  }, []);
  const askRef = useRef<HTMLButtonElement>(null);
  const keepRef = useRef<HTMLButtonElement>(null);
  const questionId = useId();
  const moved = useRef(false);
  useEffect(() => {
    if (!moved.current) return;
    (asking ? keepRef : askRef).current?.focus();
  }, [asking]);
  const shownRules = useRef(props.rules);
  useEffect(() => {
    if (shownRules.current === props.rules) return;
    shownRules.current = props.rules;
    if (!asking) return;
    moved.current = keepRef.current?.parentNode?.contains(document.activeElement) ?? false;
    setAsking(false);
  }, [props.rules]);
  if (!asking) {
    return (
      <Button
        variant="ghost"
        disabled={props.disabled}
        busy={working}
        label={t("removeRule")}
        buttonRef={askRef}
        onClick={() => {
          moved.current = true;
          setAsking(true);
        }}
      >
        {t("remove")}
      </Button>
    );
  }
  return (
    <span class="confirm">
      <span class="confirm-question" id={questionId}>
        {t("removeRuleQuestion")}
      </span>
      <Button
        variant="danger"
        disabled={props.disabled}
        describedBy={questionId}
        onClick={() => {
          setAsking(false);
          const result = props.onConfirm();
          if (!(result instanceof Promise)) return;
          setWorking(true);
          const ended = () => {
            if (live.current) setWorking(false);
          };
          result.then(ended, ended);
        }}
      >
        {t("remove")}
      </Button>
      <Button buttonRef={keepRef} describedBy={questionId} onClick={() => setAsking(false)}>
        {t("keep")}
      </Button>
    </span>
  );
}

export function ModelNamesDialog(props: {
  extension: string;
  entry: ModelNamesEntry | undefined;
  suggestions: string[];
  served: string[];
  onClose: () => void;
  onSaved: (body: CoreSettings | undefined) => void;
  onFresh: (body: CoreSettings | undefined) => void;
  onRefused: () => void;
}) {
  const { api, unauthorized } = useKit();
  const known = useServiceModels(props.extension, props.served);
  const openedEntry = useRef(props.entry);
  const initial = modelNamesDraft(props.entry);
  const [aliases, setAliases] = useState<RenameDraft[]>(initial.aliases);
  const [excluded, setExcluded] = useState<string[]>(initial.excluded);
  const [saving, setSaving] = useState(false);
  const [stale, setStale] = useState(false);
  const saveStarted = useRef(false);
  const [error, setError] = useState<string>();
  const datalistId = useId();
  const live = useRef(true);
  useEffect(() => {
    live.current = true;
    return () => {
      live.current = false;
    };
  }, []);

  const dirty = modelNamesChanged(openedEntry.current, aliases, excluded);
  const valid = modelNamesValid(aliases);
  const canSave = dirty && valid && !saving && !stale;

  const updateAlias = (index: number, patch: Partial<RenameDraft>) => {
    setAliases((list) => list.map((item, i) => (i === index ? { ...item, ...patch } : item)));
  };

  const save = async () => {
    if (!canSave || saveStarted.current) return;
    saveStarted.current = true;
    setSaving(true);
    setError(undefined);
    await inTurn(send).finally(() => {
      saveStarted.current = false;
    });
  };

  const send = async () => {
    const result = await patchWholeSettings(
      api,
      (fresh) =>
        sameJson(openedEntry.current, fresh.extensions?.[props.extension])
          ? { extensions: buildModelNamesPatch(props.extension, aliases, excluded) }
          : undefined,
      () => live.current,
    );
    if (!live.current) {
      if (result.kind === "saved") props.onFresh(result.body);
      else if (result.kind === "unauthorized") unauthorized();
      else if (result.kind !== "aborted") props.onFresh(undefined);
      return;
    }
    setSaving(false);
    switch (result.kind) {
      case "aborted":
        return;
      case "unauthorized":
        return unauthorized();
      case "no_body":
        return setError(t("noSettings"));
      case "changed":
        props.onFresh(undefined);
        setStale(true);
        return setError(t("modelNamesChangedElsewhere", { service: providerName(props.extension) }));
      case "error":
        if (result.status === 422 || result.status === 409) props.onRefused();
        return setError(result.message);
      case "saved":
        return props.onSaved(result.body);
    }
  };

  return (
    <ConfigDialog
      title={t("modelNamesTitle", { service: providerName(props.extension) })}
      close={props.onClose}
    >
      <div class="models-dialog-body">
        <datalist id={datalistId}>
          {props.suggestions.map((id) => (
            <option key={id} value={id} />
          ))}
        </datalist>

        <section class="models-dialog-section">
          <h3>{t("renamed")}</h3>
          {aliases.length > 0 && (
            <div class="models-edit-list">
              <div class="models-rename-row models-list-head" aria-hidden="true">
                <span>{t("model")}</span>
                <span />
                <span>{t("newName")}</span>
                <span />
              </div>
              {aliases.map((row, index) => (
                <div key={index} class="models-rule-item models-rename-item" data-part="model-rename">
                  <div class="models-rename-row">
                    <input
                      type="text"
                      data-slot="input"
                      class="mono"
                      list={datalistId}
                      aria-label={t("model")}
                      placeholder={t("model")}
                      spellcheck={false}
                      value={row.name}
                      onInput={(e) => updateAlias(index, { name: e.currentTarget.value })}
                    />
                    <span class="models-rename-arrow" aria-hidden="true">
                      <Icon name="arrow" size={14} />
                    </span>
                    <input
                      type="text"
                      data-slot="input"
                      class="mono"
                      aria-label={t("newName")}
                      placeholder={t("newName")}
                      spellcheck={false}
                      value={row.alias}
                      onInput={(e) => updateAlias(index, { alias: e.currentTarget.value })}
                    />
                    <IconButton
                      variant="ghost"
                      size="small"
                      icon="trash"
                      label={t("removeRename", { model: row.name })}
                      onClick={() => setAliases((list) => list.filter((_, i) => i !== index))}
                    />
                  </div>
                  <div class="models-rename-more">
                    <input
                      type="text"
                      data-slot="input"
                      aria-label={t("displayName")}
                      placeholder={t("displayNamePlaceholder")}
                      value={row.display_name}
                      onInput={(e) => updateAlias(index, { display_name: e.currentTarget.value })}
                    />
                    <label class="models-fork-check">
                      <input
                        type="checkbox"
                        checked={row.fork}
                        onChange={(e) => updateAlias(index, { fork: e.currentTarget.checked })}
                      />
                      <span>{t("keepOldName")}</span>
                    </label>
                    <label class="models-fork-check">
                      <input
                        type="checkbox"
                        checked={row.force_mapping}
                        onChange={(e) => updateAlias(index, { force_mapping: e.currentTarget.checked })}
                      />
                      <span>{t("inReplies")}</span>
                    </label>
                  </div>
                </div>
              ))}
            </div>
          )}
          <div class="models-add">
            <Button
              onClick={() =>
                setAliases((list) => [
                  ...list,
                  { name: "", alias: "", fork: false, display_name: "", force_mapping: false },
                ])
              }
            >
              {t("addRename")}
            </Button>
          </div>
          <p class="models-dialog-hint">{t("inRepliesHint")}</p>
        </section>

        <section class="models-dialog-section">
          <h3>{t("hidden")}</h3>
          <HiddenModels patterns={excluded} onChange={setExcluded} known={known} heading />
        </section>

        {error && <Notice tone="danger">{error}</Notice>}

        <div class="actions models-dialog-foot">
          <Button variant="primary" disabled={!canSave} busy={saving} onClick={() => void save()}>
            {t("save")}
          </Button>
          <Button onClick={props.onClose}>{t("cancel")}</Button>
        </div>
      </div>
    </ConfigDialog>
  );
}

function useServiceModels(extension: string, served: readonly string[]): string[] | undefined {
  const { api } = useKit();
  const [known, setKnown] = useState<string[]>();
  const servedKey = served.join("\n");
  useEffect(() => {
    let live = true;
    void (async () => {
      const names = new Set(servedKey ? servedKey.split("\n") : []);
      const listed = await api.accounts();
      const ids = (listed.body?.accounts ?? []).filter((a) => a.extension === extension).map((a) => a.id);
      const replies = await Promise.all(ids.map((id) => api.accountModels(id)));
      for (const reply of replies) for (const m of reply.body?.models ?? []) names.add(m.id);
      if (live) setKnown([...names].sort((a, b) => a.localeCompare(b)));
    })();
    return () => {
      live = false;
    };
  }, [extension, servedKey]);
  return known;
}

function initialModels(editing: FlatPayloadRule | undefined): PayloadModelDraft[] {
  const list = editing?.rule.models ?? [];
  if (list.length === 0) return [{ name: "", protocol: "", extra: {} }];
  return list.map(payloadModelToDraft);
}

function initialFields(editing: FlatPayloadRule | undefined): PayloadFieldDraft[] {
  if (!editing) return [{ path: "", value: "" }];
  if (editing.kind === "filter") {
    const params = editing.rule.params ?? [];
    return params.length > 0 ? params.map((path) => ({ path, value: "" })) : [{ path: "", value: "" }];
  }
  const raw = isRawPayloadKind(editing.kind);
  const entries = Object.entries(editing.rule.params ?? {});
  return entries.length > 0
    ? entries.map(([path, value]) => ({ path, value: formatPayloadValue(value, raw) }))
    : [{ path: "", value: "" }];
}

export function PayloadRuleDialog(props: {
  editing: FlatPayloadRule | undefined;
  services: string[];
  onClose: () => void;
  onSaved: (body: CoreSettings | undefined) => void;
  onFresh: (body: CoreSettings | undefined) => void;
  onRefused: () => void;
}) {
  const { api, unauthorized } = useKit();
  const [kind, setKind] = useState<PayloadKind>(props.editing?.kind ?? "default");
  const [models, setModels] = useState<PayloadModelDraft[]>(() => initialModels(props.editing));
  const [fields, setFields] = useState<PayloadFieldDraft[]>(() => initialFields(props.editing));
  const [saving, setSaving] = useState(false);
  const [stale, setStale] = useState(false);
  const saveStarted = useRef(false);
  const [error, setError] = useState<string>();
  const live = useRef(true);
  useEffect(() => {
    live.current = true;
    return () => {
      live.current = false;
    };
  }, []);

  const serviceOptions: { value: string; label: string }[] = [];
  const seenChannels = new Set<string>();
  for (const id of props.services) {
    const ch = channelOf(id);
    if (seenChannels.has(ch.toLowerCase())) continue;
    seenChannels.add(ch.toLowerCase());
    serviceOptions.push({ value: ch, label: providerName(id) });
  }

  const raw = isRawPayloadKind(kind);
  const choice = payloadChoiceOf(kind);
  const hasModel = models.some(payloadModelHasCondition);
  const hasField = fields.some((f) => f.path.trim().length > 0);
  const canSave = hasModel && hasField && !saving && !stale;

  const updateModel = (index: number, patch: Partial<PayloadModelDraft>) => {
    setModels((list) => list.map((item, i) => (i === index ? { ...item, ...patch } : item)));
  };

  const updateField = (index: number, patch: Partial<PayloadFieldDraft>) => {
    setFields((list) => list.map((item, i) => (i === index ? { ...item, ...patch } : item)));
  };

  const save = async () => {
    if (!canSave || saveStarted.current) return;
    saveStarted.current = true;
    setSaving(true);
    setError(undefined);
    await inTurn(send).finally(() => {
      saveStarted.current = false;
    });
  };

  const send = async () => {
    const nextRule = buildPayloadRule(kind, models, fields);
    const result = await patchWholeSettings(
      api,
      (fresh) => {
        let target: { kind: PayloadKind; index: number } | undefined;
        if (props.editing) {
          const index = findPayloadRuleIndex(fresh.payload, props.editing);
          if (index < 0) return undefined;
          target = { kind: props.editing.kind, index };
        }
        return { payload: savePayloadRule(fresh.payload, target, nextRule) };
      },
      () => live.current,
    );
    if (!live.current) {
      if (result.kind === "saved") props.onFresh(result.body);
      else if (result.kind === "unauthorized") unauthorized();
      else if (result.kind !== "aborted") props.onFresh(undefined);
      return;
    }
    setSaving(false);
    switch (result.kind) {
      case "aborted":
        return;
      case "unauthorized":
        return unauthorized();
      case "no_body":
        return setError(t("noSettings"));
      case "changed":
        props.onFresh(undefined);
        setStale(true);
        return setError(t("ruleChangedElsewhere"));
      case "error":
        if (result.status === 422 || result.status === 409) props.onRefused();
        return setError(result.message);
      case "saved":
        return props.onSaved(result.body);
    }
  };

  return (
    <ConfigDialog title={props.editing ? t("editRuleTitle") : t("newRuleTitle")} close={props.onClose}>
      <div class="models-dialog-body">
        <div class="models-dialog-section">
          <Choices<PayloadChoice>
            label={t("whatItDoes")}
            value={choice}
            choices={[
              { value: "default", label: t("fillIn") },
              { value: "override", label: t("alwaysSet") },
              { value: "filter", label: t("removeFields") },
            ]}
            onChange={(next) => setKind(next)}
          />
          {raw && <p class="models-dialog-hint">{t("rawJsonHint")}</p>}
        </div>

        <section class="models-dialog-section">
          <h3>{t("forModels")}</h3>
          <div class="models-edit-list">
            {models.length > 0 && (
              <div class="models-payload-model-row models-list-head" aria-hidden="true">
                <span>{t("modelName")}</span>
                <span>{t("aiService")}</span>
              </div>
            )}
            {models.map((row, index) => {
              const unknownProto =
                row.protocol && !seenChannels.has(row.protocol.toLowerCase()) ? row.protocol : undefined;
              const extraCount = extraConditionCount(row.extra);
              return (
                <div key={index} class="models-rule-item">
                  <div class="models-payload-model-row">
                    <input
                      type="text"
                      data-slot="input"
                      class="mono"
                      aria-label={t("modelPattern")}
                      placeholder={t("modelPatternPlaceholder")}
                      spellcheck={false}
                      value={row.name}
                      onInput={(e) => updateModel(index, { name: e.currentTarget.value })}
                    />
                    <Select<string>
                      size="small"
                      label={t("aiService")}
                      value={row.protocol}
                      options={[
                        { value: "", label: t("anyService") },
                        ...serviceOptions,
                        ...(unknownProto ? [{ value: unknownProto, label: unknownProto }] : []),
                      ]}
                      onChange={(protocol) => updateModel(index, { protocol })}
                    />
                    <IconButton
                      variant="ghost"
                      size="small"
                      icon="trash"
                      label={t("removeModel")}
                      onClick={() => setModels((list) => list.filter((_, i) => i !== index))}
                    />
                  </div>
                  {extraCount > 0 && (
                    <p class="models-dialog-hint">{t("moreConditions", { count: extraCount })}</p>
                  )}
                </div>
              );
            })}
          </div>
          <div class="models-add">
            <Button onClick={() => setModels((list) => [...list, { name: "", protocol: "", extra: {} }])}>
              {t("addModel")}
            </Button>
          </div>
        </section>

        <section class="models-dialog-section">
          <h3>{t("fields")}</h3>
          <div class="models-edit-list">
            {fields.length > 0 && (
              <div
                class={
                  kind === "filter"
                    ? "models-hidden-row models-list-head"
                    : "models-payload-field-row models-list-head"
                }
                aria-hidden="true"
              >
                <span>{t("field")}</span>
                {kind !== "filter" && <span>{t("fieldValue")}</span>}
              </div>
            )}
            {fields.map((row, index) => (
              <div key={index} class={kind === "filter" ? "models-hidden-row" : "models-payload-field-row"}>
                <input
                  type="text"
                  data-slot="input"
                  class="mono"
                  aria-label={t("fieldPath")}
                  placeholder={t("fieldPathPlaceholder")}
                  spellcheck={false}
                  value={row.path}
                  onInput={(e) => updateField(index, { path: e.currentTarget.value })}
                />
                {kind !== "filter" && (
                  <input
                    type="text"
                    data-slot="input"
                    class="mono"
                    aria-label={t("fieldValue")}
                    placeholder={t("fieldValuePlaceholder")}
                    spellcheck={false}
                    value={row.value}
                    onInput={(e) => updateField(index, { value: e.currentTarget.value })}
                  />
                )}
                <IconButton
                  variant="ghost"
                  size="small"
                  icon="trash"
                  label={t("removeField")}
                  onClick={() => setFields((list) => list.filter((_, i) => i !== index))}
                />
              </div>
            ))}
          </div>
          <div class="models-add">
            <Button onClick={() => setFields((list) => [...list, { path: "", value: "" }])}>
              {t("addField")}
            </Button>
          </div>
        </section>

        {error && <Notice tone="danger">{error}</Notice>}

        <div class="actions models-dialog-foot">
          <Button variant="primary" disabled={!canSave} busy={saving} onClick={() => void save()}>
            {t("save")}
          </Button>
          <Button onClick={props.onClose}>{t("cancel")}</Button>
        </div>
      </div>
    </ConfigDialog>
  );
}
