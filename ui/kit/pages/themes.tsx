import type { ComponentChildren } from "preact";
import { useEffect, useId, useRef, useState } from "preact/hooks";
import type { Package } from "../api";
import { LinkButton, PlanPill } from "../base";
import { dollars, planAbout, TIER_STEPS, type TierStep } from "../base/tiers";
import { extensionHref, extensionsHash } from "../extensions/links";
import { useHosted } from "../hosted";
import { Icon, type IconName } from "../icons";
import { packageTitle, SettingRow, tryAgainWord, useSavedTick } from "../parts";
import { useSave } from "../save";
import { strings } from "../strings";
import {
  type Layout,
  type LayoutOption,
  MAX_THEME_BYTES,
  type TierLook,
  tokenProperty,
} from "../theme/contract";
import { themeTierLook } from "../theme/engine";
import { readThemeTexts } from "../theme/importFiles";
import type { AddFailure, AppearanceField, Listed } from "../theme/state";
import {
  Button,
  type Choice,
  Choices,
  ConfirmButton,
  Notice,
  PageHead,
  Switch,
  useKit,
  useLoad,
  useThemeState,
} from "../ui";
import { SettingGroup, SettingsColumn } from "./settingGroup";
import { ThemeSample } from "./themePreview";
import { pageTitle } from "./titles";

const t = strings("themes", {
  shared:
    "Panels connected to {host} share the theme, light or dark mode, plan badges, density and layout. Custom CSS stays on this device.",
  lightDark: "Light and dark",
  appearance: "Appearance",
  appearanceAbout: "Light, dark, or whatever your system uses.",
  light: "Light",
  dark: "Dark",
  system: "Follow the system",
  onlyDark: "{name} is dark only. Pick a theme for light and dark below to switch.",
  onlyLight: "{name} is light only. Pick a theme for light and dark below to switch.",
  fromPackage: "From {title}",
  openPackage: "Open {title}",
  moreThemes: "More themes in Extensions",
  plans: "Plan badges",
  plansAbout:
    "Each account shows its plan as a badge. Plans that cost more get a fancier badge, from grey for free plans up to the top plans and API keys.",
  plansLook: "Look",
  plansLookAbout: "How the badges are drawn. A theme can pick one, or draw its own.",
  accent: "Accent",
  metal: "Metal",
  ink: "Ink",
  ladder: "Every plan badge, from the top plans down to free",
  bandTop: "Top plans",
  bandPaid: "Subscriptions",
  bandFree: "Free",
  ladderPrice: "about {price} a month",
  ladderApi: "paid per use",
  ladderFree: "no charge",
  theme: "Theme",
  themeAbout:
    "pluxy keeps the theme, light or dark, plan badges, density and layout, so every panel and app window connected to it looks the same. Only your CSS stays on this device.",
  notSaved: "Could not save appearance changes. {error}",
  notRead: "Could not load pluxy's themes: {error}.",
  currentUnusable: "{name} cannot be used: {error}. Pick another theme or remove it.",
  notTurnedOn: "Could not turn on {name}: {error}.",
  notRemoved: "Could not remove {name}: {error}.",
  warnings: "{name} is on, but part of its file was not used: {warnings}.",
  unusable: "Cannot be used: {error}",
  bothAppearances: "Light and dark",
  lightOnly: "Light only",
  darkOnly: "Dark only",
  drop: "Drop theme files here",
  dropAbout: "pluxy, T3 Code or VS Code .json, up to {limit} KiB each",
  save: "Save theme file",
  remove: "Remove",
  removeLabel: "Remove {name}",
  confirmRemove: "Yes, remove {name}",
  layout: "Layout",
  resetLayout: "Reset layout",
  saving: "Saving…",
  frame: "Frame",
  frameAbout: "The page on a panel inset from the window, or flush with it.",
  inset: "Inset",
  flat: "Flat",
  navigation: "Navigation",
  navigationAbout: "Where the main pages are listed.",
  sidebar: "Sidebar",
  rail: "Rail",
  top: "Top",
  width: "Width",
  widthAbout: "How wide pages may grow.",
  wide: "Wide",
  full: "Full",
  narrow: "Narrow",
  density: "Density",
  densityAbout: "How much space is between things.",
  compact: "Compact",
  normal: "Normal",
  roomy: "Roomy",
  tabs: "Tabs",
  tabsAbout: "Where a page's tabs sit.",
  side: "Side",
  details: "Details",
  detailsAbout: "Where an opened item shows.",
  beside: "Beside",
  below: "Below",
  lists: "Lists",
  listsAbout: "Tables or cards, for the lists that use them.",
  table: "Table",
  cards: "Cards",
  themeNote: "· theme",
  add: "Add a theme",
  addAbout:
    "A pluxy, T3 Code or VS Code theme file (.json). Choose a VS Code theme's light and dark files together to get one theme with both.",
  file: "Choose files",
  paste: "Or paste a theme file",
  addButton: "Add",
  adding: "Adding…",
  added: "Added and turned on {name}.",
  replaced: "Added and turned on {name}, replacing the theme of the same name.",
  addedMany: "Added {others} and {name}, and turned on {name}.",
  fileNotAdded: "{file} was not added: {error}",
  fileNotOn: "{file} was added, but could not be turned on: {error}",
  fileUnread: "the file could not be read",
  notAdded: "Not added: {error}",
  tooLarge: "The file is over {limit} KiB.",
  customCss: "Custom CSS",
  customCssAbout:
    "Turn it off if a custom style hides a control. If this switch is hidden too, add ?safe to the end of the address in your browser's address bar and press Enter.",
  ownCssOn: "{name} adds its own CSS.",
  ownCssOff: "{name} adds its own CSS, turned off with custom CSS.",
  yourCss: "Your CSS",
  cssHint: "Applies as you type, on top of every theme. Style data-part hooks; other markup may change.",
});

