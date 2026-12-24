import { afterEach, expect, jest, test } from "bun:test";
import { act } from "preact/test-utils";
import { Info } from "../kit/base/info";
import { HOVER_CLOSE_MS, HOVER_OPEN_MS } from "../kit/base/popover";
import { type FakeNode, infoButtons, mountIn, restoreDom, settle } from "./fakeDom";
import { attribute, withPart } from "./setupWorld";

afterEach(() => {
  restoreDom();
  if (jest.isFakeTimers()) {
    jest.clearAllTimers();
    jest.useRealTimers();
  }
});

const mount = () =>
  mountIn(
    <p>
      Largest log size (MB)
      <Info label="About Largest log size (MB)">Older lines are dropped past this size.</Info>
    </p>,
  );

const fire = async (node: FakeNode, type: string) => {
  await act(async () => {
    node.dispatchEvent(new Event(type));
  });
  await settle();
};

const popovers = (root: FakeNode) => withPart(root, "popover");

test("Info is a labelled button that keeps its text out of the page until it is opened", async () => {
  const m = await mount();
  const [info] = infoButtons(m.root);
  expect(info).toBeDefined();
  const button = info as FakeNode;
  expect(attribute(button, "type")).toBe("button");
  expect(attribute(button, "aria-label")).toBe("About Largest log size (MB)");
  expect(attribute(button, "aria-haspopup")).toBe("dialog");
  expect(attribute(button, "aria-expanded")).toBe("false");
  expect(button.textContent).toBe("");
  expect(popovers(m.root)).toHaveLength(0);
  expect(m.text()).toBe("Largest log size (MB)");
});

test("clicking Info opens its text in a dialog named like the button, and clicking again closes it", async () => {
  const m = await mount();
  const button = infoButtons(m.root)[0] as FakeNode;
  await fire(button, "click");
  expect(attribute(button, "aria-expanded")).toBe("true");
  const dialogs = popovers(m.root);
  expect(dialogs).toHaveLength(1);
  const dialog = dialogs[0] as FakeNode;
  expect(attribute(dialog, "role")).toBe("dialog");
  expect(attribute(dialog, "aria-label")).toBe("About Largest log size (MB)");
  expect(dialog.textContent).toBe("Older lines are dropped past this size.");
  await fire(button, "click");
  expect(attribute(button, "aria-expanded")).toBe("false");
  expect(popovers(m.root)).toHaveLength(0);
});

test("Escape closes an open Info", async () => {
  const m = await mount();
  const button = infoButtons(m.root)[0] as FakeNode;
  await fire(button, "click");
  expect(popovers(m.root)).toHaveLength(1);
  await act(async () => {
    m.document.dispatch("keydown", Object.assign(new Event("keydown"), { key: "Escape" }));
  });
  await settle();
  expect(attribute(button, "aria-expanded")).toBe("false");
  expect(popovers(m.root)).toHaveLength(0);
});

test("pointing at Info opens it after a short wait, and moving away closes it after another", async () => {
  jest.useFakeTimers();
  const m = await mount();
  const button = infoButtons(m.root)[0] as FakeNode;
  await fire(button, "pointerenter");
  expect(popovers(m.root)).toHaveLength(0);
  await act(async () => {
    jest.advanceTimersByTime(HOVER_OPEN_MS);
  });
  await settle();
  expect(attribute(button, "aria-expanded")).toBe("true");
  expect(popovers(m.root)).toHaveLength(1);

  await fire(button, "pointerleave");
  await fire(popovers(m.root)[0] as FakeNode, "pointerenter");
  await act(async () => {
    jest.advanceTimersByTime(HOVER_CLOSE_MS);
  });
  await settle();
  expect(popovers(m.root)).toHaveLength(1);

  await fire(popovers(m.root)[0] as FakeNode, "pointerleave");
  await act(async () => {
    jest.advanceTimersByTime(HOVER_CLOSE_MS - 1);
  });
  await settle();
  expect(popovers(m.root)).toHaveLength(1);
  await act(async () => {
    jest.advanceTimersByTime(1);
  });
  await settle();
  expect(attribute(button, "aria-expanded")).toBe("false");
  expect(popovers(m.root)).toHaveLength(0);
});
