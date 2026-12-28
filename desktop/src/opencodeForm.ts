import type { ServedModel } from "../../ui/kit/api";
import { hasControl, length, trimText } from "./textRules";

export const PACKAGE = "pluxy/opencode";
export const CLIENT = "OpenCode";

export interface Model {
  id: string;
  name: string;
  attachment: boolean;
  limit?: { context: number; output: number };
  reasoning?: boolean;
  efforts?: string[];
}

type Metadata = Pick<Model, "limit" | "reasoning" | "efforts">;

const EFFORTS = ["minimal", "low", "medium", "high", "xhigh", "max"];

export function metadataOf(m: ServedModel): Metadata {
  const out: Metadata = {};
  const context = m.context_length ?? 0;
  const output = m.max_output_tokens ?? 0;
  if (context > 0 && output > 0) out.limit = { context, output: Math.min(output, context) };
  const c = m.capabilities;
  if (c?.reasoning === undefined) return out;
  out.reasoning = c.reasoning;
  const efforts = [...new Set((c.reasoning_levels ?? []).filter((l) => EFFORTS.includes(l)))];
  if (out.reasoning && efforts.length > 0) out.efforts = efforts;
  return out;
}

const metadata = (m: Model): Metadata => {
  const out: Metadata = {};
  if (m.limit) out.limit = m.limit;
  if (m.reasoning !== undefined) out.reasoning = m.reasoning;
  if (m.efforts) out.efforts = m.efforts;
  return out;
};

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

export function withModels(have: Model[], found: Model[], listedAtStart: string[] = []) {
  const listed = new Set([...listedAtStart, ...have.map((m) => m.id)]);
  return [
    ...have.map((h) => {
      const f = found.find((x) => x.id === h.id);
      if (!f) return h;
      const { efforts: _, ...withoutEfforts } = h;
      return { ...(f.reasoning === false ? withoutEfforts : h), ...metadata(f) };
    }),
    ...found.filter((f, i) => !listed.has(f.id) && found.findIndex((g) => g.id === f.id) === i),
  ];
}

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

export const modelInput = (m: Model) => ({
  id: m.id.trim(),
  name: m.name.trim(),
  attachment: m.attachment,
  ...metadata(m),
});