type LayoutRow = { [K in LayoutOption]: { label: string; about: string; choices: Choice<Layout[K]>[] } };

const layoutChoices = (): LayoutRow => ({
  frame: {
    label: t("frame"),
    about: t("frameAbout"),
    choices: [
      { value: "inset", label: t("inset") },
      { value: "flat", label: t("flat") },
    ],
  },
  nav: {
    label: t("navigation"),
    about: t("navigationAbout"),
    choices: [
      { value: "sidebar", label: t("sidebar") },
      { value: "rail", label: t("rail") },
      { value: "top", label: t("top") },
    ],
  },
  width: {
    label: t("width"),
    about: t("widthAbout"),
    choices: [
      { value: "wide", label: t("wide") },
      { value: "full", label: t("full") },
      { value: "narrow", label: t("narrow") },
    ],
  },
  tabs: {
    label: t("tabs"),
    about: t("tabsAbout"),
    choices: [
      { value: "top", label: t("top") },
      { value: "side", label: t("side") },
    ],
  },
  detail: {
    label: t("details"),
    about: t("detailsAbout"),
    choices: [
      { value: "side", label: t("beside") },
      { value: "below", label: t("below") },
    ],
  },
  list: {
    label: t("lists"),
    about: t("listsAbout"),
    choices: [
      { value: "table", label: t("table") },
      { value: "cards", label: t("cards") },
    ],
  },
});

const LAYOUT_ORDER: LayoutOption[] = ["frame", "nav", "width", "tabs", "detail", "list"];

const density = (): Choice<string>[] => [
  { value: "0.75", label: t("compact") },
  { value: "1", label: t("normal") },
  { value: "1.25", label: t("roomy") },
];

function noted<V extends string>(choices: Choice<V>[], themeValue: string | undefined): Choice<V>[] {
  return choices.map((c) => (c.value === themeValue ? { ...c, note: t("themeNote") } : c));
}

