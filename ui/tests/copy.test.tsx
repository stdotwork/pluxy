import { afterEach, beforeEach, expect, test } from "bun:test";
import { act } from "preact/test-utils";
import { renderToString } from "preact-render-to-string";
import { CopyButton, TraceId } from "../kit/base/copy";
import { ToastStack } from "../kit/base/toast";
import { Toasts } from "../kit/base/toasts";
import { copyText, type Kit, KitContext } from "../kit/ui";
import {
  all,
  type FakeDocument,
  type FakeNode,
  fakeWindow,
  installDocument,
  mountIn,
  restoreDom,
  settle,
} from "./fakeDom";

const stillTimers = { set: () => 0, clear: () => {}, now: () => 0 };

interface Copied {
  commands: string[];
  values: string[];
  areasLeft: () => number;
}

const clipboard = Object.getOwnPropertyDescriptor(globalThis.navigator, "clipboard");
const platform = Object.getOwnPropertyDescriptor(globalThis.navigator, "platform");

beforeEach(() => {
  Object.defineProperty(globalThis.navigator, "platform", { configurable: true, value: "Linux x86_64" });
});

afterEach(() => {
  restoreDom();
  if (clipboard) Object.defineProperty(globalThis.navigator, "clipboard", clipboard);
  else Reflect.deleteProperty(globalThis.navigator, "clipboard");
  if (platform) Object.defineProperty(globalThis.navigator, "platform", platform);
  else Reflect.deleteProperty(globalThis.navigator, "platform");
});

function insecureContext(document: FakeDocument, copies: boolean): Copied {
  Reflect.deleteProperty(globalThis.navigator, "clipboard");
  const copied: Copied = {
    commands: [],
    values: [],
    areasLeft: () => all(document.body, "textarea").length,
  };
  Object.assign(document, {
    execCommand(command: string) {
      copied.commands.push(command);
      const area = all(document.body, "textarea")[0];
      if (area && document.activeElement === area) copied.values.push(area.value);
      return copies;
    },
  });
  return copied;
}

test("copyText uses the clipboard when the page may reach it", async () => {
  const document = installDocument();
  const written: string[] = [];
  const copied = insecureContext(document, true);
  Object.defineProperty(globalThis.navigator, "clipboard", {
    configurable: true,
    value: { writeText: async (text: string) => void written.push(text) },
  });
  expect(await copyText("sk-one")).toBe("copied");
  expect(written).toEqual(["sk-one"]);
  expect(copied.commands).toEqual([]);
});

test("without a secure context, copyText copies through a hidden text area, removes it and gives focus back", async () => {
  const document = installDocument();
  const copied = insecureContext(document, true);
  const button = document.createElement("button");
  document.body.appendChild(button);
  button.focus();
  expect(await copyText("http://10.0.0.5:8317/v1")).toBe("copied");
  expect(copied.commands).toEqual(["copy"]);
  expect(copied.values).toEqual(["http://10.0.0.5:8317/v1"]);
  expect(copied.areasLeft()).toBe(0);
  expect(document.activeElement).toBe(button);
});

test("a copy button off a secure context says Copied when the text area copy works", async () => {
  const toasts = new Toasts(stillTimers);
  const page = await mountIn(
    <KitContext.Provider value={{ toasts } as unknown as Kit}>
      <CopyButton value="trace-1" name="Copy trace ID trace-1" />
      <ToastStack store={toasts} />
    </KitContext.Provider>,
  );
  const copied = insecureContext(page.document, true);
  const [press] = all(page.root, "button");
  await act(async () => {
    press?.dispatchEvent(new Event("click"));
  });
  await settle();
  expect(copied.values).toEqual(["trace-1"]);
  expect(toasts.list).toMatchObject([{ kind: "note", tone: "good", title: "Copied" }]);
  expect(press?.attributes.find((a) => a.name === "data-state")?.value).toBe("copied");
});

test("when no copy works, the toast shows the value selected and says to press Ctrl+C", async () => {
  const toasts = new Toasts(stillTimers);
  const page = await mountIn(
    <KitContext.Provider value={{ toasts } as unknown as Kit}>
      <CopyButton value="sk-pluxy-123" name="Copy key" />
      <ToastStack store={toasts} />
    </KitContext.Provider>,
  );
  const selected: FakeNode[] = [];
  Object.assign(fakeWindow(), {
    getSelection: () => ({ selectAllChildren: (node: FakeNode) => selected.push(node) }),
  });
  const copied = insecureContext(page.document, false);
  const [press] = all(page.root, "button");
  await act(async () => {
    press?.dispatchEvent(new Event("click"));
  });
  await settle();
  expect(copied.commands).toEqual(["copy"]);
  expect(copied.areasLeft()).toBe(0);
  expect(toasts.list).toMatchObject([
    { kind: "note", tone: "warn", title: "Press Ctrl+C to copy", select: "sk-pluxy-123" },
  ]);
  const value = all(page.root, "p").find((p) => p.attributes.some((a) => a.value === "toast-value"));
  expect(value?.textContent).toBe("sk-pluxy-123");
  expect(selected).toEqual([value as FakeNode]);
  expect(press?.attributes.find((a) => a.name === "data-state")?.value).toBe("failed");
});

test("on a Mac the toast names Command-C", async () => {
  Object.defineProperty(globalThis.navigator, "platform", { configurable: true, value: "MacIntel" });
  const toasts = new Toasts(stillTimers);
  const page = await mountIn(
    <KitContext.Provider value={{ toasts } as unknown as Kit}>
      <CopyButton value="v" />
    </KitContext.Provider>,
  );
  insecureContext(page.document, false);
  await act(async () => {
    all(page.root, "button")[0]?.dispatchEvent(new Event("click"));
  });
  expect(toasts.list[0]).toMatchObject({ title: "Press ⌘C to copy" });
});

test("a trace ID's copy button is the 24 px icon button only where it is asked for", () => {
  const row = renderToString(<TraceId id="trace-1" href="#/settings/logging/failed/trace-1" />);
  const pane = renderToString(<TraceId id="trace-1" href="#/settings/logging/failed/trace-1" compact />);
  expect(row).toContain('aria-label="Copy trace ID trace-1"');
  expect(row).not.toContain("data-compact");
  expect(pane).toContain("data-compact");
  expect(pane).toContain('href="#/settings/logging/failed/trace-1"');
});
