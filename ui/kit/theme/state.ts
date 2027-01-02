import { problem } from "../api";
import { type AppearancePatch, type CoreAppearance, type StoredTheme, themesApi } from "../api/themes";
import type { Host, Reply } from "../host";
import { isLayoutValue, isTierLook, LAYOUT_OPTIONS, type Layout, type Theme } from "./contract";
import {
  type Appearance,
  type Choices,
  DEFAULT_CHOICES,
  type Environment,
  type Resolved,
  resolve,
  ThemeApplier,
} from "./engine";
import { exportThemeText } from "./exchange";
import { parseTheme, parseThemeText } from "./validate";

export type AppearanceField = keyof Layout | "appearance" | "plans" | "density" | "layout";
interface AppearanceSave {
  field: AppearanceField;
  saving: boolean;
  error?: string;
}

export interface Offered {
  theme: Theme;
  builtIn: boolean;
  warnings: string[];
}

export interface Listed {
  id: string;
  name: string;
  builtIn: boolean;
  package?: string;
  offered?: Offered;
  problem?: string;
}

export type ThemeWindow = Pick<Window, "matchMedia" | "addEventListener" | "removeEventListener">;

export type AddFailure = { error: string; storedName?: string };
export type AddOutcome = AddFailure | { replaced: boolean };

const DEFAULT_THEME = "pluxy/default";
const PREF_APPLIED = "applied-theme";
const PREF_CHOICES = "choices";
const PREF_SAFE = "safe";
const PREF_OLD_THEME = "theme";
const PREF_OLD_IMPORTED = "themes";

function readChoices(raw: unknown): Choices {
  const c: Choices = { ...DEFAULT_CHOICES, layout: {} };
  if (typeof raw !== "object" || raw === null) return c;
  const r = raw as Record<string, unknown>;
  if (r.appearance === "light" || r.appearance === "dark" || r.appearance === "system")
    c.appearance = r.appearance;
  if (typeof r.density === "string") c.density = r.density;
  if (isTierLook(r.plans)) c.plans = r.plans;
  if (typeof r.css === "string") c.css = r.css;
  if (typeof r.layout === "object" && r.layout !== null) {
    for (const option of LAYOUT_OPTIONS) {
      const v = (r.layout as Record<string, unknown>)[option];
      if (isLayoutValue(option, v)) (c.layout as Record<string, string>)[option] = v;
    }
  }
  return c;
}

const ok = (r: Reply<unknown>) => r.status >= 200 && r.status < 300;

type Read = { file: unknown; offered: Offered } | { problem: string };

const BUILT_IN_ID = (id: string) =>
  `"id" is ${id}, a built-in theme's ID. Change "id" in the file to your own, such as my/${id.split("/").pop()}, and add it again`;
const GONE = "core does not store this theme any more";

export class ThemeState {
  private builtIns: Offered[];
  private firstBuiltIn: Offered;
  private builtInFiles = new Map<string, unknown>();
  private stored: StoredTheme[] = [];
  private files = new Map<string, Read>();
  private followed?: string;
  private listeners = new Set<() => void>();
  private applier: ThemeApplier;
  private env: Environment;
  private api: ReturnType<typeof themesApi>;
  private last: Promise<unknown> = Promise.resolve();
  private rereading = false;
  private disconnected = false;
  private confirmed: Choices;
  private unauthorized: () => void = () => {};
  themeId: string;
  choices: Choices;
  resolved!: Resolved;
  appearanceSave?: AppearanceSave;
  problem?: string;
  unusable?: { id: string; problem: string };

