import { type ComponentChildren, render } from "preact";
import { act } from "preact/test-utils";
import { type Kit, KitContext } from "../../ui/kit/ui";
import { all, type FakeNode, installDocument, settle } from "./fakeDom";

export type Handler = unknown | ((args: Record<string, unknown> | undefined) => unknown);
export type Handlers = Record<string, Handler>;

export const never = () => new Promise<never>(() => {});

export async function mount(
  tree: ComponentChildren,
  handlers: Handlers = {},
  mode: "default" | "connection" = "default",
) {
  const connection = mode === "connection";
  const document = installDocument();
  Object.defineProperty(globalThis, "location", { configurable: true, value: { hash: "" } });
  const calls: { cmd: string; args: Record<string, unknown> | undefined }[] = [];
  const callbacks = new Map<number, (e: unknown) => void>();
  const listeners: { event: string; cb: (e: unknown) => void }[] = [];
  let next = 0;
  Object.assign((globalThis as unknown as { window: object }).window, {
    ...(!connection && { __TAURI_EVENT_PLUGIN_INTERNALS__: { unregisterListener: () => {} } }),
    __TAURI_INTERNALS__: {
      invoke: (cmd: string, args?: Record<string, unknown>) => {
        if (!connection && cmd === "plugin:event|listen") {
          const cb = callbacks.get(args?.handler as number);
          if (cb) listeners.push({ event: args?.event as string, cb });
          return Promise.resolve(listeners.length);
        }
        if (!connection && cmd.startsWith("plugin:event|")) return Promise.resolve();
        calls.push({ cmd, args });
        if (!(cmd in handlers)) return Promise.reject(`not answered by this test: ${cmd}`);
        const h = handlers[cmd];
        return Promise.resolve().then(() => (typeof h === "function" ? h(args) : h));
      },
      transformCallback: (cb: (e: unknown) => void) => {
        if (connection) return 1;
        callbacks.set(++next, cb);
        return next;
      },
    },
  });
  const root = document.createElement("main");
  document.body.appendChild(root);
  const kit = {
    host: { features: new Set<string>(), signOut: () => {} },
    ...(!connection && {
      themes: { subscribe: () => () => {}, resolved: { layout: { list: "table" } } },
    }),
    unauthorized: () => {},
  } as unknown as Kit;
  const show = async (next: ComponentChildren) => {
    await act(async () => {
      render(<KitContext.Provider value={kit}>{next}</KitContext.Provider>, root as unknown as Element);
    });
    await settle();
  };
  await show(tree);
  const attr = (n: FakeNode, name: string) => n.attributes.find((a) => a.name === name)?.value;
  const fire = async (node: FakeNode, type: string) => {
    await act(async () => {
      node.dispatchEvent(new Event(type, { cancelable: true }));
    });
    await settle();
  };
  const buttons = () => [
    ...all(root, "button").filter((b) => attr(b, "data-part") !== "info"),
    ...all(root, "a").filter((a) =>
      (attr(a, "class") ?? "").split(" ").some((c) => c === "btn" || c === "b-button"),
    ),
  ];
  const button = (label: string) => {
    const candidates = buttons();
    const b =
      candidates.find((b) => b.textContent === label) ??
      (connection && candidates.find((b) => b.textContent.startsWith(label)));
    if (!b) throw new Error(`no button ${label}: ${candidates.map((b) => b.textContent).join(" | ")}`);
    return b;
  };
  return {
    root,
    calls,
    attr,
    show,
    fire,
    text: () => root.textContent,
    labels: () => buttons().map((b) => b.textContent),
    has: (label: string) => buttons().some((b) => b.textContent === label),
    button,
    click: (label: string) => fire(button(label), "click"),
    input: async (label: string, value: string) => {
      const name = all(root, "label").find((l) => l.textContent === label);
      const input = name?.parentNode && all(name.parentNode, "input")[0];
      if (!input) throw new Error(`no field ${label}`);
      input.value = value;
      await fire(input, "input");
    },
    commands: (cmd: string) => calls.filter((c) => c.cmd === cmd).map((c) => c.args),
    radios: () => all(root, "input").filter((i) => attr(i, "type") === "radio"),
    field: (part: string) => all(root, "input").find((i) => attr(i, "data-part") === part),
    emit: async (event: string, payload: unknown) => {
      await act(async () => {
        for (const l of listeners.filter((l) => l.event === event)) l.cb({ event, id: 1, payload });
      });
      await settle();
    },
  };
}
