import { expect, test } from "bun:test";
import { packageTitle, requestSource } from "../kit/parts";

const keys = [{ id: "k1", label: "Laptop", masked: "sk-****abcd" }];

test("a request a package made names the package by its title, not a key", () => {
  const packages = [{ id: "pluxy/cache-keeper", title: "Keep the prompt cache warm" }];
  expect(requestSource({ event: { package: "pluxy/cache-keeper" }, keys, packages })).toEqual({
    kind: "package",
    id: "pluxy/cache-keeper",
    name: "Keep the prompt cache warm",
  });
});

test("a package that is not installed any more is named from its ID", () => {
  expect(packageTitle("pluxy/quota-alerts", [])).toBe("Quota alerts");
  expect(packageTitle("acme/x", [{ id: "acme/x", title: "  " }])).toBe("X");
});

test("a client's request still names its key", () => {
  expect(requestSource({ event: { key_id: "k1" }, keys })).toEqual({ kind: "key", name: "Laptop" });
  expect(requestSource({ event: {} })).toBeUndefined();
});
