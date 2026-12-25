import type { Package, ServedModel } from "../api";
import type {
  ModelAlias,
  ModelNamesEntry,
  PayloadFilterRule,
  PayloadModel,
  PayloadRule,
  PayloadRules,
} from "../api/settings";

export interface RenameDraft {
  name: string;
  alias: string;
  fork: boolean;
  display_name: string;
  force_mapping: boolean;
}

const PLAIN_PAYLOAD_KINDS = ["default", "default-raw", "override", "override-raw"] as const;

export type PayloadPlainKind = (typeof PLAIN_PAYLOAD_KINDS)[number];

export const PAYLOAD_KINDS = [...PLAIN_PAYLOAD_KINDS, "filter"] as const;

export type PayloadKind = (typeof PAYLOAD_KINDS)[number];
export type PayloadChoice = "default" | "override" | "filter";

export type FlatPayloadRule =
  | { kind: PayloadPlainKind; index: number; rule: PayloadRule }
  | { kind: "filter"; index: number; rule: PayloadFilterRule };

export type BuiltPayloadRule =
  | { kind: PayloadPlainKind; rule: PayloadRule }
  | { kind: "filter"; rule: PayloadFilterRule };

export type PayloadModelExtra = Omit<PayloadModel, "name" | "protocol">;

export interface PayloadModelDraft {
  name: string;
  protocol: string;
  extra: PayloadModelExtra;
}

export interface PayloadFieldDraft {
  path: string;
  value: string;
}

export function channelOf(id: string): string {
  if (id === "pluxy/openai-compatible") return "openai";
  return id.slice(id.lastIndexOf("/") + 1);
}

export function modelServices(
  models: readonly ServedModel[] | undefined,
  modelNames: Record<string, ModelNamesEntry> | undefined,
  packages: readonly Pick<Package, "id" | "kinds">[] = [],
): string[] {
  const ids = new Set<string>();
  for (const p of packages) {
    if (p.kinds?.includes("provider")) ids.add(p.id);
  }
  for (const m of models ?? []) {
    if (m.extension) ids.add(m.extension);
  }
  for (const id of Object.keys(modelNames ?? {})) {
    if (id) ids.add(id);
  }
  return [...ids].sort((a, b) => a.localeCompare(b));
}

export function serviceUpstreams(models: readonly ServedModel[] | undefined, extension: string): string[] {
  return [
    ...new Set((models ?? []).filter((m) => m.extension === extension && m.upstream).map((m) => m.upstream)),
  ];
}

export function serviceModelIds(models: readonly ServedModel[] | undefined, extension: string): string[] {
  const ids = new Set<string>();
  for (const m of models ?? []) {
    if (m.extension !== extension) continue;
    if (m.upstream) ids.add(m.upstream);
    if (m.id) ids.add(m.id);
  }
  return [...ids].sort((a, b) => a.localeCompare(b));
}

export const HIDE_ALL = "*";

export function matchesPattern(pattern: string, name: string): boolean {
  const p = pattern.trim().toLowerCase();
  if (p === "") return false;
  const parts = p.split("*");
  let rest = name.toLowerCase();
  if (parts.length === 1) return p === rest;
  const first = parts[0] ?? "";
  const last = parts[parts.length - 1] ?? "";
  if (!rest.startsWith(first)) return false;
  rest = rest.slice(first.length);
  if (!rest.endsWith(last)) return false;
  rest = rest.slice(0, rest.length - last.length);
  for (const mid of parts.slice(1, -1)) {
    const at = rest.indexOf(mid);
    if (at < 0) return false;
    rest = rest.slice(at + mid.length);
  }
  return true;
}

export function patternMatches(pattern: string, names: readonly string[]): string[] {
  return names.filter((name) => matchesPattern(pattern, name));
}

export function hidesAll(patterns: readonly string[]): boolean {
  return patterns.some((p) => p.trim() === HIDE_ALL);
}

