import { hasControl, length, trimText } from "./textRules";

export const PACKAGE = "pluxy/opencode";
export const CLIENT = "OpenCode";

export interface Model {
  id: string;
  name: string;
  attachment: boolean;
}

export interface ReadBack {
  state: "configured" | "not-configured" | "needs-update" | "refused";
  reason?: string;
  base_url?: string | null;
  key_set?: boolean;
  model?: string | null;
  default_model?: string | null;
  models?: Model[];
  old_provider?: boolean;
  v2_provider?: boolean;
}

const ATTACHMENT_NAMES = [
  "claude",
  "gemini",
  "gpt-4o",
  "gpt-4.1",
  "gpt-5",
  "o3",
  "o4",
  "qwen-vl",
  "qwen2.5-vl",
  "qwen3-vl",
  "glm-4v",
  "glm-4.5v",
  "pixtral",
  "llama-4",
  "kimi-vl",
  "doubao-vision",
  "step-1v",
  "internvl",
  "phi-4-multimodal",
];
export const attachmentDefault = (id: string) => ATTACHMENT_NAMES.some((n) => id.toLowerCase().includes(n));

export const withModels = (have: Model[], found: Model[]) => [
  ...have,
  ...found.filter((f, i) => !have.some((h) => h.id === f.id) && found.findIndex((g) => g.id === f.id) === i),
];

const TEXT_MAX = 240;
export const MODELS_MAX = 256;

export type Held = "none" | "too-many" | "text" | "twice" | "model";

const idOk = (id: string) => id !== "" && length(id) <= TEXT_MAX && !hasControl(id) && !id.includes("#");
const nameOk = (name: string) => length(name) <= TEXT_MAX && !hasControl(name);

export function heldOf(models: Model[], model: string): Held[] {
  const held: Held[] = [];
  if (models.length === 0) return ["none"];
  if (models.length > MODELS_MAX) held.push("too-many");
  const ids = models.map((m) => trimText(m.id));
  if (!models.every((m, i) => idOk(ids[i] as string) && nameOk(trimText(m.name)))) held.push("text");
  if (new Set(ids).size < ids.length) held.push("twice");
  if (!ids.includes(trimText(model))) held.push("model");
  return held;
}