interface Acts {
  onAct: () => void;
  onProblem: (problem: string) => void;
}

function AppearanceError({ error }: { error: string }) {
  const { themes } = useKit();
  return (
    <Notice tone="danger">
      {t("notSaved", { error })} <Button onClick={() => themes.retryAppearance()}>{tryAgainWord()}</Button>
    </Notice>
  );
}

function AppearanceRow(props: {
  field: AppearanceField;
  name: string;
  about: string;
  children: ComponentChildren;
}) {
  const { appearanceSave } = useThemeState();
  const save = appearanceSave?.field === props.field ? appearanceSave : undefined;
  const saved = useSavedTick();
  const previous = useRef(save);
  useEffect(() => {
    if (save === previous.current) return;
    previous.current = save;
    if (save && !save.saving && !save.error) saved.flash();
    else saved.clear();
  }, [save]);
  return (
    <>
      <SettingRow
        name={props.name}
        description={props.about}
        saving={save?.saving}
        saved={!!save && !save.error && saved.saved}
      >
        {props.children}
      </SettingRow>
      {save?.error && <AppearanceError error={save.error} />}
    </>
  );
}

function IconChoices<V extends string>(props: {
  label: string;
  value: V;
  choices: { value: V; label: string; icon: IconName }[];
  onChange: (v: V) => void;
}) {
  const id = useId();
  return (
    <div class="field choices" data-part="field" role="radiogroup" aria-labelledby={`${id}-l`}>
      <span class="label" id={`${id}-l`}>
        {props.label}
      </span>
      <div class="segments">
        {props.choices.map((c) => (
          <label key={c.value} class="segment">
            <input
              type="radio"
              name={id}
              value={c.value}
              checked={props.value === c.value}
              onChange={() => props.onChange(c.value)}
            />
            <span>
              <Icon name={c.icon} size={14} />
              {c.label}
            </span>
          </label>
        ))}
      </div>
    </div>
  );
}

function LightDark() {
  const themes = useThemeState();
  const theme = themes.current.theme;
  const only = theme.appearance === "both" ? undefined : theme.appearance;
  return (
    <AppearanceRow field="appearance" name={t("appearance")} about={t("appearanceAbout")}>
      {only ? (
        <span class="muted">{t(only === "dark" ? "onlyDark" : "onlyLight", { name: theme.name })}</span>
      ) : (
        <IconChoices
          label={t("appearance")}
          value={themes.choices.appearance}
          choices={[
            { value: "light", label: t("light"), icon: "sun" },
            { value: "dark", label: t("dark"), icon: "moon" },
            { value: "system", label: t("system"), icon: "computer" },
          ]}
          onChange={(appearance) => themes.set({ appearance })}
        />
      )}
    </AppearanceRow>
  );
}

const LADDER: Readonly<Record<TierStep, string>> = {
  "500": "Pro",
  "200": "Ultra",
  api: "API",
  "100": "Max",
  "80": "Business",
  "50": "Premium",
  "30": "Team",
  "20": "Plus",
  "10": "Lite",
  "3": "Starter",
  free: "Free",
};

function ladderCaption(step: TierStep): string {
  if (step === "api") return t("ladderApi");
  if (step === "free") return t("ladderFree");
  return t("ladderPrice", { price: dollars(step) });
}

type Band = "top" | "paid" | "free";

const bandOf = (step: TierStep): Band =>
  step === "free" ? "free" : step === "500" || step === "200" || step === "api" ? "top" : "paid";

const BAND_WORD: Readonly<Record<Band, "bandTop" | "bandPaid" | "bandFree">> = {
  top: "bandTop",
  paid: "bandPaid",
  free: "bandFree",
};

