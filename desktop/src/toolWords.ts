import type { Reply } from "../../ui/kit/host";
import { usePrivacy } from "../../ui/kit/privacy";
import { shownPath } from "../../ui/kit/save";
import { reply } from "./host";

const WORDS: [RegExp, string][] = [
  [/\bthe core at\b/gi, "pluxy at"],
  [/\b(?:the |a )?core's\b/gi, "pluxy's"],
  [/\banother core\b/gi, "another pluxy"],
  [/\b(?:the |a )?core\b/gi, "pluxy"],
  [/\bclient keys\b/gi, "keys"],
  [/\bclient key\b/gi, "key"],
  [/\bthis device's vault\b/gi, "the app"],
  [/\b(?:the |its )?vault\b/gi, "the app"],
  [/\bnative confirmation\b/gi, "confirmation window"],
];

export const cancelled = (e: string | undefined) => !!e && (e === "cancelled" || e.startsWith("cancelled:"));

export const plainError = (message: string) => WORDS.reduce((m, [from, to]) => m.replace(from, to), message);

export function plainReply<T>(r: Reply<T>): Reply<T> {
  return r.error ? { ...r, error: { ...r.error, message: plainError(r.error.message) } } : r;
}

export const nativeReply = <T>(cmd: string, args?: Record<string, unknown>): Promise<Reply<T>> =>
  reply<T>(cmd, args).then(plainReply);

const HOME_USER = /([\\/](?:home|Users|users)[\\/])([^\\/\s"'`]+)/g;
const PATH_IN_TEXT = /(?<![\w.:/\\-])(?:[A-Za-z]:|~)?(?:[\\/][^\s\\/"'`,;()]+){2,}[\\/]?/g;

export function privatePath(path: string, on: boolean): string {
  if (!on) return path;
  return shownPath(
    path.replace(HOME_USER, (_, root: string) => `${root}***`),
    true,
  );
}

export function useShown() {
  const p = usePrivacy();
  const path = (x: string) => privatePath(x, p.on);
  function text(x: string): string;
  function text(x: string | undefined): string | undefined;
  function text(x: string | undefined) {
    if (!p.on || !x) return x;
    return p.text(x).replace(PATH_IN_TEXT, (m) => privatePath(m, true));
  }
  return { on: p.on, path, text, id: p.id };
}
