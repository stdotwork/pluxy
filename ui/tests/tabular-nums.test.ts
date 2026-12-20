import { expect, test } from "bun:test";
import { readdirSync, readFileSync } from "node:fs";
import { join, relative } from "node:path";

const repoDir = join(import.meta.dir, "..", "..");

const SCANNED = ["ui/kit", "desktop/src"];

const NUMBER_WORDS = new Set([
  "num",
  "number",
  "count",
  "value",
  "pct",
  "percent",
  "time",
  "clock",
  "ago",
  "price",
  "cost",
  "total",
  "tokens",
  "figure",
  "amount",
  "duration",
  "took",
  "port",
  "date",
  "version",
  "stat",
]);

const NUMBER_ELEMENTS = new Set(["time"]);

const NUMBER_ALLOWLIST: string[] = [
  "dd :: definition value cell holding a count, an address or a version, not a label",
  "input :: price input, a typed number",
  "li::before :: numeral of a login step counter",
  ".mono :: monospace class the numeric option of the kit emits on number values",
  ".another-tool-step-n :: step number of a tool setup",
  ".setup-later-mark :: step numeral of setup",
  ".setup-rail-mark :: counter numeral of setup rail",
  ".b-meter-left :: left meter value, a number",
  ".b-meter-pace :: meter pace figure, a number",
  ".b-segment-left :: segment left value, a number",
  ".b-member-line :: member usage figure line, a number",
  ".b-header-freshness :: freshness time in the header",
  ".pc-meter-reset :: meter reset time",
  ".home-fresh :: freshness time",
  ".hq-group-sum :: group sum figure",
  ".hq-balance :: balance figure, a money amount",
  ".activity-day-meta :: day count of activity",
  ".logs-counts :: line, warning and error counts in the Logs footer",
  ".dmap-usage :: device usage figure",
  ".dtl-axis :: time axis labels",
  ".network-url :: URL with its port",
  ".remote-address :: remote address with its port",
  ".sb-badge :: badge count",
  ".config-gutter :: line numbers beside the config file",
  ".config-history-rev :: config revision number",
  ".config-history-when :: time of a config revision",
  ".models-more :: count of further accounts, +N",
  ".order-tier-priority :: priority number in the routing order",
  ".fallback-n :: step number of a fallback chain",
  'input[type="number"] :: number setting input, a typed number',
  ".hl-axis :: time axis labels of the Home timeline",
  ".hl-step :: refill figure on the Home timeline, +N%",
  '[data-part="page-title"] :: page titles that carry counts and ids; lists.spec asserts their digits stay tabular',
];

function parseAllowlist(): Map<string, string> {
  return new Map(
    NUMBER_ALLOWLIST.map((entry) => {
      const [key, reason] = entry.split(" :: ");
      if (!key || !reason) throw new Error(`allowlist entry needs a reason: ${entry}`);
      return [key.trim(), reason.trim()];
    }),
  );
}

function cssFiles(dir: string): string[] {
  return readdirSync(dir, { withFileTypes: true }).flatMap((entry) => {
    const path = join(dir, entry.name);
    if (entry.isDirectory()) return cssFiles(path);
    return entry.name.endsWith(".css") ? [path] : [];
  });
}

function lastCompound(selector: string): string {
  const parts = selector.trim().split(/\s*[>+~]\s*|\s+/);
  return parts[parts.length - 1] ?? "";
}

function isNumberCompound(compound: string): boolean {
  const tag = compound.match(/^[a-z][\w-]*/)?.[0];
  if (tag !== undefined && NUMBER_ELEMENTS.has(tag)) return true;
  for (const [, className] of compound.matchAll(/\.([\w-]+)/g)) {
    if ((className ?? "").split(/[-_]/).some((word) => NUMBER_WORDS.has(word.toLowerCase()))) return true;
  }
  return false;
}

type Declaration = { file: string; selector: string };

function declarations(): Declaration[] {
  const found: Declaration[] = [];
  for (const dir of SCANNED) {
    for (const file of cssFiles(join(repoDir, dir))) {
      const text = readFileSync(file, "utf8");
      for (const [, prelude, body] of text.matchAll(/([^{}]+)\{([^{}]*)\}/g)) {
        if (!(body ?? "").includes("font-variant-numeric")) continue;
        const selectors = (prelude ?? "").replace(/:is\(([^()]*)\)/g, "$1").split(",");
        for (const selector of selectors) {
          found.push({ file: relative(repoDir, file), selector: selector.replace(/\s+/g, " ").trim() });
        }
      }
    }
  }
  return found;
}

const ALLOWED = parseAllowlist();

function offenders(decls: Declaration[]): { where: string; compound: string }[] {
  return decls.flatMap(({ file, selector }) => {
    const compound = lastCompound(selector);
    if (ALLOWED.has(compound) || isNumberCompound(compound)) return [];
    return [{ where: `${file}: ${selector}`, compound }];
  });
}

const FIX =
  "tabular-nums belongs on number elements only (meter values, times, counts, prices, durations, " +
  "ports, dates), never on a page, row, card, label or text container, because Inter's tnum swaps the hyphen. " +
  "Remove the declaration, or give the number child its own selector. Allowlist a genuine number whose name has no number word " +
  "in NUMBER_ALLOWLIST with its reason.";

test("tabular-nums is declared only on number selectors", () => {
  const decls = declarations();
  expect(decls.length).toBeGreaterThan(0);
  const bad = offenders(decls);
  expect(
    bad.map((b) => b.where),
    FIX,
  ).toEqual([]);
});

test("every allowlist entry still matches a declaration", () => {
  const compounds = new Set(declarations().map((d) => lastCompound(d.selector)));
  const stale = [...ALLOWED.keys()].filter((key) => !compounds.has(key));
  expect(stale).toEqual([]);
});