  constructor(
    private readonly host: Host,
    private readonly doc: Document,
    builtIn: unknown[],
    private readonly win: ThemeWindow = window,
  ) {
    this.applier = new ThemeApplier(doc);
    this.api = themesApi(host);
    this.builtIns = builtIn.flatMap((raw) => {
      const r = parseTheme(raw);
      if (!r.ok) return [];
      this.builtInFiles.set(r.theme.id, raw);
      return [{ theme: r.theme, builtIn: true, warnings: r.warnings }];
    });
    const [firstBuiltIn] = this.builtIns;
    if (!firstBuiltIn) throw new Error("no built-in theme is valid");
    this.firstBuiltIn = firstBuiltIn;
    this.choices = {
      ...readChoices(this.readJSON<unknown>(PREF_CHOICES, {})),
      safe: host.prefs.get(PREF_SAFE) === "1",
    };
    this.confirmed = this.choices;

    const applied = this.readJSON<{ id?: unknown; file?: unknown }>(PREF_APPLIED, {});
    if (typeof applied.id === "string") {
      this.themeId = applied.id;
      if (applied.file !== undefined) this.keep(applied.file, applied.id);
    } else {
      this.themeId = host.prefs.get(PREF_OLD_THEME) ?? DEFAULT_THEME;
      for (const text of this.oldImported()) {
        try {
          this.keep(JSON.parse(text));
        } catch {}
      }
    }

    const dark = win.matchMedia("(prefers-color-scheme: dark)");
    const still = win.matchMedia("(prefers-reduced-motion: reduce)");
    this.env = { systemDark: dark.matches, reducedMotion: still.matches };
    dark.addEventListener("change", (e) => {
      this.env = { ...this.env, systemDark: e.matches };
      this.update();
    });
    still.addEventListener("change", (e) => {
      this.env = { ...this.env, reducedMotion: e.matches };
      this.update();
    });
    this.update();
  }

  get chosenAppearance(): Appearance {
    const { appearance } = this.choices;
    if (appearance !== "system") return appearance;
    return this.env.systemDark ? "dark" : "light";
  }

  private readJSON<T>(name: string, fallback: T): T {
    try {
      const v = this.host.prefs.get(name);
      return v ? ((JSON.parse(v) as T) ?? fallback) : fallback;
    } catch {
      return fallback;
    }
  }

  private oldImported(): string[] {
    const texts = this.readJSON<unknown>(PREF_OLD_IMPORTED, []);
    return Array.isArray(texts) ? texts.filter((t) => typeof t === "string") : [];
  }

  private keep(file: unknown, id?: string): string | undefined {
    const r = parseTheme(file);
    const as = id ?? (r.ok ? r.theme.id : undefined);
    if (as === undefined) return r.ok ? undefined : r.error;
    if (this.builtInFiles.has(as)) return BUILT_IN_ID(as);
    if (!r.ok) {
      this.files.set(as, { problem: r.error });
      return r.error;
    }
    const theme = { ...r.theme, id: as };
    this.files.set(as, { file, offered: { theme, builtIn: false, warnings: r.warnings } });
    if (!this.stored.some((s) => s.id === as)) {
      this.stored = [...this.stored, { id: as, name: theme.name, bytes: 0 }];
    }
    return undefined;
  }

  private usable(id: string): { file: unknown; offered: Offered } | undefined {
    const read = this.files.get(id);
    return read && "offered" in read ? read : undefined;
  }

  get listed(): Listed[] {
    return [
      ...this.builtIns.map((o) => ({ id: o.theme.id, name: o.theme.name, builtIn: true, offered: o })),
      ...this.stored
        .filter((s) => !this.builtInFiles.has(s.id))
        .map((s) => {
          const read = this.files.get(s.id);
          return {
            id: s.id,
            name: s.name || s.id,
            builtIn: false,
            package: s.source === "package" ? s.package : undefined,
            offered: read && "offered" in read ? read.offered : undefined,
            problem: read && "problem" in read ? read.problem : undefined,
          };
        }),
    ];
  }

  get current(): Offered {
    return (
      this.builtIns.find((o) => o.theme.id === this.themeId) ??
      this.usable(this.themeId)?.offered ??
      this.firstBuiltIn
    );
  }

  subscribe(fn: () => void) {
    this.listeners.add(fn);
    return () => {
      this.listeners.delete(fn);
    };
  }

  private update() {
    if (this.disconnected) return;
    this.resolved = resolve(this.current.theme, this.choices, this.env);
    this.applier.apply(this.resolved);
    for (const fn of this.listeners) fn();
  }

  private apply(id: string) {
    if (this.disconnected) return;
    this.themeId = id;
    const read = this.usable(id);
    this.host.prefs.set(PREF_APPLIED, JSON.stringify(read ? { id, file: read.file } : { id }));
    this.update();
  }

