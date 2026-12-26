import { afterEach, expect, test } from "bun:test";
import { render } from "preact";
import { act } from "preact/test-utils";
import type { Host, Reply } from "../../ui/kit/host";
import { ThemeState, type ThemeWindow } from "../../ui/kit/theme/state";
import defaultTheme from "../../ui/themes/default.json";
import { useReportAppearance } from "../src/appearance";
import { installWindow, settle } from "./pageHarness";

function stubStyleSheets() {
  const g = globalThis as { CSSStyleSheet?: unknown };
  const had = g.CSSStyleSheet;
  g.CSSStyleSheet = class {
    replaceSync() {}
  };
  return () => {
    if (had === undefined) delete g.CSSStyleSheet;
    else g.CSSStyleSheet = had;
  };
}

function makeThemes(appearance: "light" | "dark" | "system", systemDark = false) {
  const kept = new Map<string, string>([["choices", JSON.stringify({ appearance })]]);
  const host: Host = {
    call: async <T,>() => ({ status: 404 }) as Reply<T>,
    signedIn: () => true,
    signIn: async () => undefined,
    signOut: () => {},
    prefs: {
      get: (name) => kept.get(name) ?? null,
      set: (name, value) => {
        if (value === null) kept.delete(name);
        else kept.set(name, value);
      },
    },
    features: new Set(),
  };
  const doc = Object.assign(new EventTarget(), {
    visibilityState: "visible",
    documentElement: { dataset: {}, classList: { toggle() {} }, style: {} },
    adoptedStyleSheets: [],
  });
  let onDarkChange: ((e: { matches: boolean }) => void) | undefined;
  const win: ThemeWindow = {
    matchMedia: (query: string) =>
      ({
        matches: query.includes("prefers-color-scheme: dark") ? systemDark : false,
        addEventListener: (_event: string, listener: (e: { matches: boolean }) => void) => {
          if (query.includes("prefers-color-scheme: dark")) onDarkChange = listener;
        },
        removeEventListener: () => {},
      }) as unknown as MediaQueryList,
    addEventListener: () => {},
    removeEventListener: () => {},
  };
  const themes = new ThemeState(host, doc as unknown as Document, [defaultTheme], win);
  return {
    themes,
    setSystemDark(matches: boolean) {
      onDarkChange?.({ matches });
    },
  };
}

let restoreSheets: (() => void) | undefined;
let root: HTMLElement | undefined;

afterEach(async () => {
  if (root) {
    await act(async () => {
      render(null, root as unknown as Element);
    });
    root = undefined;
  }
  restoreSheets?.();
  restoreSheets = undefined;
});

const page: [number, number, number] = [1, 2, 3];
const colour = () => page;
let renders = 0;

function Probe(props: { themes: ThemeState }) {
  renders++;
  useReportAppearance(props.themes, colour);
  return null;
}

test("reports the shown appearance, and whether it follows the system, at start and on each change", async () => {
  restoreSheets = stubStyleSheets();
  const calls: { cmd: string; args?: Record<string, unknown> }[] = [];
  const doc = installWindow(async (cmd, args) => {
    calls.push({ cmd, args });
  });
  const { themes, setSystemDark } = makeThemes("dark");
  root = doc.createElement("div") as unknown as HTMLElement;
  doc.body.appendChild(root as unknown as Parameters<typeof doc.body.appendChild>[0]);

  await act(async () => {
    render(<Probe themes={themes} />, root as unknown as Element);
  });
  await settle();
  const sent = () => calls.map((c) => c.args);
  expect(calls.map((c) => c.cmd)).toEqual(["appearance_set"]);
  expect(sent()).toEqual([{ dark: true, followsSystem: false, page }]);

  await act(async () => {
    themes.set({ appearance: "light" });
  });
  await settle();
  expect(sent()).toEqual([
    { dark: true, followsSystem: false, page },
    { dark: false, followsSystem: false, page },
  ]);

  await act(async () => {
    themes.set({ appearance: "system" });
  });
  await settle();
  expect(sent()).toEqual([
    { dark: true, followsSystem: false, page },
    { dark: false, followsSystem: false, page },
    { dark: false, followsSystem: true, page },
  ]);

  await act(async () => {
    setSystemDark(true);
  });
  await settle();
  expect(sent()).toEqual([
    { dark: true, followsSystem: false, page },
    { dark: false, followsSystem: false, page },
    { dark: false, followsSystem: true, page },
    { dark: true, followsSystem: true, page },
  ]);

  const before = renders;
  await act(async () => {
    themes.set({ appearance: "system" });
  });
  await settle();
  expect(calls).toHaveLength(4);
  expect(renders).toBe(before);
});
