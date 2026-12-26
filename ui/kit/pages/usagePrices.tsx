import { useEffect, useId, useRef, useState } from "preact/hooks";
import { problem } from "../api";
import type { CoreSettings, ModelPrice } from "../api/settings";
import { Button, Skeleton } from "../base";
import { exactMoney } from "../parts/cost";
import { strings } from "../strings";
import { Notice, useKit } from "../ui";
import { Fold } from "./fold";
import { changeSettingGuarded } from "./settingsWrite.rules";
import {
  EMPTY_PRICE_FORM,
  formFor,
  type PriceField,
  type PriceForm,
  parsePriceForm,
  withoutPrice,
  withPrice,
} from "./usagePrices.rules";

const t = strings("usage.prices", {
  title: "Model prices",
  about: "Rates apply to new requests only. Models without a price show no cost.",
  without: { one: "{count} model has no price", other: "{count} models have no price" },
  units: "USD per million tokens",
  loading: "Reading your prices…",
  loadFailed: "Could not read your prices.",
  model: "Model",
  input: "Input",
  output: "Output",
  cacheRead: "Cached input",
  cacheWrite: "Cache writes",
  cacheHour: "One-hour writes",
  thinking: "Thinking output",
  optional: "optional",
  save: "Save price",
  add: "Add a price",
  cancel: "Cancel",
  set: "Set a price",
  setLabel: "Set a price for {model}",
  missing: "Used without a price",
  edit: "Edit",
  editLabel: "Edit the price of {model}",
  remove: "Remove",
  removeLabel: "Remove the price of {model}",
  none: "No custom prices",
  needModel: "Enter the model's name as Usage shows it.",
  needRate: "{field} must be a number from 0 to 1,000,000.",
  saved: "Saved. Requests to {model} from now on are priced.",
  changedElsewhere:
    "Your prices changed somewhere else while you were editing. They are shown as they are now; enter yours again.",
});

const FIELD_NAME: Record<Exclude<PriceField, "model">, string> = {
  input: t("input"),
  output: t("output"),
  cache_read: t("cacheRead"),
  cache_write: t("cacheWrite"),
  cache_write_1h: t("cacheHour"),
  reasoning: t("thinking"),
};

const rates = ["input", "output", "cache_read", "cache_write", "cache_write_1h", "reasoning"] as const;

function Rates({ price }: { price: ModelPrice }) {
  return (
    <dl class="usage-rates">
      {rates.map((key) => {
        const value = price[key];
        return value === undefined ? null : (
          <div key={key}>
            <dt>{FIELD_NAME[key]}</dt>
            <dd>{exactMoney(value)}</dd>
          </div>
        );
      })}
    </dl>
  );
}

type Prices = CoreSettings["models"]["prices"];