  private appearanceFromCore(a: CoreAppearance): Choices {
    const layout: Partial<Layout> = {};
    for (const option of LAYOUT_OPTIONS) {
      const v = a.layout?.[option];
      if (isLayoutValue(option, v)) (layout as Record<string, string>)[option] = v;
    }
    const next: Choices = {
      ...this.choices,
      appearance: a.mode === "light" || a.mode === "dark" ? a.mode : "system",
      layout,
    };
    delete next.density;
    delete next.plans;
    if (a.density) next.density = a.density;
    if (isTierLook(a.plans)) next.plans = a.plans;
    return next;
  }

  private appearancePatch(): AppearancePatch {
    const layout: Record<string, string | null> = {};
    for (const option of LAYOUT_OPTIONS) layout[option] = this.choices.layout[option] ?? null;
    return {
      mode: this.choices.appearance,
      plans: this.choices.plans ?? "",
      density: this.choices.density ?? "",
      layout,
    };
  }

  private async readAppearance(): Promise<void> {
    if (this.appearanceSave?.saving) return;
    const r = await this.api.appearance();
    if (this.disconnected || this.appearanceSave?.saving || !ok(r) || !r.body) return;
    if (!r.body.saved) {
      const mine = this.choices;
      if (mine.appearance !== "system" || mine.density || mine.plans || Object.keys(mine.layout).length > 0)
        await this.pushAppearance();
      return;
    }
    const next = this.appearanceFromCore(r.body);
    const { safe: _s, css: _c, ...before } = this.choices;
    const { safe: _s2, css: _c2, ...after } = next;
    if (JSON.stringify(before) === JSON.stringify(after)) {
      if (this.appearanceSave?.error) {
        this.saveChoices(next);
        this.appearanceSave = undefined;
        for (const fn of this.listeners) fn();
      }
      return;
    }
    this.appearanceSave = undefined;
    this.choices = next;
    this.saveChoices(next);
    this.update();
  }

  private sendAppearance(field: AppearanceField) {
    const save = { field, saving: true };
    this.appearanceSave = save;
    void this.queue(() => this.pushAppearance(save));
  }

  retryAppearance() {
    if (!this.appearanceSave?.error) return;
    this.sendAppearance(this.appearanceSave.field);
    for (const fn of this.listeners) fn();
  }

  private async pushAppearance(save = this.appearanceSave): Promise<void> {
    const sent = this.choices;
    const r = await this.api.setAppearance(this.appearancePatch()).catch(() => ({ status: 0 }));
    const error = ok(r) ? undefined : this.failure(r) || `core answered ${r.status}`;
    if (error === undefined) this.saveChoices(sent);
    if (this.appearanceSave !== save) return;
    if (!save?.saving && !save?.error && !error) return;
    this.appearanceSave = { field: save?.field ?? "appearance", saving: false, error };
    for (const fn of this.listeners) fn();
  }

  private saveChoices(confirmed: Choices) {
    if (this.disconnected) return;
    this.confirmed = confirmed;
    const { safe: _safe, ...rest } = confirmed;
    this.host.prefs.set(PREF_CHOICES, JSON.stringify({ ...rest, css: this.choices.css }));
  }

  private queue<T>(work: () => Promise<T>): Promise<T> {
    const run = this.last.then(work, work);
    this.last = run.catch(() => {});
    return run;
  }

  private failure(r: Reply<unknown>, byItself = false): string | undefined {
    if (r.status === 401 && !byItself) this.unauthorized();
    return problem(r);
  }

  connect(unauthorized: () => void = () => {}): () => void {
    this.disconnected = false;
    this.unauthorized = unauthorized;
    const reread = () => {
      if (this.doc.visibilityState !== "hidden") void this.refresh();
    };
    this.win.addEventListener("focus", reread);
    this.doc.addEventListener("visibilitychange", reread);
    void this.queue(async () => {
      await this.moveOld();
      await this.read(true);
    });
    return () => {
      this.disconnected = true;
      this.unauthorized = () => {};
      this.win.removeEventListener("focus", reread);
      this.doc.removeEventListener("visibilitychange", reread);
    };
  }

  refresh(): Promise<void> {
    if (this.rereading) return this.last.then(() => {});
    this.rereading = true;
    return this.queue(() => {
      this.rereading = false;
      return this.read(false);
    });
  }

  private mark(current: string): string {
    const id = current || DEFAULT_THEME;
    return `${id} ${this.stored.find((s) => s.id === id)?.bytes ?? ""}`;
  }

