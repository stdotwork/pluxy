import { useLayoutEffect } from "preact/hooks";

export function useRootMark(mark: "phone" | "selecting" | "extensionPage", on: boolean) {
  useLayoutEffect(() => {
    if (!on) return;
    const { dataset } = document.documentElement;
    dataset[mark] = "";
    return () => {
      delete dataset[mark];
    };
  }, [mark, on]);
}
