import { hasControl, hasSpaceOrControl, length, trimText } from "./textRules";

export const PACKAGE = "pluxy/grok-setup";
export const CLIENT = "Grok Build";
export const WINDOW = 200000;
export const MODELS_MAX = 256;
export const EFFORTS = ["none", "minimal", "low", "medium", "high", "xhigh", "max"];

export interface Entry {
  model: string;
  name: string | null;
  context_window: number | null;
  reasoning_efforts?: string[] | null;
}

export interface ReadBack {
  state: "configured" | "not-configured" | "needs-update" | "refused";
  reason?: string;
  base_url?: string | null;
  key_set?: boolean;
  default?: string | null;
  model?: string | null;
  models?: Entry[];
  legacy?: number;
}

export interface Row {
  model: string;
  name: string;
  window: number;
  windowEdited?: true;
  efforts: string[];
  on: boolean;
}

export function rowsOf(r: ReadBack): Row[] {
  if (r.state === "refused") return [];
  return (r.models ?? []).map((m) => ({
    model: m.model,
    name: m.name ?? m.model,
    window: m.context_window ?? WINDOW,
    efforts: m.reasoning_efforts ?? [],
    on: true,
  }));
}

export const modelOf = (r: ReadBack): string => (r.state === "refused" ? "" : (r.model ?? ""));

export interface Served {
  id: string;
  display_name?: string;
  context_length?: number;
  capabilities?: { reasoning_levels?: string[] };
}

const effortsOf = (m: Served) => (m.capabilities?.reasoning_levels ?? []).filter((e) => EFFORTS.includes(e));

const windowOf = (m: Served) =>
  Number.isInteger(m.context_length) && (m.context_length as number) > 0
    ? (m.context_length as number)
    : WINDOW;

export function withServed(rows: Row[], served: Served[]): Row[] {
  return [
    ...rows.map((r) => {
      const m = served.find((s) => s.id === r.model);
      if (!m) return r;
      const window = !r.windowEdited && r.window === WINDOW ? windowOf(m) : r.window;
      return { ...r, window, efforts: effortsOf(m) };
    }),
    ...served
      .filter((m) => !rows.some((r) => r.model === m.id))
      .map((m) => ({
        model: m.id,
        name: m.display_name || m.id,
        window: windowOf(m),
        efforts: effortsOf(m),
        on: true,
      })),
  ];
}

export const inputOf = (rows: Row[], model: string) => ({
  model: model.trim(),
  models: rows
    .filter((r) => r.on)
    .map((r) => ({
      model: r.model,
      name: r.name === r.model ? "" : r.name,
      context_window: r.window,
      reasoning_efforts: r.efforts,
    })),
});

export const WINDOW_MAX = 100000000;

const TEXT_MAX = 240;

export type Held = "none" | "too-many" | "window" | "text" | "twice" | "model";

const idOk = (id: string) => id !== "" && length(id) <= TEXT_MAX && !hasSpaceOrControl(id);
const nameOk = (name: string) => length(name) <= TEXT_MAX && !hasControl(name);

export function heldOf(rows: Row[], model: string): Held[] {
  const on = rows.filter((r) => r.on);
  if (on.length === 0) return ["none"];
  const held: Held[] = [];
  if (on.length > MODELS_MAX) held.push("too-many");
  if (!on.every((r) => Number.isInteger(r.window) && r.window >= 1 && r.window <= WINDOW_MAX))
    held.push("window");
  const ids = on.map((r) => trimText(r.model));
  if (!on.every((r, i) => idOk(ids[i] as string) && nameOk(trimText(r.name)))) held.push("text");
  if (new Set(ids).size < ids.length) held.push("twice");
  if (!ids.includes(trimText(model))) held.push("model");
  return held;
}
