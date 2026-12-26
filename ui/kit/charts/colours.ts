import { useContext } from "preact/hooks";
import type { Host } from "../host";
import { providerId } from "../parts/providers";
import { KitContext } from "../ui";

export const SLOTS = 8;
export const OTHER_COLOUR = "var(--px-color-chart-other)";
export const COLOURS_PREF = "chart-colours";

export type EntityKind = "provider" | "tool" | "computer" | "account" | "model";
export type ColourOf = (kind: EntityKind, id: string) => string;

const KNOWN: Partial<Record<EntityKind, Readonly<Record<string, number>>>> = {
  provider: { claude: 1, codex: 2, meta: 3, xai: 4, antigravity: 5, kimi: 6, gemini: 7, devin: 8 },
  tool: {
    "claude-code": 1,
    codex: 2,
    "hermes-agent": 3,
    opencode: 4,
    pi: 5,
    crush: 6,
    "gemini-cli": 7,
    "kilo-cli": 8,
  },
};

const SAME_TOOL: Readonly<Record<string, string>> = {
  gemini: "gemini-cli",
  hermes: "hermes-agent",
  kilo: "kilo-cli",
  omp: "oh-my-pi",
};

const nameOf = (kind: EntityKind, id: string): string => {
  if (kind === "provider") return providerId(id);
  return kind === "tool" && Object.hasOwn(SAME_TOOL, id) ? (SAME_TOOL[id] ?? id) : id;
};

const KEPT: readonly EntityKind[] = ["provider", "tool", "computer"];

const hashOf = (id: string): number => {
  let h = 0;
  for (const ch of id) h = (h * 31 + (ch.codePointAt(0) ?? 0)) >>> 0;
  return h;
};

const isSlot = (v: unknown): v is number => Number.isInteger(v) && Number(v) >= 1 && Number(v) <= SLOTS;

export const slotColour = (slot: number): string => `var(--px-color-chart-${slot})`;

export const toolSlug = (name: string): string =>
  name
    .trim()
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-|-$/g, "");

function readKept(saved: string | null): [string, number][] {
  if (!saved) return [];
  try {
    const parsed: unknown = JSON.parse(saved);
    if (typeof parsed !== "object" || parsed === null) return [];
    return Object.entries(parsed).filter((entry): entry is [string, number] => isSlot(entry[1]));
  } catch {
    return [];
  }
}

export class ColourBook {
  private readonly slots: Map<string, number>;

  constructor(private readonly prefs?: Host["prefs"]) {
    this.slots = new Map(readKept(prefs?.get(COLOURS_PREF) ?? null));
  }

  slotOf(kind: EntityKind, id: string): number {
    const name = nameOf(kind, id);
    const key = `${kind}:${name}`;
    const known = KNOWN[kind];
    const fixed = known && Object.hasOwn(known, name) ? known[name] : undefined;
    const had = this.slots.get(key);
    if (had !== undefined && (fixed === undefined || fixed === had)) return had;
    const slot = fixed ?? this.leastUsed(kind, name);
    this.slots.set(key, slot);
    if (KEPT.includes(kind)) this.keep();
    return slot;
  }

  distinct(kind: EntityKind, ids: readonly string[]): Map<string, number> {
    const out = new Map<string, number>();
    const taken = new Set<number>();
    const clashing: string[] = [];
    for (const id of [...new Set(ids)].sort()) {
      const slot = this.slotOf(kind, id);
      if (taken.has(slot)) clashing.push(id);
      else {
        taken.add(slot);
        out.set(id, slot);
      }
    }
    for (const id of clashing) {
      const from = this.slotOf(kind, id);
      const free = Array.from({ length: SLOTS }, (_, i) => ((from - 1 + i) % SLOTS) + 1).find(
        (slot) => !taken.has(slot),
      );
      taken.add(free ?? from);
      out.set(id, free ?? from);
    }
    return out;
  }

  private leastUsed(kind: EntityKind, name: string): number {
    const uses = Array.from({ length: SLOTS }, () => 0);
    for (const [key, slot] of this.slots)
      if (key.startsWith(`${kind}:`)) uses[slot - 1] = (uses[slot - 1] ?? 0) + 1;
    const start = hashOf(name) % SLOTS;
    let best = start;
    for (let i = 1; i < SLOTS; i++) {
      const at = (start + i) % SLOTS;
      if ((uses[at] ?? 0) < (uses[best] ?? 0)) best = at;
    }
    return best + 1;
  }

  private keep(): void {
    const kept = [...this.slots].filter(([key]) => KEPT.some((kind) => key.startsWith(`${kind}:`)));
    this.prefs?.set(COLOURS_PREF, JSON.stringify(Object.fromEntries(kept)));
  }
}

const books = new WeakMap<object, ColourBook>();
const unkept = new ColourBook();

export function useColourBook(): ColourBook {
  const prefs = useContext(KitContext)?.host.prefs;
  if (!prefs) return unkept;
  const had = books.get(prefs);
  if (had) return had;
  const book = new ColourBook(prefs);
  books.set(prefs, book);
  return book;
}

export function useColours(): ColourOf {
  const book = useColourBook();
  return (kind, id) => slotColour(book.slotOf(kind, id));
}