export function UsagePrices(props: { unpriced: readonly string[]; onSaved: () => void }) {
  const { api, unauthorized } = useKit();
  const [settings, setSettings] = useState<CoreSettings>();
  const [loadError, setLoadError] = useState<string>();
  const [form, setForm] = useState<PriceForm>(EMPTY_PRICE_FORM);
  const [error, setError] = useState<string>();
  const [done, setDone] = useState<string>();
  const [saving, setSaving] = useState(false);
  const [open, setOpen] = useState(false);
  const [opened, setOpened] = useState(0);
  const formBox = useRef<HTMLDivElement>(null);
  const addButton = useRef<HTMLButtonElement>(null);
  const list = useId();
  const prices = settings?.models.prices ?? (settings ? {} : undefined);

  useEffect(() => {
    if (!opened) return;
    const fields = [...(formBox.current?.querySelectorAll("input") ?? [])];
    (fields.find((input) => input.value === "") ?? fields[0])?.focus();
  }, [opened]);

  useEffect(() => {
    let live = true;
    void api.coreSettings().then((r) => {
      if (!live) return;
      if (r.status === 401) return unauthorized();
      const why = problem(r);
      if (why === undefined && r.body) setSettings(r.body);
      else setLoadError(why ?? t("loadFailed"));
    });
    return () => {
      live = false;
    };
  }, [api, unauthorized]);

  const write = async (next: Prices, said?: string): Promise<boolean> => {
    setSaving(true);
    setError(undefined);
    setDone(undefined);
    const { reply: r, fresh } = await changeSettingGuarded(api, settings, "models.prices", next, {
      changedElsewhere: t("changedElsewhere"),
    });
    setSaving(false);
    if (fresh) setSettings(fresh);
    if (r.status === 401) {
      unauthorized();
      return false;
    }
    const why = problem(r);
    if (why !== undefined || !r.body) {
      setError(why ?? t("loadFailed"));
      return false;
    }
    setSettings(r.body);
    setDone(said);
    props.onSaved();
    return true;
  };

  const save = async () => {
    const parsed = parsePriceForm(form);
    if (!parsed.ok) {
      return setError(
        parsed.field === "model" ? t("needModel") : t("needRate", { field: FIELD_NAME[parsed.field] }),
      );
    }
    if (
      await write(withPrice(prices ?? {}, parsed.model, parsed.price), t("saved", { model: parsed.model }))
    ) {
      setForm(EMPTY_PRICE_FORM);
      setOpen(false);
    }
  };

  const start = (next: PriceForm) => {
    setForm(next);
    setError(undefined);
    setDone(undefined);
    setOpen(true);
    setOpened((n) => n + 1);
  };

  if (loadError) return <Notice tone="danger">{loadError}</Notice>;
  if (!prices)
    return (
      <div role="status" aria-label={t("loading")}>
        <Skeleton height="220px" shape="card" />
      </div>
    );
  const entries = Object.entries(prices).sort(([a], [b]) => a.localeCompare(b));
  const missing = props.unpriced.filter((model) => !Object.hasOwn(prices, model));
  const field = (name: PriceField, label: string, optional: boolean) => (
    <label class="usage-price-field">
      <span>
        {label}
        {optional && <span class="usage-price-optional"> ({t("optional")})</span>}
      </span>
      <input
        type={name === "model" ? "text" : "number"}
        data-slot="input"
        class={name === "model" ? "mono" : undefined}
        list={name === "model" ? list : undefined}
        min={name === "model" ? undefined : 0}
        step={name === "model" ? undefined : "any"}
        spellcheck={false}
        value={form[name]}
        onInput={(e) => setForm({ ...form, [name]: e.currentTarget.value })}
      />
    </label>
  );
  return (
    <Fold
      part="usage-prices"
      title={t("title")}
      about={missing.length > 0 ? t("without", { count: missing.length }) : undefined}
      open={opened > 0}
    >
      <div class="usage-prices">
        <div class="usage-section-head">
          <p class="usage-unpriced">{t("about")}</p>
          <div class="usage-section-actions">
            <span>{t("units")}</span>
            <Button size="small" icon="plus" buttonRef={addButton} onClick={() => start(EMPTY_PRICE_FORM)}>
              {t("add")}
            </Button>
          </div>
        </div>
        {entries.length === 0 ? (
          <p class="usage-price-empty">{t("none")}</p>
        ) : (
          <ul class="usage-price-list" data-part="usage-price-list">
            {entries.map(([model, price]) => (
              <li key={model}>
                <span class="mono usage-price-model">{model}</span>
                <Rates price={price} />
                <span class="usage-price-actions">
                  <Button
                    variant="ghost"
                    size="small"
                    icon="pencil"
                    label={t("editLabel", { model })}
                    onClick={() => start(formFor(model, price))}
                  >
                    {t("edit")}
                  </Button>
                  <Button
                    variant="ghost"
                    size="small"
                    icon="trash"
                    label={t("removeLabel", { model })}
                    disabled={saving}
                    onClick={() => void write(withoutPrice(prices, model))}
                  >
                    {t("remove")}
                  </Button>
                </span>
              </li>
            ))}
          </ul>
        )}
        {missing.length > 0 && (
          <ul class="usage-price-list" aria-label={t("missing")}>
            <li class="usage-price-group" aria-hidden="true">
              {t("missing")}
              <span class="usage-price-count">{missing.length}</span>
            </li>
            {missing.map((model) => (
              <li key={model} data-unpriced="">
                <span class="mono usage-price-model" title={model}>
                  {model}
                </span>
                <span class="usage-price-actions">
                  <Button
                    variant="ghost"
                    size="small"
                    icon="plus"
                    label={t("setLabel", { model })}
                    onClick={() => start({ ...EMPTY_PRICE_FORM, model })}
                  >
                    {t("set")}
                  </Button>
                </span>
              </li>
            ))}
          </ul>
        )}
        <datalist id={list}>
          {props.unpriced.map((name) => (
            <option key={name} value={name} />
          ))}
        </datalist>
        {open && (
          <div class="usage-price-form" data-part="usage-price-form" ref={formBox}>
            {field("model", t("model"), false)}
            {rates.map((key) => field(key, FIELD_NAME[key], key !== "input" && key !== "output"))}
            <div class="usage-price-buttons">
              <Button
                variant="ghost"
                size="small"
                onClick={() => {
                  setOpen(false);
                  setError(undefined);
                  addButton.current?.focus();
                }}
              >
                {t("cancel")}
              </Button>
              <Button variant="primary" icon="check" size="small" busy={saving} onClick={() => void save()}>
                {t("save")}
              </Button>
            </div>
          </div>
        )}
        {error && <Notice tone="danger">{error}</Notice>}
        {done && (
          <p class="usage-unpriced" role="status">
            {done}
          </p>
        )}
      </div>
    </Fold>
  );
}