  private async read(first: boolean) {
    const r = await this.api.storedThemes();
    if (!ok(r) || !r.body) {
      this.problem = this.failure(r, true);
      for (const fn of this.listeners) fn();
      return;
    }
    this.problem = undefined;
    this.unusable = undefined;
    await this.readAppearance();
    const before = new Map(this.stored.map((s) => [s.id, s.bytes]));
    this.stored = r.body.themes ?? [];
    for (const id of [...this.files.keys()]) {
      const now = this.stored.find((s) => s.id === id);
      if (!now || (before.get(id) !== now.bytes && id !== this.themeId)) this.files.delete(id);
    }
    const id = r.body.current || DEFAULT_THEME;
    const mark = this.mark(r.body.current);
    const reread = first || mark !== this.followed ? undefined : await this.replacedFile(id);
    if (first || mark !== this.followed || reread) {
      if (this.builtInFiles.has(id)) {
        this.followed = mark;
        this.apply(id);
        return;
      }
      if (this.stored.some((s) => s.id === id)) {
        const why = await this.fetchFile(id, true, reread);
        if (why === undefined) {
          this.followed = mark;
          this.apply(id);
          return;
        }
        if (why === GONE) {
          this.followed = mark;
          this.apply(DEFAULT_THEME);
          return;
        }
        const read = this.files.get(id);
        if (read && "problem" in read) this.unusable = { id, problem: read.problem };
        else this.problem = `${id}: ${why}`;
      } else {
        this.followed = mark;
        this.apply(DEFAULT_THEME);
        return;
      }
    }
    if (!this.usable(this.themeId) && !this.builtInFiles.has(this.themeId)) this.apply(DEFAULT_THEME);
    else for (const fn of this.listeners) fn();
  }

  private async replacedFile(id: string): Promise<Reply<unknown> | undefined> {
    const held = this.usable(id);
    if (!held || !this.stored.some((s) => s.id === id)) return undefined;
    const r = await this.api.themeFile(id);
    return ok(r) && JSON.stringify(r.body) !== JSON.stringify(held.file) ? r : undefined;
  }

  private async fetchFile(id: string, byItself = false, reply?: Reply<unknown>): Promise<string | undefined> {
    const r = reply ?? (await this.api.themeFile(id));
    if (r.status === 404) {
      this.forget(id);
      return GONE;
    }
    if (!ok(r)) return this.failure(r, byItself);
    return this.keep(r.body, id);
  }

  private forget(id: string) {
    this.stored = this.stored.filter((s) => s.id !== id);
    this.files.delete(id);
    for (const fn of this.listeners) fn();
  }

  private async moveOld() {
    const prefs = this.host.prefs;
    const oldTheme = prefs.get(PREF_OLD_THEME);
    if (oldTheme === null && prefs.get(PREF_OLD_IMPORTED) === null) return;
    const list = await this.api.storedThemes();
    if (!ok(list) || !list.body) return;
    const held = new Set((list.body.themes ?? []).map((s) => s.id));
    let moved = true;
    for (const text of this.oldImported()) {
      const r = parseThemeText(text);
      if (!r.ok || this.builtInFiles.has(r.theme.id) || held.has(r.theme.id)) continue;
      const put = await this.api.storeTheme(r.theme.id, JSON.parse(text));
      if (put.status === 0 || put.status === 401) return;
      if (!ok(put)) {
        moved = false;
        continue;
      }
      held.add(r.theme.id);
    }
    if (!list.body.current && oldTheme && (this.builtInFiles.has(oldTheme) || held.has(oldTheme))) {
      const set = await this.api.selectTheme(oldTheme);
      if (set.status === 0 || set.status === 401) return;
      if (!ok(set)) moved = false;
    }
    if (!moved) return;
    prefs.set(PREF_OLD_IMPORTED, null);
    prefs.set(PREF_OLD_THEME, null);
  }

  loadFiles(): Promise<void> {
    return this.queue(async () => {
      const missing = this.stored.filter((s) => !this.files.has(s.id) && !this.builtInFiles.has(s.id));
      if (missing.length === 0) return;
      for (const s of missing) await this.fetchFile(s.id, true);
      for (const fn of this.listeners) fn();
    });
  }

