import { expect, test } from "bun:test";
import { runInNewContext } from "node:vm";
import { groupText } from "../perf/groupText";

const first = 'var a=t("one",{"some.key":"A \\"quoted\\" value"});';
const second = 'var b=t("two",{rows:{one:"One row",other:"{n} rows"}});';

test("grouping dictionaries keeps values, call order and computed text", () => {
  const source = [
    "const calls=[];function t(name,text){calls.push([name,text]);return text}",
    first,
    'var computed=t("computed",{text:a["some.key"]});',
    second,
  ].join("");
  const result = groupText(source);
  expect(result).not.toBe(source);
  expect(runInNewContext(`${result}calls`)).toEqual([
    ["one", { "some.key": 'A "quoted" value' }],
    ["computed", { text: 'A "quoted" value' }],
    ["two", { rows: { one: "One row", other: "{n} rows" } }],
  ]);
});

test("leave ambiguous matches and existing bindings alone", () => {
  for (const extra of [
    `function make(){${second}return b}`,
    `const example=\`${second}\`;`,
    `/*${second}*/`,
    `const __texts=[];${second}`,
  ]) {
    expect(groupText(first + extra)).toBe(first + extra);
  }
});
