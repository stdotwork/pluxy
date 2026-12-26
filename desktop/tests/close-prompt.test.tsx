import { expect, test } from "bun:test";
import { render } from "preact";
import { act } from "preact/test-utils";
import { ClosePrompt } from "../src/window";
import { all, FakeDocument, type FakeNode, settle as settlePage } from "./pageHarness";

const settle = () => settlePage(4);

async function mount(mode: "managed" | "local" | "remote" = "managed", background = false) {
  const calls: { cmd: string; args: unknown }[] = [];
  const document = new FakeDocument();
  const win: { __TAURI_INTERNALS__: unknown; __pluxyClosePrompt?: (kind?: "no-tray") => boolean } = {
    __TAURI_INTERNALS__: {
      invoke: (cmd: string, args?: unknown) => {
        calls.push({ cmd, args });
        return Promise.resolve(
          cmd === "connection_get"
            ? {
                mode,
                signed_in: true,
                remembered: false,
                core: { state: "running", background },
              }
            : null,
        );
      },
      transformCallback: () => 1,
    },
  };
  Object.defineProperty(globalThis, "document", { configurable: true, value: document });
  Object.defineProperty(globalThis, "window", { configurable: true, value: win });
  const root = document.createElement("main");
  document.body.appendChild(root);
  await act(async () => {
    render(<ClosePrompt />, root as unknown as Element);
  });
  await settle();
  const dialog = () => {
    const d = all(root, "dialog")[0];
    if (!d) throw new Error("no close prompt");
    return d;
  };
  const buttons = () => all(dialog(), "button");
  const button = (label: string) => {
    const b = buttons().find((b) => b.textContent === label);
    if (!b) throw new Error(`no button ${label}: ${buttons().map((b) => b.textContent)}`);
    return b;
  };
  const fire = async (node: FakeNode, type: string) => {
    await act(async () => {
      node.dispatchEvent(new Event(type, { cancelable: true }));
    });
    await settle();
  };
  return {
    calls,
    dialog,
    ask: async (kind?: "no-tray") => {
      let answer: boolean | undefined;
      await act(async () => {
        answer = kind ? win.__pluxyClosePrompt?.(kind) : win.__pluxyClosePrompt?.();
      });
      await settle();
      return answer;
    },
    title: () => all(dialog(), "h2")[0]?.textContent,
    text: () => dialog().textContent,
    labels: () => buttons().map((b) => b.textContent),
    variant: (label: string) => button(label).getAttribute("data-variant"),
    switchLabel: () => all(dialog(), "label")[0]?.textContent,
    toggle: async () => {
      const input = all(dialog(), "input")[0];
      if (!input) throw new Error("no switch");
      input.checked = !input.checked;
      await fire(input, "change");
    },
    click: (label: string) => fire(button(label), "click"),
    escape: () => fire(dialog(), "cancel"),
  };
}

test("with no tray, the prompt asks to close and stop pluxy, and only that sends anything", async () => {
  const p = await mount();
  expect(await p.ask("no-tray")).toBe(true);
  expect(p.dialog().open).toBe(true);
  expect(p.title()).toBe("Close and stop pluxy?");
  expect(p.text()).toContain(
    "This desktop has no tray, so closing the window stops pluxy, and your coding tools stop getting answers.",
  );
  expect(p.switchLabel()).toBe("Don't ask again");
  expect(p.labels()).toEqual(["Keep open", "Close and stop pluxy"]);
  expect(p.variant("Keep open")).toBe("primary");
  expect(p.variant("Close and stop pluxy")).toBe("danger");

  await p.click("Keep open");
  expect(p.dialog().open).toBe(false);
  await p.ask("no-tray");
  await p.escape();
  expect(p.dialog().open).toBe(false);
  expect(p.calls.filter((c) => c.cmd === "window_close")).toEqual([]);

  await p.ask("no-tray");
  await p.toggle();
  await p.click("Close and stop pluxy");
  expect(p.calls.filter((c) => c.cmd === "window_close")).toEqual([
    { cmd: "window_close", args: { action: "exit", remember: true, kind: "no-tray" } },
  ]);
  expect(p.dialog().open).toBe(false);
});

test("the Ask prompt keeps pluxy in the tray or quits, and sends its own kind after a no-tray prompt", async () => {
  const p = await mount();
  await p.ask("no-tray");
  await p.click("Keep open");
  expect(await p.ask()).toBe(true);
  expect(p.title()).toBe("Keep pluxy in the tray?");
  expect(p.text()).toContain("Keep in the tray keeps your coding tools working. Quit stops pluxy.");
  expect(p.switchLabel()).toBe("Remember this choice");
  expect(p.labels()).toEqual(["Keep in the tray", "Quit (stops pluxy)", "Cancel"]);
  expect(p.variant("Keep in the tray")).toBe("primary");
  expect(p.variant("Quit (stops pluxy)")).toBe("danger");
  await p.toggle();
  await p.click("Keep in the tray");
  await p.ask();
  await p.click("Quit (stops pluxy)");
  await p.ask();
  await p.click("Cancel");
  await p.ask();
  await p.escape();
  expect(p.calls.filter((c) => c.cmd === "window_close").map((c) => c.args)).toEqual([
    { action: "minimize-to-tray", remember: true, kind: "ask" },
    { action: "exit", remember: false, kind: "ask" },
  ]);
});

test("when the app only connects to a pluxy, Quit does not say it stops pluxy", async () => {
  for (const mode of ["local", "remote"] as const) {
    const p = await mount(mode);
    await p.ask();
    expect(p.text()).toContain("pluxy keeps running either way.");
    expect(p.text()).not.toContain("Quit stops pluxy");
    expect(p.labels()).toEqual(["Keep in the tray", "Quit", "Cancel"]);
    expect(p.variant("Quit")).toBe("danger");
    await p.click("Quit");
    expect(p.calls.filter((c) => c.cmd === "window_close").map((c) => c.args)).toEqual([
      { action: "exit", remember: false, kind: "ask" },
    ]);
  }
});

test("when the app's pluxy runs in the background, Quit does not say it stops pluxy", async () => {
  const p = await mount("managed", true);
  await p.ask();
  expect(p.text()).toContain("pluxy keeps running either way.");
  expect(p.text()).not.toContain("Quit stops pluxy");
  expect(p.labels()).toEqual(["Keep in the tray", "Quit", "Cancel"]);
});