function Ladder() {
  return (
    <ul class="plan-ladder" aria-label={t("ladder")}>
      {TIER_STEPS.map((step, at) => {
        const band = bandOf(step);
        const first = at === 0 || bandOf(TIER_STEPS[at - 1] ?? step) !== band;
        const tier = (part: string) => `var(${tokenProperty(`tier.${step}.${part}`)})`;
        return (
          <li
            key={step}
            data-band={band}
            data-first={first ? "" : undefined}
            style={{
              "--rung": String((TIER_STEPS.length - at) / TIER_STEPS.length),
              "--rung-bg": tier("bg"),
              "--rung-fg": tier("fg"),
              "--rung-border": tier("border"),
              "--rung-ornament": tier("ornament"),
            }}
          >
            <span class="ladder-band" aria-hidden="true">
              {first ? t(BAND_WORD[band]) : ""}
            </span>
            <span class="ladder-pill">
              <PlanPill
                name={LADDER[step]}
                step={step}
                about={planAbout({ plan: LADDER[step], price: step === "free" ? 0 : step })}
              />
            </span>
            <span class="ladder-bar" aria-hidden="true">
              <span class="ladder-fill" data-tier={step} />
            </span>
            <small aria-hidden="true">{ladderCaption(step)}</small>
          </li>
        );
      })}
    </ul>
  );
}

function PlanBadges() {
  const themes = useThemeState();
  const themeLook: TierLook = themeTierLook(themes.current.theme, themes.resolved.appearance) ?? "accent";
  const looks: Choice<TierLook>[] = [
    { value: "accent", label: t("accent") },
    { value: "metal", label: t("metal") },
    { value: "ink", label: t("ink") },
  ];
  return (
    <>
      <AppearanceRow field="plans" name={t("plansLook")} about={t("plansLookAbout")}>
        <Choices<TierLook>
          label={t("plansLook")}
          value={themes.choices.plans ?? themeLook}
          choices={noted(looks, themeLook)}
          onChange={(plans) => themes.set({ plans: plans === themeLook ? undefined : plans })}
        />
      </AppearanceRow>
      <div class="setting-piece ladder-piece">
        <Ladder />
      </div>
    </>
  );
}

function usePackages(listed: Listed[]): readonly Package[] | undefined {
  const { api } = useKit();
  const packages = useLoad("packages", api.packages);
  const loaded = packages.data?.packages;
  const ids = listed.flatMap((l) => (l.package ? [l.package] : [])).join(" ");
  const missing = ids !== "" && ids.split(" ").some((id) => !loaded?.some((p) => p.id === id));
  const reload = packages.reload;
  useEffect(() => {
    if (ids && missing) reload();
  }, [ids, missing, reload]);
  return loaded;
}

const modes = (appearance: "light" | "dark" | "both") =>
  t(appearance === "both" ? "bothAppearances" : appearance === "light" ? "lightOnly" : "darkOnly");

function ModeIcons(props: { appearance: "light" | "dark" | "both" }) {
  const { appearance } = props;
  return (
    <span class="theme-mode-icons" aria-hidden="true">
      {appearance !== "dark" && <Icon name="sun" size={12} />}
      {appearance !== "light" && <Icon name="moon" size={12} />}
    </span>
  );
}

