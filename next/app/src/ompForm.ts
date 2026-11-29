import { hasSpaceOrControl, length } from "./textRules";

export const PACKAGE = "pluxy/omp-setup";
export const CLIENT = "Oh My Pi";

export interface ReadBack {
  state: "configured" | "not-configured" | "needs-update" | "refused";
  reason?: string;
  base_url?: string | null;
  key_set?: boolean;
  model?: string | null;
  default_role?: string | null;
  legacy?: boolean;
}

export const modelOf = (r: ReadBack): string => (r.state === "refused" ? "" : (r.model ?? ""));

/** A model ID Oh My Pi's default role takes as one model: 1 to 240 characters, no spaces, commas
 * (a list of fallbacks) or control characters, not starting with `@` (a role) or `*`. */
export const validModel = (m: string): boolean =>
  m.length > 0 && length(m) <= 240 && !hasSpaceOrControl(m) && !m.includes(",") && !/^[@*]/.test(m);