export interface ModelNamesCounts {
  renamed: number;
  inReplies: number;
  hidden: number;
  hidesAll: boolean;
}

export function modelNamesCounts(entry: ModelNamesEntry | undefined): ModelNamesCounts {
  const aliases = entry?.model_alias ?? [];
  const patterns = entry?.excluded_models ?? [];
  return {
    renamed: aliases.length,
    inReplies: aliases.filter((a) => a.force_mapping).length,
    hidden: patterns.length,
    hidesAll: hidesAll(patterns),
  };
}

export function modelNamesSummary(
  entry: ModelNamesEntry | undefined,
  labels: {
    renamed: (count: number) => string;
    inReplies: (count: number) => string;
    hidden: (count: number) => string;
    hiddenAll: string;
    none: string;
  },
): string {
  const c = modelNamesCounts(entry);
  if (c.renamed === 0 && c.hidden === 0) return labels.none;
  return [
    c.renamed > 0 ? labels.renamed(c.renamed) : "",
    c.inReplies > 0 ? labels.inReplies(c.inReplies) : "",
    c.hidesAll ? labels.hiddenAll : c.hidden > 0 ? labels.hidden(c.hidden) : "",
  ]
    .filter(Boolean)
    .join(" · ");
}

export function modelNamesDraft(entry: ModelNamesEntry | undefined): {
  aliases: RenameDraft[];
  excluded: string[];
} {
  return {
    aliases: (entry?.model_alias ?? []).map((a) => ({
      name: a.name,
      alias: a.alias,
      fork: !!a.fork,
      display_name: a.display_name ?? "",
      force_mapping: !!a.force_mapping,
    })),
    excluded: [...(entry?.excluded_models ?? [])],
  };
}

function normalizeAlias(a: ModelAlias): ModelAlias {
  const display = (a.display_name ?? "").trim();
  return {
    name: a.name.trim(),
    alias: a.alias.trim(),
    ...(a.fork ? { fork: true } : {}),
    ...(display ? { display_name: display } : {}),
    ...(a.force_mapping ? { force_mapping: true } : {}),
  };
}

export function normalizeAliases(aliases: readonly ModelAlias[]): ModelAlias[] {
  return aliases.map(normalizeAlias);
}

export function normalizeExcluded(excluded: readonly string[]): string[] {
  return excluded.map((s) => s.trim()).filter((s) => s.length > 0);
}

export function modelNamesValid(aliases: readonly RenameDraft[]): boolean {
  return aliases.every((a) => a.name.trim().length > 0 && a.alias.trim().length > 0);
}

export function modelNamesChanged(
  entry: ModelNamesEntry | undefined,
  aliases: readonly RenameDraft[],
  excluded: readonly string[],
): boolean {
  const savedAliases = normalizeAliases(entry?.model_alias ?? []);
  const savedExcluded = (entry?.excluded_models ?? []).map((s) => s.trim()).filter((s) => s.length > 0);
  const nextAliases = normalizeAliases(aliases);
  const nextExcluded = normalizeExcluded(excluded);
  return (
    JSON.stringify(savedAliases) !== JSON.stringify(nextAliases) ||
    JSON.stringify(savedExcluded) !== JSON.stringify(nextExcluded)
  );
}

export function buildModelNamesPatch(
  id: string,
  aliases: readonly RenameDraft[],
  excluded: readonly string[],
): Record<string, ModelNamesEntry> {
  return {
    [id]: {
      model_alias: normalizeAliases(aliases),
      excluded_models: normalizeExcluded(excluded),
    },
  };
}

export const isRawPayloadKind = (kind: PayloadKind): boolean =>
  kind === "default-raw" || kind === "override-raw";

export function payloadChoiceOf(kind: PayloadKind): PayloadChoice {
  if (kind === "default-raw") return "default";
  if (kind === "override-raw") return "override";
  return kind;
}

