import { afterEach, expect, test } from "bun:test";
import { type FilterChoice, FilterMenu, rowsFor } from "../kit/pages/activityChips";
import { all, type FakeNode, mountIn, restoreDom } from "./fakeDom";

afterEach(restoreDom);

const choices: FilterChoice<"account" | "model">[] = [
  {
    filter: "account",
    kind: "Account",
    icon: "user",
    options: [
      { value: "studio-max", label: "studio-max" },
      { value: "spare", label: "Spare" },
    ],
    value: "spare",
  },
  {
    filter: "model",
    kind: "Model",
    icon: "cpu",
    options: [
      { value: "claude-sonnet", label: "claude-sonnet" },
      { value: "gpt-5", label: "gpt-5" },
    ],
    value: "",
  },
];

test("the first step lists each kind of filter with the value it has now", () => {
  const rows = rowsFor(choices, undefined, "");
  expect(rows.map((r) => [r.label, r.hint, r.value])).toEqual([
    ["Account", "Spare", undefined],
    ["Model", undefined, undefined],
  ]);
});

test("typing at the first step finds values of every kind, named by their kind", () => {
  const rows = rowsFor(choices, undefined, "SON");
  expect(rows.map((r) => [r.label, r.hint, r.filter, r.value])).toEqual([
    ["claude-sonnet", "Model", "model", "claude-sonnet"],
  ]);
});

test("a kind's step lists its values, narrows by what is typed, and marks the one in use", () => {
  expect(rowsFor(choices, "account", "").map((r) => [r.label, r.selected])).toEqual([
    ["studio-max", false],
    ["Spare", true],
  ]);
  expect(rowsFor(choices, "account", "stu").map((r) => r.label)).toEqual(["studio-max"]);
  expect(rowsFor(choices, "account", "nothing")).toEqual([]);
});

test("the Filter button opens a searchable list of the kinds and hears a click outside as soon as it shows", async () => {
  const { document, root } = await mountIn(<FilterMenu choices={choices} onPick={() => {}} />);
  const filter = all(root, "button").find((b) => b.textContent === "Filter") as FakeNode;
  filter.dispatchEvent(new Event("click"));
  for (let i = 0; i < 10; i++) await Promise.resolve();
  const withRole = (role: string) =>
    all(root, role === "combobox" ? "input" : "div").filter((n) =>
      n.attributes.some((a) => a.name === "role" && a.value === role),
    );
  expect(withRole("dialog")).toHaveLength(1);
  expect(withRole("combobox")).toHaveLength(1);
  expect(withRole("option").map((o) => o.textContent)).toEqual(["AccountSpare", "Model"]);
  expect(document.count("pointerdown")).toBe(1);
});
