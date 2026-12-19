import { parseTheme, parseThemeText, type ThemeResult } from "./validate";
import { pairVsCodeThemes, type VsCodeThemeFile } from "./vscode";

export type ImportedTheme = {
  id: string;
  name: string;
  file: unknown;
  warnings: string[];
  sources: number[];
};

export type ImportFailure = { source: number; error: string };

export type ThemeImports = { themes: ImportedTheme[]; failures: ImportFailure[] };

type Accepted = Extract<ThemeResult, { ok: true }>;

function imported({ theme, warnings }: Accepted, file: unknown, sources: number[]): ImportedTheme {
  return { id: theme.id, name: theme.name, file, warnings, sources };
}

export function readThemeTexts(texts: readonly string[]): ThemeImports {
  const themes: ImportedTheme[] = [];
  const failures: ImportFailure[] = [];
  const vsCode: Array<{ file: VsCodeThemeFile; source: number }> = [];

  texts.forEach((text, source) => {
    const read = parseThemeText(text);
    if (!read.ok) failures.push({ source, error: read.error });
    else if (read.file) vsCode.push({ file: read.file, source });
    else themes.push(imported(read, JSON.parse(text), [source]));
  });

  for (const pair of pairVsCodeThemes(vsCode.map((v) => v.file))) {
    const sources = pair.sources.flatMap((at) => vsCode[at]?.source ?? []);
    const read = parseTheme(pair.file);
    if (read.ok) themes.push(imported(read, pair.file, sources));
    else failures.push(...sources.map((source) => ({ source, error: read.error })));
  }

  const first = (t: ImportedTheme) => Math.min(...t.sources);
  return { themes: themes.sort((a, b) => first(a) - first(b)), failures };
}
