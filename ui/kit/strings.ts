import type { ComponentChildren } from "preact";

export interface Plural {
  one: string;
  other: string;
}

export type Text = string | Plural;

export type Vars = Record<string, string | number>;

export interface Locale {
  lang: string;
  texts: Record<string, Text>;
}

let locale: Locale | undefined;
let rules = new Intl.PluralRules("en");

export function setLocale(l: Locale | undefined) {
  locale = l;
  rules = new Intl.PluralRules(l?.lang ?? "en");
}

export function format(text: string, vars?: Vars): string {
  if (!vars) return text;
  return text.replace(/\{(\w+)\}/g, (m, name: string) =>
    Object.hasOwn(vars, name) ? String(vars[name]) : m,
  );
}

export function rich(text: string, parts: Record<string, ComponentChildren>): ComponentChildren[] {
  return text
    .split(/\{(\w+)\}/)
    .map((piece, i) => (i % 2 === 0 ? piece : Object.hasOwn(parts, piece) ? parts[piece] : `{${piece}}`));
}

const declared = new Set<string>();

type Args<V> = V extends Plural ? [vars: Vars & { count: number }] : [vars?: Vars];

export function strings<const T extends Record<string, Text>>(namespace: string, english: T) {
  if (declared.has(namespace)) throw new Error(`strings: namespace ${namespace} is declared twice`);
  declared.add(namespace);
  return <K extends keyof T & string>(key: K, ...[vars]: Args<T[K]>): string => {
    const own = locale?.texts[`${namespace}.${key}`];
    const fallback = english[key] as Text;
    const text = own !== undefined && typeof own === typeof fallback ? own : fallback;
    if (typeof text === "string") return format(text, vars);
    const count = Number(vars?.count ?? 0);
    return format(rules.select(count) === "one" ? text.one : text.other, vars);
  };
}