export function sameJson(a: unknown, b: unknown): boolean {
  if (a === b) return true;
  if (a === null || b === null || typeof a !== "object" || typeof b !== "object") return false;
  if (Array.isArray(a) || Array.isArray(b)) {
    return (
      Array.isArray(a) && Array.isArray(b) && a.length === b.length && a.every((v, i) => sameJson(v, b[i]))
    );
  }
  const aEntries = Object.entries(a).filter(([, v]) => v !== undefined);
  const bEntries = Object.entries(b).filter(([, v]) => v !== undefined);
  if (aEntries.length !== bEntries.length) return false;
  const bMap = new Map(bEntries);
  return aEntries.every(([k, v]) => bMap.has(k) && sameJson(v, bMap.get(k)));
}

export function findPayloadRuleIndex(payload: PayloadRules | undefined, target: FlatPayloadRule): number {
  const list = payload?.[target.kind] ?? [];
  if (target.index < list.length && sameJson(list[target.index], target.rule)) return target.index;
  return list.findIndex((rule) => sameJson(rule, target.rule));
}

export function flattenPayloadRules(payload: PayloadRules | undefined): FlatPayloadRule[] {
  if (!payload) return [];
  const out: FlatPayloadRule[] = [];
  for (const kind of PLAIN_PAYLOAD_KINDS) {
    const list = payload[kind] ?? [];
    for (let index = 0; index < list.length; index++) {
      const rule = list[index];
      if (rule) out.push({ kind, index, rule });
    }
  }
  const filters = payload.filter ?? [];
  for (let index = 0; index < filters.length; index++) {
    const rule = filters[index];
    if (rule) out.push({ kind: "filter", index, rule });
  }
  return out;
}

export function parsePayloadValue(text: string, raw: boolean): unknown {
  if (raw) return text;
  try {
    return JSON.parse(text);
  } catch {
    return text;
  }
}

export function formatPayloadValue(value: unknown, raw: boolean): string {
  if (raw) return typeof value === "string" ? value : (JSON.stringify(value) ?? "");
  if (typeof value === "string") {
    try {
      JSON.parse(value);
      return JSON.stringify(value);
    } catch {
      return value;
    }
  }
  return JSON.stringify(value) ?? "";
}

export function extraConditionCount(model: PayloadModel): number {
  let count = 0;
  count += Object.keys(model.headers ?? {}).length;
  if (model["from-protocol"]?.trim()) count += 1;
  count += model.match?.length ?? 0;
  count += model["not-match"]?.length ?? 0;
  count += model.exist?.length ?? 0;
  count += model["not-exist"]?.length ?? 0;
  return count;
}

export function payloadModelToDraft(model: PayloadModel): PayloadModelDraft {
  const extra: PayloadModelExtra = {};
  if (model.headers && Object.keys(model.headers).length > 0) extra.headers = { ...model.headers };
  if (model["from-protocol"]) extra["from-protocol"] = model["from-protocol"];
  if (model.match && model.match.length > 0) extra.match = structuredClone(model.match);
  if (model["not-match"] && model["not-match"].length > 0)
    extra["not-match"] = structuredClone(model["not-match"]);
  if (model.exist && model.exist.length > 0) extra.exist = [...model.exist];
  if (model["not-exist"] && model["not-exist"].length > 0) extra["not-exist"] = [...model["not-exist"]];
  return {
    name: model.name ?? "",
    protocol: model.protocol ?? "",
    extra,
  };
}

export function payloadModelHasCondition(draft: PayloadModelDraft): boolean {
  return (
    draft.name.trim().length > 0 || draft.protocol.trim().length > 0 || extraConditionCount(draft.extra) > 0
  );
}

export function draftToPayloadModel(draft: PayloadModelDraft): PayloadModel {
  const name = draft.name.trim();
  const protocol = draft.protocol.trim();
  return {
    ...draft.extra,
    ...(name ? { name } : {}),
    ...(protocol ? { protocol } : {}),
  };
}

const MAX_VALUE_SUMMARY = 40;