function ThemePicker(props: Acts & { packages?: readonly Package[] }) {
  const themes = useThemeState();
  const id = useId();
  const listed = themes.listed;
  const shown = themes.chosenAppearance;
  const from = (l: Listed) =>
    l.package ? t("fromPackage", { title: packageTitle(l.package, props.packages) }) : undefined;
  const unread = listed
    .filter((l) => !l.offered && !l.problem)
    .map((l) => l.id)
    .join(" ");
  useEffect(() => {
    void themes.loadFiles();
  }, [themes, unread]);
  const remove = async (l: Listed) => {
    props.onAct();
    const error = await themes.removeTheme(l.id);
    if (error) props.onProblem(t("notRemoved", { name: l.name, error }));
  };
  return (
    <div class="theme-grid" role="radiogroup" aria-labelledby={`${id}-l`}>
      <span class="sr-only" id={`${id}-l`}>
        {t("theme")}
      </span>
      {listed.map((l) =>
        l.problem ? (
          <div key={l.id} class="theme-card" data-part="card" data-unusable="">
            <span class="theme-sample" data-empty="" aria-hidden="true">
              <Icon name="alert" size={18} />
            </span>
            <span class="theme-meta">
              <span class="theme-name">{l.name}</span>
            </span>
            <small class="theme-about">{t("unusable", { error: l.problem })}</small>
            {l.package ? (
              <LinkButton href={extensionHref(l.package)}>
                {t("openPackage", { title: packageTitle(l.package, props.packages) })}
              </LinkButton>
            ) : (
              <ConfirmButton
                label={t("removeLabel", { name: l.name })}
                confirmLabel={t("confirmRemove", { name: l.name })}
                onConfirm={() => remove(l)}
              >
                {t("remove")}
              </ConfirmButton>
            )}
          </div>
        ) : (
          <label key={l.id} class="theme-card" data-part="card">
            <input
              type="radio"
              name={id}
              checked={themes.current.theme.id === l.id}
              onChange={async () => {
                props.onAct();
                const error = await themes.select(l.id);
                if (error) props.onProblem(t("notTurnedOn", { name: l.name, error }));
              }}
            />
            {l.offered ? (
              <ThemeSample theme={l.offered.theme} shown={shown} plans={themes.choices.plans} />
            ) : (
              <span class="theme-sample" data-empty="" aria-hidden="true" />
            )}
            <span class="theme-meta">
              <span class="theme-name">{l.name}</span>
              <span class="theme-check" aria-hidden="true">
                <Icon name="check" size={12} />
              </span>
            </span>
            {l.offered && (
              <small class="theme-modes">
                <ModeIcons appearance={l.offered.theme.appearance} />
                {[modes(l.offered.theme.appearance), l.offered.theme.description ? from(l) : undefined]
                  .filter(Boolean)
                  .join(" · ")}
              </small>
            )}
            {(l.offered?.theme.description ?? from(l)) !== undefined && (
              <small class="theme-about" title={l.offered?.theme.description}>
                {l.offered?.theme.description ?? from(l)}
              </small>
            )}
          </label>
        ),
      )}
    </div>
  );
}

function CurrentTheme(
  props: Acts & { onSave: (name: string, text: string) => void; packages?: readonly Package[] },
) {
  const themes = useThemeState();
  const { theme, builtIn } = themes.current;
  const pkg = themes.listed.find((l) => l.id === theme.id)?.package;
  return (
    <>
      <Button
        onClick={() => {
          props.onAct();
          const file = themes.exportFile();
          props.onSave(file.name, file.text);
        }}
      >
        {t("save")}
      </Button>
      {pkg && (
        <LinkButton href={extensionHref(pkg)}>
          {t("openPackage", { title: packageTitle(pkg, props.packages) })}
        </LinkButton>
      )}
      {!builtIn && !pkg && (
        <ConfirmButton
          key={theme.id}
          label={t("removeLabel", { name: theme.name })}
          confirmLabel={t("confirmRemove", { name: theme.name })}
          onConfirm={async () => {
            props.onAct();
            const error = await themes.removeTheme(theme.id);
            if (error) props.onProblem(t("notRemoved", { name: theme.name, error }));
          }}
        >
          {t("remove")}
        </ConfirmButton>
      )}
    </>
  );
}

type FileFailure = AddFailure & { file: string };

type AddResult =
  | { error: string; whole?: true; failed?: FileFailure[] }
  | { added: string; id: string; replaced: boolean; others: string[]; failed: FileFailure[] };

