import { afterEach, expect, test } from "bun:test";
import { useState } from "preact/hooks";
import { act } from "preact/test-utils";
import { placeList, Select } from "../kit/base";
import { all, type FakeNode, mountIn, restoreDom, settle } from "./fakeDom";

afterEach(restoreDom);

const view = { width: 1000, height: 800 };

test("the list opens below its trigger, at least as wide, when it fits", () => {
  const at = placeList({ top: 100, bottom: 128, left: 40, width: 160 }, { width: 120, height: 200 }, view);
  expect(at).toEqual({ top: 132, left: 40, minWidth: 160, maxHeight: 800 - 8 - 132, side: "below" });
});

test("the list opens above when there is more room there, and never runs off the window", () => {
  const above = placeList({ top: 700, bottom: 728, left: 40, width: 160 }, { width: 200, height: 300 }, view);
  expect(above.side).toBe("above");
  expect(above.top).toBe(700 - 4 - 300);
  const tight = placeList({ top: 100, bottom: 128, left: 950, width: 40 }, { width: 200, height: 100 }, view);
  expect(tight.left).toBe(1000 - 8 - 200);
});

const attr = (node: FakeNode, name: string) => node.attributes.find((a) => a.name === name)?.value;

async function press(node: FakeNode, key: string) {
  const event = new Event("keydown");
  Object.defineProperty(event, "key", { value: key });
  await act(async () => {
    node.dispatchEvent(event);
  });
  await settle();
}

async function click(node: FakeNode) {
  await act(async () => {
    node.dispatchEvent(new Event("click"));
  });
  await settle();
}

function Harness(props: { changes: string[]; disabled?: boolean }) {
  const [value, setValue] = useState<"order" | "name" | "gone" | "needs">("order");
  return (
    <Select
      label="Sort"
      prefix="Sort"
      value={value}
      disabled={props.disabled}
      onChange={(v) => {
        props.changes.push(v);
        setValue(v);
      }}
      options={[
        { value: "order", label: "Order pluxy uses" },
        { value: "name", label: "Name" },
        { value: "gone", label: "Gone", disabled: true },
        { value: "needs", label: "Needs you first" },
      ]}
    />
  );
}

async function mount(disabled?: boolean) {
  const changes: string[] = [];
  const page = await mountIn(<Harness changes={changes} disabled={disabled} />);
  const combo = all(page.root, "button").find((b) => attr(b, "role") === "combobox");
  if (!combo) throw new Error("no combobox");
  const options = () => all(page.root, "div").filter((d) => attr(d, "role") === "option");
  const active = () => {
    const id = attr(combo, "aria-activedescendant");
    return options().find((o) => attr(o, "id") === id)?.textContent;
  };
  return { page, combo, options, active, changes };
}

test("a select is a named combobox that shows its value and opens a listbox with the choice checked", async () => {
  const { combo, options, page } = await mount();
  expect(attr(combo, "aria-label")).toBe("Sort");
  expect(attr(combo, "aria-haspopup")).toBe("listbox");
  expect(attr(combo, "aria-expanded")).toBe("false");
  expect(combo.textContent).toContain("Order pluxy uses");
  expect(options()).toHaveLength(0);
  await click(combo);
  expect(attr(combo, "aria-expanded")).toBe("true");
  const list = all(page.root, "div").find((d) => attr(d, "role") === "listbox");
  expect(list && attr(list, "id")).toBe(attr(combo, "aria-controls"));
  expect(options().map((o) => attr(o, "aria-selected"))).toEqual(["true", "false", "false", "false"]);
  expect(attr(options()[2] as FakeNode, "aria-disabled")).toBe("true");
});

test("arrows move past a disabled choice, Enter picks, and Escape closes without picking", async () => {
  const { combo, active, changes } = await mount();
  await press(combo, "ArrowDown");
  expect(attr(combo, "aria-expanded")).toBe("true");
  expect(active()).toBe("Order pluxy uses");
  await press(combo, "ArrowDown");
  expect(active()).toBe("Name");
  await press(combo, "ArrowDown");
  expect(active()).toBe("Needs you first");
  await press(combo, "ArrowUp");
  expect(active()).toBe("Name");
  await press(combo, "Escape");
  expect(attr(combo, "aria-expanded")).toBe("false");
  expect(changes).toEqual([]);
  await press(combo, "End");
  expect(active()).toBe("Needs you first");
  await press(combo, "Enter");
  expect(attr(combo, "aria-expanded")).toBe("false");
  expect(changes).toEqual(["needs"]);
  expect(combo.textContent).toContain("Needs you first");
});

test("typing a letter moves to the choice that starts with it; picking the same choice changes nothing", async () => {
  const { combo, active, changes, options } = await mount();
  await press(combo, "n");
  expect(attr(combo, "aria-expanded")).toBe("true");
  expect(active()).toBe("Name");
  await press(combo, "Home");
  expect(active()).toBe("Order pluxy uses");
  const first = options()[0];
  if (!first) throw new Error("no option");
  await click(first);
  expect(attr(combo, "aria-expanded")).toBe("false");
  expect(changes).toEqual([]);
});

test("a disabled select does not open", async () => {
  const { combo } = await mount(true);
  await click(combo);
  await press(combo, "ArrowDown");
  expect(attr(combo, "aria-expanded")).toBe("false");
});
