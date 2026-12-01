import type { Host } from "../host";
import { seg } from "./path";

export type PieceShape = "stat" | "meters" | "list" | "chart" | "annotations";

export type PieceTone = "neutral" | "good" | "warn" | "bad" | "info";

export interface StatData {
  value: number;
  unit?: string;
  label: string;
  delta?: number;
  tone?: PieceTone;
}

export interface MeterItem {
  label: string;
  used_percent?: number;
  used?: number;
  limit?: number;
  unit?: string;
  resets_at?: number;
  tone?: PieceTone;
}

export interface ListItem {
  title: string;
  detail?: string;
  badge?: string;
  tone?: PieceTone;
  href?: string;
}

export interface ChartSeries {
  label: string;
  points: [number, number][];
}

export interface ChartData {
  kind: "line" | "bar" | "area";
  unit?: string;
  series: ChartSeries[];
}

export interface Annotation {
  label: string;
  value: string;
  tone?: PieceTone;
}

export type PieceData =
  | { shape: "stat"; data: StatData }
  | { shape: "meters"; data: { items: MeterItem[] } }
  | { shape: "list"; data: { items: ListItem[] } }
  | { shape: "chart"; data: ChartData }
  | { shape: "annotations"; data: { items: Annotation[] } };

export interface Piece {
  package: string;
  package_title: string;
  id: string;
  title: string;
  summary?: string;
  shape: PieceShape;
  source: string;
  refresh_seconds: number;
  data?: unknown;
  bad?: string;
  error?: { code: string; message: string };
  stale?: boolean;
  fetched_at?: string;
}

export interface SlotSuggestion {
  id: string;
  title: string;
  summary: string;
  registry: string;
  version: string;
  sha256?: string;
  tier: string;
  signer?: string;
  kinds?: string[];
  permissions?: string[];
  notice?: string;
}

export interface SlotReply {
  slot: string;
  pieces: Piece[];
  suggestions?: SlotSuggestion[];
  more?: number;
  suggestions_error?: string;
  registries_read?: number;
}

export interface PieceContext {
  account?: string;
  request?: string;
  package?: string;
}

const query = (slot: string | undefined, context: PieceContext) => {
  const q = new URLSearchParams();
  if (slot !== undefined) q.set("slot", slot);
  for (const key of ["account", "request", "package"] as const) {
    const v = context[key];
    if (v !== undefined) q.set(key, v);
  }
  const s = q.toString();
  return s === "" ? "" : `?${s}`;
};

export const piecesApi = (host: Host) => ({
  slot: (slot: string, context: PieceContext = {}) =>
    host.call<SlotReply>("GET", `/pieces${query(slot, context)}`),
  piece: (pkg: string, piece: string, context: Omit<PieceContext, "package"> = {}) =>
    host.call<Piece>(
      "GET",
      `/extensions/${seg(pkg)}/pieces/${encodeURIComponent(piece)}${query(undefined, context)}`,
    ),
  installSuggested: (s: SlotSuggestion, consent: boolean) =>
    host.call<unknown>("POST", "/packages", {
      id: s.id,
      registry: s.registry,
      version: s.version,
      enable: true,
      ...(consent ? { allow_unverified: true, expect_sha256: s.sha256 } : {}),
    }),
});