  select(id: string): Promise<string | undefined> {
    return this.queue(async () => {
      if (!this.builtInFiles.has(id) && !this.usable(id)) {
        const why = await this.fetchFile(id);
        if (why) return why;
      }
      return this.turnOn(id);
    });
  }

  private async turnOn(id: string): Promise<string | undefined> {
    const before = this.themeId;
    this.apply(id);
    const r = await this.api.selectTheme(id);
    if (!ok(r)) {
      this.apply(before);
      return this.failure(r);
    }
    this.followed = this.mark(id);
    this.unusable = undefined;
    return undefined;
  }

  setLayout<K extends keyof Layout>(option: K, value: Layout[K] | undefined) {
    const layout = { ...this.choices.layout };
    if (value === undefined) delete layout[option];
    else layout[option] = value;
    this.choices = { ...this.choices, layout };
    this.sendAppearance(option);
    this.update();
  }

  set(change: Partial<Pick<Choices, "appearance" | "density" | "plans" | "css">>) {
    this.choices = { ...this.choices, ...change };
    if ("density" in change && change.density === undefined) delete this.choices.density;
    if ("plans" in change && change.plans === undefined) delete this.choices.plans;
    if ("css" in change) this.saveChoices(this.confirmed);
    if ("appearance" in change) this.sendAppearance("appearance");
    else if ("plans" in change) this.sendAppearance("plans");
    else if ("density" in change) this.sendAppearance("density");
    this.update();
  }

  resetLayout() {
    if (this.appearanceSave?.field === "layout" && this.appearanceSave.saving) return;
    this.choices = { ...this.choices, layout: {} };
    delete this.choices.density;
    this.sendAppearance("layout");
    this.update();
  }

  setSafe(safe: boolean) {
    this.choices = { ...this.choices, safe };
    this.host.prefs.set(PREF_SAFE, safe ? "1" : null);
    this.update();
  }

  async addTheme(text: string): Promise<AddOutcome> {
    const r = parseThemeText(text);
    if (!r.ok) return { error: r.error };
    const id = r.theme.id;
    if (this.builtInFiles.has(id)) return { error: BUILT_IN_ID(id) };
    return this.queue(async () => {
      const file: unknown = r.file ?? JSON.parse(text);
      const replaced = await this.takesPlaceOf(id, file);
      const put = await this.api.storeTheme(id, file);
      if (!ok(put)) return { error: this.failure(put) ?? `core answered ${put.status}` };
      const summary = put.body ?? { id, name: r.theme.name, bytes: 0 };
      this.stored = [...this.stored.filter((s) => s.id !== id), summary].sort((a, b) =>
        a.id < b.id ? -1 : a.id > b.id ? 1 : 0,
      );
      this.files.set(id, { file, offered: { theme: r.theme, builtIn: false, warnings: r.warnings } });
      const why = await this.turnOn(id);
      return why === undefined ? { replaced } : { error: why, storedName: r.theme.name };
    });
  }

  private async takesPlaceOf(id: string, file: unknown): Promise<boolean> {
    if (!this.stored.some((s) => s.id === id)) return false;
    if (!this.files.has(id)) await this.fetchFile(id, true);
    if (!this.stored.some((s) => s.id === id)) return false;
    const read = this.files.get(id);
    if (!read || !("file" in read)) return true;
    return JSON.stringify(read.file) !== JSON.stringify(file);
  }

  removeTheme(id: string): Promise<string | undefined> {
    return this.queue(async () => {
      const r = await this.api.removeStoredTheme(id);
      if (!ok(r) && r.status !== 404) return this.failure(r);
      this.stored = this.stored.filter((s) => s.id !== id);
      this.files.delete(id);
      if (this.themeId === id || this.unusable?.id === id) {
        this.unusable = undefined;
        this.followed = this.mark("");
        this.apply(DEFAULT_THEME);
      } else this.update();
      return undefined;
    });
  }

  exportFile(): { name: string; text: string } {
    const theme = this.current.theme;
    const given = this.builtInFiles.get(theme.id) ?? this.usable(theme.id)?.file;
    const text = isT3File(given) ? `${JSON.stringify(given, null, 2)}\n` : exportThemeText(theme);
    return { name: `${theme.id.split("/").pop()}.json`, text };
  }
}

function isT3File(file: unknown): boolean {
  return typeof file === "object" && file !== null && !Array.isArray(file) && !("theme_version" in file);
}
