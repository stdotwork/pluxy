import { Button as IconButton } from "../base";
import { usePrivacy } from "../privacy";
import { strings } from "../strings";
import { Button } from "../ui";
import { HIDE_ALL, hidesAll, matchesPattern, patternMatches } from "./models.helpers";

const t = strings("hiddenModels", {
  pattern: "Pattern",
  hiddenPattern: "Hidden model pattern",
  placeholder: "gemini-*-preview",
  hint: "* matches any text. gpt-* hides every model whose name starts with gpt-, and * alone hides every model. Case does not count.",
  removeHidden: "Remove hidden model {pattern}",
  add: "Add a model to hide",
  hideAll: "Hide all",
  clear: "Clear",
  matches: { one: "matches {count} model", other: "matches {count} models" },
  matchesNone: "matches no model pluxy knows",
  reading: "Reading the models it knows…",
  noneKnown: "pluxy knows no models here yet, so it cannot show what a pattern matches.",
  choose: {
    one: "Choose from the {count} model pluxy knows",
    other: "Choose from the {count} models pluxy knows",
  },
  chooseHint: "Tick a model to hide it.",
  hiddenBy: "hidden by {pattern}",
  hidesAll: "Every model is hidden.",
  hiding: "Hides {hidden} of {known} models.",
});

export function HiddenModels(props: {
  patterns: string[];
  onChange: (next: string[]) => void;
  known: readonly string[] | undefined;
  heading?: boolean;
}) {
  const p = usePrivacy();
  const { patterns, onChange, known } = props;
  const set = (index: number, value: string) =>
    onChange(patterns.map((item, i) => (i === index ? value : item)));
  const hiddenNames =
    known?.filter((name) => patterns.some((pattern) => matchesPattern(pattern, name))) ?? [];
  const exact = (name: string) => patterns.findIndex((x) => x.trim().toLowerCase() === name.toLowerCase());
  const toggle = (name: string, hide: boolean) => {
    if (hide) {
      if (exact(name) < 0) onChange([...patterns.filter((x) => x.trim() !== ""), name]);
      return;
    }
    onChange(patterns.filter((x) => x.trim().toLowerCase() !== name.toLowerCase()));
  };
  const named = patterns.filter((x) => x.trim() !== "");
  return (
    <div class="hidden-models" data-part="hidden-models">
      {patterns.length > 0 && (
        <div class="models-edit-list">
          {props.heading && (
            <div class="hidden-models-row models-list-head" aria-hidden="true">
              <span>{t("pattern")}</span>
            </div>
          )}
          {patterns.map((pattern, index) => {
            const matched = known ? patternMatches(pattern, known) : [];
            return (
              <div key={index} class="hidden-models-row">
                <input
                  type="text"
                  data-slot="input"
                  class="mono"
                  aria-label={t("hiddenPattern")}
                  placeholder={t("placeholder")}
                  spellcheck={false}
                  autocomplete="off"
                  value={pattern}
                  onInput={(e) => set(index, e.currentTarget.value)}
                />
                <PatternReach pattern={pattern} matched={matched} known={known} />
                <IconButton
                  variant="ghost"
                  size="small"
                  icon="trash"
                  label={t("removeHidden", { pattern })}
                  onClick={() => onChange(patterns.filter((_, i) => i !== index))}
                />
              </div>
            );
          })}
        </div>
      )}
      <p class="models-dialog-hint">{t("hint")}</p>
      {known && known.length > 0 && named.length > 0 && (
        <p class="hidden-models-total" data-part="hidden-models-total">
          {hidesAll(patterns)
            ? t("hidesAll")
            : t("hiding", { hidden: hiddenNames.length, known: known.length })}
        </p>
      )}
      <div class="hidden-models-actions">
        <Button onClick={() => onChange([...patterns, ""])}>{t("add")}</Button>
        <Button disabled={named.length === 1 && hidesAll(named)} onClick={() => onChange([HIDE_ALL])}>
          {t("hideAll")}
        </Button>
        <Button disabled={patterns.length === 0} onClick={() => onChange([])}>
          {t("clear")}
        </Button>
      </div>
      {known === undefined ? (
        <p class="models-dialog-hint">{t("reading")}</p>
      ) : known.length === 0 ? (
        <p class="models-dialog-hint">{t("noneKnown")}</p>
      ) : (
        <details class="hidden-models-pick" data-part="hidden-models-pick">
          <summary>{t("choose", { count: known.length })}</summary>
          <p class="models-dialog-hint">{t("chooseHint")}</p>
          <ul>
            {known.map((name) => {
              const own = exact(name) >= 0;
              const by = patterns.find((x) => matchesPattern(x, name));
              const wildcard = !own && by !== undefined;
              return (
                <li key={name}>
                  <label>
                    <input
                      type="checkbox"
                      checked={own || wildcard}
                      disabled={wildcard}
                      onChange={(e) => toggle(name, e.currentTarget.checked)}
                    />
                    <span class="mono">{p.text(name)}</span>
                    {wildcard && (
                      <span class="hidden-models-by">{t("hiddenBy", { pattern: by.trim() })}</span>
                    )}
                  </label>
                </li>
              );
            })}
          </ul>
        </details>
      )}
    </div>
  );
}

function PatternReach(props: { pattern: string; matched: string[]; known: readonly string[] | undefined }) {
  const p = usePrivacy();
  if (!props.known || props.known.length === 0 || props.pattern.trim() === "") return <span />;
  if (props.matched.length === 0)
    return (
      <span class="hidden-models-reach" data-none="">
        {t("matchesNone")}
      </span>
    );
  return (
    <details class="hidden-models-reach">
      <summary title={props.matched.map((name) => p.text(name)).join("\n")}>
        {t("matches", { count: props.matched.length })}
      </summary>
      <ul class="mono">
        {props.matched.map((name) => (
          <li key={name}>{p.text(name)}</li>
        ))}
      </ul>
    </details>
  );
}
