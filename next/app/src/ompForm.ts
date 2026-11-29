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

export const validModel = (m: string): boolean =>
  m.length > 0 && length(m) <= 240 && !hasSpaceOrControl(m) && !m.includes(",") && !/^[@*]/.test(m);