function AddTheme(props: {
  result: AddResult | undefined;
  onResult: (result: AddResult) => void;
  onAct: () => void;
}) {
  const themes = useThemeState();
  const id = useId();
  const [text, setText] = useState("");
  const [busy, setBusy] = useState(false);
  const [over, setOver] = useState(false);
  const { result } = props;
  const said = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (result) said.current?.scrollIntoView?.({ block: "nearest" });
  }, [result]);

  const add = async (source: string) => {
    setBusy(true);
    props.onAct();
    const outcome = await themes.addTheme(source);
    setBusy(false);
    if ("error" in outcome) {
      props.onResult(
        outcome.storedName === undefined
          ? outcome
          : { error: t("fileNotOn", { file: outcome.storedName, error: outcome.error }), whole: true },
      );
      return false;
    }
    const { name, id: added } = themes.current.theme;
    props.onResult({ added: name, id: added, replaced: outcome.replaced, others: [], failed: [] });
    return true;
  };

  const addFiles = async (chosen: readonly File[]) => {
    if (chosen.length === 0) return;
    props.onAct();
    const tooLarge = t("tooLarge", { limit: MAX_THEME_BYTES / 1024 });
    const fits = chosen.filter((f) => f.size <= MAX_THEME_BYTES);
    const failed: FileFailure[] = chosen
      .filter((f) => f.size > MAX_THEME_BYTES)
      .map((f) => ({ file: f.name, error: tooLarge }));
    const [only] = fits;
    if (fits.length === 0) {
      props.onResult(chosen.length === 1 ? { error: tooLarge, whole: true } : { error: "", failed });
      return;
    }
    setBusy(true);
    let texts: string[];
    try {
      texts = await Promise.all(fits.map((f) => f.text()));
    } catch {
      setBusy(false);
      props.onResult({ error: t("fileUnread") });
      return;
    }
    if (chosen.length === 1 && only) {
      await add(texts[0] ?? "");
      return;
    }
    const read = readThemeTexts(texts);
    const named = (at: number) => fits[at]?.name ?? "";
    failed.push(...read.failures.map((f) => ({ file: named(f.source), error: f.error })));
    const added: string[] = [];
    let replaced = false;
    for (const theme of read.themes) {
      const outcome = await themes.addTheme(JSON.stringify(theme.file));
      if (!("error" in outcome)) {
        added.push(themes.current.theme.name);
        replaced = outcome.replaced;
      } else failed.push(...theme.sources.map((at) => ({ file: named(at), ...outcome })));
    }
    setBusy(false);
    const last = added.pop();
    props.onResult(
      last === undefined
        ? { error: "", failed }
        : {
            added: last,
            id: themes.current.theme.id,
            replaced: replaced && added.length === 0,
            others: added,
            failed,
          },
    );
  };

  const failures = result?.failed?.length ? (
    <Notice tone="danger">
      {result.failed.map((f, at) => (
        <p key={at}>
          {t(f.storedName !== undefined ? "fileNotOn" : "fileNotAdded", { file: f.file, error: f.error })}
        </p>
      ))}
    </Notice>
  ) : undefined;
  const outcome =
    result &&
    ("error" in result ? (
      (failures ?? (
        <Notice tone="danger">{result.whole ? result.error : t("notAdded", { error: result.error })}</Notice>
      ))
    ) : (
      <>
        {result.id === themes.current.theme.id && (
          <Notice tone="ok">
            {result.others.length > 0
              ? t("addedMany", { others: result.others.join(", "), name: result.added })
              : t(result.replaced ? "replaced" : "added", { name: result.added })}
          </Notice>
        )}
        {failures}
      </>
    ));
  return (
    <>
      {/* biome-ignore lint/a11y/noStaticElementInteractions: dropping a file is a shortcut for pointers; the file field in it is the way for everyone else */}
      <div
        class="setting-piece theme-drop"
        data-over={over ? "" : undefined}
        onDragOver={(e) => {
          e.preventDefault();
          setOver(true);
        }}
        onDragLeave={() => setOver(false)}
        onDrop={(e) => {
          e.preventDefault();
          setOver(false);
          if (!busy) void addFiles([...(e.dataTransfer?.files ?? [])]);
        }}
      >
        <span class="theme-drop-icon" aria-hidden="true">
          <Icon name="upload" size={16} />
        </span>
        <span class="theme-drop-words">
          <span class="theme-drop-title">{t("drop")}</span>
          <small class="theme-drop-about">{t("dropAbout", { limit: MAX_THEME_BYTES / 1024 })}</small>
        </span>
        <label
          class="b-button theme-choose"
          data-variant="secondary"
          data-size="small"
          data-disabled={busy ? "" : undefined}
        >
          <input
            type="file"
            class="theme-file"
            accept=".json,.jsonc,application/json"
            multiple
            disabled={busy}
            onChange={async (e) => {
              const files = [...(e.currentTarget.files ?? [])];
              e.currentTarget.value = "";
              await addFiles(files);
            }}
          />
          <Icon name="file" size={14} />
          {t("file")}
        </label>
      </div>
      <form
        class="setting-piece field"
        data-part="field"
        onSubmit={async (e) => {
          e.preventDefault();
          if (await add(text)) setText((current) => (current === text ? "" : current));
        }}
      >
        <label class="label" for={`${id}-json`}>
          {t("paste")}
        </label>
        <textarea
          id={`${id}-json`}
          class="mono"
          rows={6}
          spellcheck={false}
          placeholder={
            '{\n  "name": "Nightfall",\n  "appearance": "dark",\n  "canvas": "#1a1b26",\n  "accent": "#7aa2f7"\n}'
          }
          value={text}
          onInput={(e) => {
            props.onAct();
            setText(e.currentTarget.value);
          }}
        />
        <div class="actions">
          <Button type="submit" variant="primary" disabled={busy || text.trim() === ""}>
            {busy ? t("adding") : t("addButton")}
          </Button>
        </div>
      </form>
      {outcome && (
        <div class="setting-piece" ref={said}>
          {outcome}
        </div>
      )}
    </>
  );
}

