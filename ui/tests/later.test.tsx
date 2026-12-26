import { afterEach, expect, test } from "bun:test";
import { useLayoutEffect, useRef } from "preact/hooks";
import { later, loadQuietly, shownLater, waitForStyles } from "../kit/later";
import { corePages, loadCorePages } from "../kit/pages/core";
import { all, mountIn, restoreDom } from "./fakeDom";

afterEach(() => {
  restoreDom();
  waitForStyles(Promise.resolve());
});

const Hello = (props: { name: string }) => <p>Hello {props.name}</p>;
const settle = () => new Promise((done) => setTimeout(done, 5));

test("a page appears once its code and its styles are there, and at once the next time", async () => {
  let styled = () => {};
  waitForStyles(new Promise<void>((done) => (styled = done)));
  let asks = 0;
  const from = later(async () => {
    asks++;
    return { Hello };
  });
  const page = () => shownLater(from, (m) => m.Hello, { name: "Ada" });
  const { root } = await mountIn(page());
  await settle();
  expect(root.textContent).toContain("Opening the page");
  styled();
  await settle();
  expect(root.textContent).toBe("Hello Ada");
  const again = await mountIn(page());
  expect(again.root.textContent).toBe("Hello Ada");
  expect(asks).toBe(1);
});

test("a page whose code is gone says so and offers a refresh, and asks again when opened again", async () => {
  let asks = 0;
  const from = later<{ Hello: typeof Hello }>(async () => {
    if (++asks === 1) throw new Error("404");
    return { Hello };
  });
  const page = () => shownLater(from, (m) => m.Hello, { name: "Ada" });
  const { root } = await mountIn(page());
  await settle();
  expect(root.textContent).toContain("This page could not be opened");
  expect(all(root, "button").map((b) => b.textContent)).toContain("Refresh pluxy");
  const again = await mountIn(page());
  await settle();
  expect(again.root.textContent).toBe("Hello Ada");
});

test("loading quietly goes on after a part that fails", async () => {
  const loaded: string[] = [];
  const part = (name: string, fails = false) => ({
    load: async () => {
      if (fails) throw new Error(name);
      loaded.push(name);
    },
  });
  await loadQuietly([part("a"), part("b", true), part("c")]);
  expect(loaded).toEqual(["a", "c"]);
});

test("every page of core's own names a component its code has", async () => {
  await loadCorePages();
  for (const page of corePages()) {
    const { from, pick } = page.render().props as {
      from?: { load(): Promise<unknown> };
      pick?: (module: unknown) => unknown;
    };
    if (from && pick) expect([page.id, typeof pick(await from.load())]).toEqual([page.id, "function"]);
  }
});

test("a page that takes the focus as it appears gives it back to a dialog opened meanwhile", async () => {
  const Asks = () => {
    const field = useRef<HTMLInputElement>(null);
    useLayoutEffect(() => field.current?.focus(), []);
    return <input ref={field} name="page" />;
  };
  let arrive = () => {};
  const from = later(() => new Promise<{ Asks: typeof Asks }>((done) => (arrive = () => done({ Asks }))));
  const { root } = await mountIn(
    <>
      <input name="search" />
      {shownLater(from, (m) => m.Asks, {})}
    </>,
  );
  const search = all(root, "input")[0] as unknown as HTMLInputElement;
  search.closest = () => search;
  search.focus();
  arrive();
  await settle();
  expect(all(root, "input")).toHaveLength(2);
  expect(document.activeElement === search).toBe(true);
});
