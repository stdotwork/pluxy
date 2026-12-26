import { expect, test } from "bun:test";
import type { ClientKey } from "../kit/api";
import { draftOfKey, endOfDay, limitsOf, limitsReady, NO_LIMITS } from "../kit/pages/keyLimits";
import {
  type Caller,
  callerOfKey,
  callersOf,
  changeOf,
  isOnly,
  keepOut,
  letIn,
  mayUse,
  ruleOf,
} from "../kit/pages/whoMayUse.helpers";

const KEYS: ClientKey[] = [
  { id: "k1", masked: "sk1", label: "Codex", tools: ["codex"] },
  { id: "k2", masked: "sk2", label: "Claude Code", tools: ["claude-code"] },
  { id: "k3", masked: "sk3", label: "sam" },
];
const callers = callersOf(KEYS, [
  { id: "codex", name: "Codex", installed: true },
  { id: "kilo", name: "Kilo Code", installed: false },
]);
const of = (key: string): Caller => {
  const c = callerOfKey(callers, key);
  if (!c) throw new Error(`no caller for ${key}`);
  return c;
};
const [codex, claude, sam] = [of("k1"), of("k2"), of("k3")];

test("a tool is named by its own name, so a rule means it on every computer, and another key by its ID", () => {
  expect(callers.map((c) => [c.name, c.label, c.isTool])).toEqual([
    ["claude-code", "Claude Code", true],
    ["codex", "Codex", true],
    ["k3", "sam", false],
  ]);
});

test("a tool of another computer that a rule names keeps its name here", () => {
  const tools = [{ id: "kilo", name: "Kilo Code", installed: false }];
  expect(callersOf(KEYS, tools).some((c) => c.name === "kilo")).toBe(false);
  expect(callersOf(KEYS, tools, { kind: "only", names: ["kilo"] }).find((c) => c.name === "kilo")).toEqual({
    name: "kilo",
    label: "Kilo Code",
    keys: [],
    isTool: true,
  });
});

test("an account is let in and kept out one tool at a time", () => {
  const every = ruleOf({});
  expect(mayUse(every, codex)).toBe(true);
  const notClaude = keepOut(every, claude);
  expect(notClaude).toEqual({ kind: "not", names: ["claude-code"] });
  expect(letIn(notClaude, claude)).toEqual({ kind: "every" });
  const only = ruleOf({ only_for: ["codex", "k3"] });
  expect(mayUse(only, claude)).toBe(false);
  expect(letIn(only, claude)).toEqual({ kind: "only", names: ["codex", "k3", "claude-code"] });
  expect(keepOut(only, sam)).toEqual({ kind: "only", names: ["codex"] });
  expect(isOnly(only, codex)).toBe(false);
  expect(isOnly(keepOut(only, sam), codex)).toBe(true);
});

test("a rule that names a tool's key means the tool too", () => {
  expect(mayUse({ kind: "only", names: ["k1"] }, codex)).toBe(true);
  expect(mayUse({ kind: "not", names: ["k1"] }, codex)).toBe(false);
});

test("keeping the only allowed tool out never opens the account to the others", () => {
  expect(keepOut({ kind: "only", names: ["codex"] }, codex)).toEqual({ kind: "not", names: ["codex"] });
});

test("a change sends both sides, so one replaces the other", () => {
  expect(changeOf({ kind: "only", names: ["codex"] })).toEqual({ only_for: ["codex"], not_for: null });
  expect(changeOf({ kind: "every" })).toEqual({ only_for: null, not_for: null });
});

test("a key's end is a length from now, the end of a day, or none", () => {
  const now = Date.parse("2027-01-01T10:00:00Z");
  expect(limitsOf({ ...NO_LIMITS, end: "1d" }, now)?.ends_at).toBe("2027-01-02T10:00:00.000Z");
  expect(limitsOf({ ...NO_LIMITS, end: "1w" }, now)?.ends_at).toBe("2027-01-08T10:00:00.000Z");
  expect(limitsOf(NO_LIMITS, now)).toEqual({ ends_at: null, accounts: null });
  const end = endOfDay("2027-01-31");
  expect(end && new Date(end).getTime()).toBe(new Date(2027, 1, 1).getTime());
  expect(limitsOf({ ...NO_LIMITS, end: "date", day: "2020-01-31" }, now)).toBeUndefined();
  expect(limitsReady({ ...NO_LIMITS, end: "date" }, now)).toBe(false);
  expect(limitsReady({ ...NO_LIMITS, accounts: [] }, now)).toBe(false);
});

test("a key's own end stays as it is until another is picked", () => {
  const draft = draftOfKey({ id: "k", masked: "m", ends_at: "2027-01-02T00:00:00Z", accounts: ["a"] });
  expect(limitsOf(draft, 0)).toEqual({ accounts: ["a"] });
});