type NoticeKind = "warnings" | "unusable" | "load" | "action";
const NOTICE_KINDS: NoticeKind[] = ["warnings", "unusable", "load", "action"];

function useNewest(active: Record<NoticeKind, boolean>): NoticeKind | undefined {
  const order = useRef<NoticeKind[]>([]);
  order.current = order.current.filter((k) => active[k]);
  for (const k of NOTICE_KINDS) if (active[k] && !order.current.includes(k)) order.current.push(k);
  return order.current.at(-1);
}

export function ThemesPage() {
  const { settingsHost } = useHosted();
  const themes = useThemeState();
  const { theme, warnings } = themes.current;
  const r = themes.resolved;
  const allWarnings = [...warnings, ...r.warnings];
  const layout = layoutChoices();
  const resetting = themes.appearanceSave?.field === "layout" && themes.appearanceSave.saving;
  const [problem, setProblem] = useState<string>();
  const [addResult, setAddResult] = useState<AddResult>();
  const saved = useSave();
  const cssSaved = useSavedTick();
  const acts: Acts = {
    onAct: () => {
      setProblem(undefined);
      setAddResult(undefined);
      saved.clear();
    },
    onProblem: setProblem,
  };
  const newest = useNewest({
    warnings: allWarnings.length > 0,
    unusable: themes.unusable !== undefined,
    load: themes.problem !== undefined,
    action: problem !== undefined,
  });
  const packages = usePackages(themes.listed);
  const unusableName = themes.unusable
    ? (themes.listed.find((l) => l.id === themes.unusable?.id)?.name ?? themes.unusable.id)
    : "";

  return (
    <>
      <PageHead title={pageTitle("themes")} />
      <SettingsColumn class="theme-sections">
        {settingsHost && <p class="setting-group-about">{t("shared", { host: settingsHost })}</p>}
        <SettingGroup title={t("lightDark")}>
          <LightDark />
        </SettingGroup>

        <SettingGroup
          title={t("theme")}
          about={t("themeAbout")}
          card={false}
          actions={
            <CurrentTheme
              {...acts}
              packages={packages}
              onSave={(name, text) => saved.save(name, text, "application/json")}
            />
          }
        >
          {newest === "action" && <Notice tone="danger">{problem}</Notice>}
          {newest === "load" && (
            <Notice tone="danger">
              {t("notRead", { error: themes.problem ?? "" })}{" "}
              <Button onClick={() => themes.refresh()}>{tryAgainWord()}</Button>
            </Notice>
          )}
          {newest === "unusable" && themes.unusable && (
            <Notice tone="warn">
              {t("currentUnusable", { name: unusableName, error: themes.unusable.problem })}
            </Notice>
          )}
          {newest === "warnings" && (
            <Notice tone="warn">
              {t("warnings", { name: theme.name, warnings: allWarnings.join("; ") })}
            </Notice>
          )}
          <ThemePicker {...acts} packages={packages} />
          <p class="theme-more">
            <a href={extensionsHash({ show: "all", query: "", purpose: "look" })}>{t("moreThemes")}</a>
          </p>
          {saved.notice}
        </SettingGroup>

        <SettingGroup title={t("plans")} about={t("plansAbout")}>
          <PlanBadges />
        </SettingGroup>

        <SettingGroup
          title={t("layout")}
          actions={
            <>
              {resetting && (
                <span class="muted" role="status">
                  {t("saving")}
                </span>
              )}
              <Button disabled={resetting} onClick={() => themes.resetLayout()}>
                {t("resetLayout")}
              </Button>
            </>
          }
        >
          {themes.appearanceSave?.field === "layout" && themes.appearanceSave.error && (
            <AppearanceError error={themes.appearanceSave.error} />
          )}
          {LAYOUT_ORDER.flatMap((option) => {
            const o = layout[option];
            const row = (
              <AppearanceRow key={option} field={option} name={o.label} about={o.about}>
                <Choices<string>
                  label={o.label}
                  value={r.layout[option]}
                  choices={noted(o.choices as Choice<string>[], theme.layout[option] ?? o.choices[0]?.value)}
                  onChange={(v) => themes.setLayout(option, v as Layout[typeof option])}
                />
              </AppearanceRow>
            );
            return option === "width"
              ? [
                  row,
                  <AppearanceRow key="density" field="density" name={t("density")} about={t("densityAbout")}>
                    <Choices
                      label={t("density")}
                      value={r.tokens.density}
                      choices={noted(density(), theme.tokens.density ?? "1")}
                      onChange={(v) => themes.set({ density: v })}
                    />
                  </AppearanceRow>,
                ]
              : [row];
          })}
        </SettingGroup>

        <SettingGroup title={t("add")} about={t("addAbout")}>
          <AddTheme result={addResult} onResult={setAddResult} onAct={acts.onAct} />
        </SettingGroup>

        <SettingGroup title={t("customCss")}>
          <SettingRow name={t("customCss")} description={t("customCssAbout")} saved={cssSaved.saved}>
            <Switch
              label={t("customCss")}
              checked={!themes.choices.safe}
              onChange={(on) => {
                themes.setSafe(!on);
                cssSaved.flash();
              }}
            />
          </SettingRow>
          {theme.css && (
            <p class="setting-piece muted">
              {t(themes.choices.safe ? "ownCssOff" : "ownCssOn", { name: theme.name })}
            </p>
          )}
          <label class="setting-piece field" data-part="field">
            <span class="label">{t("yourCss")}</span>
            <textarea
              class="mono"
              rows={6}
              spellcheck={false}
              placeholder={'[data-part="nav"] { letter-spacing: 0.04em; }'}
              value={themes.choices.css}
              onInput={(e) => themes.set({ css: e.currentTarget.value })}
            />
            <small class="hint">{t("cssHint")}</small>
          </label>
        </SettingGroup>
      </SettingsColumn>
    </>
  );
}
