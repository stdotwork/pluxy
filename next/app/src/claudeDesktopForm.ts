export const PACKAGE = "pluxy/claude-desktop";
export const PROFILE_ID = "00000000-0000-4000-8000-000000831700";
export const FILES = [
  "claude_desktop_config.json",
  `configLibrary/${PROFILE_ID}.json`,
  "configLibrary/_meta.json",
] as const;
export const MODELS_MAX = 16;
export const MISSING_LIBRARY = "Claude Desktop's configuration library does not exist yet";

export interface Row {
  model: string;
  alias: string;
  one_m: boolean;
}

export interface ReadBack {
  state: "configured" | "not-configured" | "needs-update" | "refused";
  reason?: string;
  base_url?: string | null;
  key_set?: boolean;
  models?: Row[];
}

export const fresh = (): Row[] => [
  { model: "claude-opus-5-5", alias: "", one_m: false },
  { model: "claude-sonnet-5-5", alias: "", one_m: false },
  { model: "claude-haiku-5-5", alias: "", one_m: false },
];

export function rowsFrom(r: ReadBack): Row[] {
  if (r.state === "refused" || !r.models || r.models.length === 0) return fresh();
  return r.models.map((m) => ({ model: m.model, alias: m.alias, one_m: m.one_m === true }));
}

export function ready(rows: Row[]): boolean {
  const id = (s: string) => /^\S*$/.test(s.trim());
  return (
    rows.length >= 1 &&
    rows.length <= MODELS_MAX &&
    rows.every((r) => r.model.trim() !== "" && id(r.model) && id(r.alias))
  );
}

export const missingLibrary = (error: string | undefined) => !!error?.includes(MISSING_LIBRARY);

export type AliasState = "none" | "served" | "missing" | "unknown";

const folded = (name: string) => name.replace(/[A-Z]/g, (c) => c.toLowerCase());

export function aliasState(row: Row, served: ReadonlySet<string> | undefined): AliasState {
  const alias = row.alias.trim();
  if (alias === "" || folded(alias) === folded(row.model.trim())) return "none";
  if (!served) return "unknown";
  return served.has(alias) ? "served" : "missing";
}

export const aliasCancelled = (error: string | undefined) => error === "cancelled";
