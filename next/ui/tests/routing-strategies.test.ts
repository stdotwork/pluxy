import { expect, test } from "bun:test";
import { strategies, withPackageStrategies } from "../kit/pages/routing.rules";

const listed = {
  strategies: [
    { id: "soonest-reset", title: "Soonest reset first", summary: "x", built_in: true },
    { id: "acme/pace/weekly", title: "Weekly pacing", summary: "Paces each week.", package: "acme/pace" },
  ],
  selected: "soonest-reset",
  in_use: "soonest-reset",
};

test("a package's strategy is offered after the built-in ones, saying which package adds it", () => {
  const options = withPackageStrategies(strategies(), listed, "soonest-reset");
  expect(options.map((o) => o.value)).toEqual([...strategies().map((o) => o.value), "acme/pace/weekly"]);
  const weekly = options.at(-1);
  expect(weekly?.label).toBe("Weekly pacing");
  expect(weekly?.about).toContain("Paces each week.");
  expect(weekly?.about).toContain("acme/pace");
});

test("a selected strategy whose package is gone stays selectable and says what routes meanwhile", () => {
  const options = withPackageStrategies(
    strategies(),
    { ...listed, strategies: [], in_use: "soonest-reset" },
    "acme/gone/x",
  );
  const gone = options.find((o) => o.value === "acme/gone/x");
  expect(gone?.about).toContain("not installed");
  expect(gone?.about).toContain("soonest-reset");
});

test("before the list loads, only the built-in strategies show", () => {
  expect(withPackageStrategies(strategies(), undefined, "fill-first")).toEqual(strategies());
});