function summarizePayloadValue(value: unknown, raw: boolean): string {
  const text = formatPayloadValue(value, raw);
  return text.length > MAX_VALUE_SUMMARY ? `${text.slice(0, MAX_VALUE_SUMMARY)}…` : text;
}

export function payloadRuleSummary(
  entry: FlatPayloadRule,
  serviceLabel: (channel: string) => string,
): string {
  const models = (entry.rule.models ?? [])
    .map((m) => {
      const name = m.name?.trim();
      if (!name) return "";
      const proto = m.protocol?.trim();
      return proto ? `${name} on ${serviceLabel(proto)}` : name;
    })
    .filter(Boolean);
  const modelsPart = models.length > 0 ? `for ${models.join(", ")}` : "";
  const raw = isRawPayloadKind(entry.kind);
  const paths =
    entry.kind === "filter"
      ? (entry.rule.params ?? [])
      : Object.entries(entry.rule.params ?? {}).map(
          ([path, value]) => `${path} = ${summarizePayloadValue(value, raw)}`,
        );
  const pathsPart = paths.join(", ");
  return [modelsPart, pathsPart].filter(Boolean).join(" · ");
}

export function buildPayloadRule(
  kind: PayloadKind,
  models: readonly PayloadModelDraft[],
  fields: readonly PayloadFieldDraft[],
): BuiltPayloadRule {
  const nextModels = models.filter(payloadModelHasCondition).map(draftToPayloadModel);
  if (kind === "filter") {
    return {
      kind,
      rule: {
        models: nextModels,
        params: fields.map((f) => f.path.trim()).filter((p) => p.length > 0),
      },
    };
  }
  const raw = isRawPayloadKind(kind);
  const params: Record<string, unknown> = {};
  for (const field of fields) {
    const path = field.path.trim();
    if (!path) continue;
    params[path] = parsePayloadValue(field.value, raw);
  }
  return { kind, rule: { models: nextModels, params } };
}

function cleanPayload(lists: {
  default: PayloadRule[];
  "default-raw": PayloadRule[];
  override: PayloadRule[];
  "override-raw": PayloadRule[];
  filter: PayloadFilterRule[];
}): PayloadRules {
  const out: PayloadRules = {};
  if (lists.default.length > 0) out.default = lists.default;
  if (lists["default-raw"].length > 0) out["default-raw"] = lists["default-raw"];
  if (lists.override.length > 0) out.override = lists.override;
  if (lists["override-raw"].length > 0) out["override-raw"] = lists["override-raw"];
  if (lists.filter.length > 0) out.filter = lists.filter;
  return out;
}

function clonePayloadLists(current: PayloadRules | undefined) {
  return {
    default: structuredClone(current?.default ?? []),
    "default-raw": structuredClone(current?.["default-raw"] ?? []),
    override: structuredClone(current?.override ?? []),
    "override-raw": structuredClone(current?.["override-raw"] ?? []),
    filter: structuredClone(current?.filter ?? []),
  };
}

export function savePayloadRule(
  current: PayloadRules | undefined,
  editing: { kind: PayloadKind; index: number } | undefined,
  next: BuiltPayloadRule,
): PayloadRules {
  const lists = clonePayloadLists(current);
  if (editing && editing.kind === next.kind) {
    if (next.kind === "filter") lists.filter[editing.index] = next.rule;
    else lists[next.kind][editing.index] = next.rule;
  } else {
    if (editing) lists[editing.kind].splice(editing.index, 1);
    if (next.kind === "filter") {
      if (!lists.filter.some((rule) => sameJson(rule, next.rule))) lists.filter.push(next.rule);
    } else if (!lists[next.kind].some((rule) => sameJson(rule, next.rule))) lists[next.kind].push(next.rule);
  }
  return cleanPayload(lists);
}

export function removePayloadRule(
  current: PayloadRules | undefined,
  kind: PayloadKind,
  index: number,
): PayloadRules {
  const lists = clonePayloadLists(current);
  lists[kind].splice(index, 1);
  return cleanPayload(lists);
}
