import { afterEach, expect, test } from "bun:test";
import { useState } from "preact/hooks";
import { act } from "preact/test-utils";
import { Kept } from "../kit/kept";
import { all, mountIn, restoreDom } from "./fakeDom";

afterEach(restoreDom);

test("what is kept is drawn again only when something it depends on changes, and still updates itself", async () => {
  let drawn = 0;
  let outer: (n: number) => void = () => {};
  let inner: (n: number) => void = () => {};
  const Count = (props: { by: number }) => {
    const [own, setOwn] = useState(0);
    inner = setOwn;
    drawn++;
    return <p>{`${props.by} ${own}`}</p>;
  };
  const Page = () => {
    const [n, setN] = useState(1);
    outer = setN;
    const tens = Math.floor(n / 10);
    return <Kept by={[tens]}>{() => <Count by={tens} />}</Kept>;
  };
  const { root } = await mountIn(<Page />);
  await act(() => outer(2));
  await act(() => outer(3));
  expect(drawn).toBe(1);
  await act(() => inner(7));
  expect([drawn, all(root, "p")[0]?.textContent]).toEqual([2, "0 7"]);
  await act(() => outer(10));
  expect([drawn, all(root, "p")[0]?.textContent]).toEqual([3, "1 7"]);
});
