import type { Step } from "./launch";

export function stepOf(steps: ReadonlyMap<string, unknown>, name: string): Step | undefined {
  const value = steps.get(name);
  return typeof value === "object" && value !== null && !Array.isArray(value) ? (value as Step) : undefined;
}

export interface Call {
  ok: boolean;
  detail: string;
}

export interface Box {
  x: number;
  y: number;
  width: number;
  height: number;
}

export interface Probe {
  internals: boolean;
  calls: Record<string, Call>;
  label?: string;
  url?: string;
  area?: Box;
  placed?: Box;
}

export interface ReleaseEvidence {
  no_default?: boolean;
  updater?: { reason?: string; offered?: boolean; call?: { ok?: boolean; error?: string } };
  confirmed?: boolean;
  stable?: unknown;
  cancel_kept?: boolean;
  voided?: { channel_disabled?: boolean; channel_set?: boolean; error?: string; kept?: boolean };
  preview?: unknown;
  notes?: {
    href?: string;
    internals?: boolean;
    scripts?: number;
    images?: number;
    embedded?: number;
    handlers?: number;
    ran?: unknown;
    heading?: string;
    html_left_out?: boolean;
    links?: unknown;
  };
  control?: { ok?: boolean; source?: string };
  notes_probe?: Probe;
  navigation?: {
    unlinked_opened?: unknown;
    opened?: unknown;
    full?: unknown;
    escaped?: unknown;
    stayed?: string;
  };
  downloads?: { refused?: number; saved?: boolean; right_clicks?: number; menu_shown?: boolean };
  expand?: { first_follows?: boolean; collapse_closed?: boolean; expand_follows?: boolean };
  scrolled?: Record<
    string,
    { placed?: Box; want?: unknown; geometry?: { top: number; nav: number } } | undefined
  >;
  offline?: { kept?: boolean; same_time?: boolean; message?: string; area_moved?: boolean };
  closed?: boolean;
}
