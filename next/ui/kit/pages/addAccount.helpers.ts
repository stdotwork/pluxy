import type { LoginMethod } from "../api";
import { MAIN_KINDS } from "./setup.helpers";

export const TILES = 4;

export const shortId = (extension: string) => extension.slice(extension.lastIndexOf("/") + 1);

export function splitKinds<T extends { extension: string }>(groups: T[]): { tiles: T[]; more: T[] } {
  if (groups.length <= TILES) return { tiles: groups, more: [] };
  const main = MAIN_KINDS.flatMap((kind) => groups.filter((g) => g.extension === kind.id).slice(0, 1));
  const rest = groups.filter((g) => !main.includes(g));
  const tiles = [...main, ...rest].slice(0, TILES);
  return { tiles, more: groups.filter((g) => !tiles.includes(g)) };
}

export function recommendedWay(methods: LoginMethod[]): string | undefined {
  if (methods.length < 2) return undefined;
  return methods.find((method) => method.kind === "browser")?.method;
}
