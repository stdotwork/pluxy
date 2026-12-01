import { afterEach, expect, test } from "bun:test";
import { act } from "preact/test-utils";
import { api, type Command, type CommandOutput, type CommandResult } from "../kit/api";
import { CommandRun } from "../kit/commandRun";
import type { Host, Method, Reply, StreamEnd } from "../kit/host";
import { type Kit, KitContext } from "../kit/ui";
import { all, type FakeNode, mountIn, restoreDom, settle } from "./fakeDom";

const unmounts: (() => Promise<void>)[] = [];
afterEach(async () => {
  for (const unmount of unmounts.splice(0)) await unmount();
  restoreDom();
});

const command: Command = {
  name: "example-count",
  summary: "Counts to a number, one line at a time.",
  usage: "[--slow] [--json] [n]",
  package: "pluxy/example-count",
  package_title: "Example count",
  timeout_seconds: 600,
};

const ESC = "\u001b";

interface Streamed {
  request: unknown;
  on(line: CommandOutput): void;
  end(result: StreamEnd): void;
  signal: AbortSignal;
}

function world(options: { streams: boolean }) {
  const posted: { path: string; body: unknown }[] = [];
  const streams: Streamed[] = [];
  const buffered: ((reply: Reply<CommandResult>) => void)[] = [];
  let unauthorized = 0;
  const host = {
    call: (method: Method, path: string, body?: unknown) => {
      posted.push({ path: `${method} ${path}`, body });
      return new Promise<Reply<unknown>>((resolve) => buffered.push(resolve as never));
    },
    signedIn: () => true,
    prefs: { get: () => null, set: () => {} },
    features: new Set(),
    ...(options.streams
      ? {
          stream: (_path: string, body: unknown, on: (line: unknown) => void, signal: AbortSignal) =>
            new Promise<StreamEnd>((resolve) => {
              streams.push({ request: body, on: on as Streamed["on"], end: resolve, signal });
              signal.addEventListener("abort", () => resolve({ status: 0 }));
            }),
        }
      : {}),
  } as unknown as Host;
  const kit = {
    host,
    api: api(host),
    themes: { resolved: { layout: { tabs: "top" } }, subscribe: () => () => {} },
    unauthorized: () => {
      unauthorized++;
    },
    extensionsChanged: () => {},
  } as unknown as Kit;
  let closed = 0;
  const mount = async () => {
    const m = await mountIn(
      <KitContext.Provider value={kit}>
        <CommandRun
          command={command}
          onClose={() => {
            closed++;
          }}
        />
      </KitContext.Provider>,
    );
    unmounts.push(m.unmount);
    return m;
  };
  return { posted, streams, buffered, mount, unauthorized: () => unauthorized, closed: () => closed };
}

const attribute = (node: FakeNode, name: string) => node.attributes.find((a) => a.name === name)?.value;
const descend = (node: FakeNode): FakeNode[] => [node, ...node.childNodes.flatMap(descend)];
const withRole = (root: FakeNode, role: string) => descend(root).filter((n) => attribute(n, "role") === role);
const lineNodes = (root: FakeNode) =>
  descend(root).filter((n) => attribute(n, "class") === "command-run-line");
const lines = (root: FakeNode) =>
  lineNodes(root).map(
    (n) => `${attribute(n, "data-stream")}:${n.textContent.replace("Error output: ", "").trimEnd()}`,
  );
const state = (root: FakeNode) => withRole(root, "status")[0]?.textContent ?? "";
const buttons = (root: FakeNode) => all(root, "button").map((b) => b.textContent);
const buttonNamed = (root: FakeNode, label: string) => {
  const found = all(root, "button").find((b) => b.textContent === label);
  if (!found) throw new Error(`no button ${label}: ${buttons(root).join(", ")}`);
  return found;
};
const field = (root: FakeNode) => {
  const input = all(root, "input")[0];
  if (!input) throw new Error("no arguments field");
  return input;
};
async function type(root: FakeNode, text: string) {
  const input = field(root);
  input.value = text;
  await act(async () => {
    input.dispatchEvent(new Event("input"));
  });
}
async function press(node: FakeNode) {
  await act(async () => {
    node.dispatchEvent(new Event("click"));
  });
  await settle();
}
async function enter(node: FakeNode) {
  await act(async () => {
    node.dispatchEvent(Object.assign(new Event("keydown"), { key: "Enter", isComposing: false }));
  });
  await settle();
}
async function send(s: Streamed, ...lines: CommandOutput[]) {
  await act(async () => {
    for (const l of lines) s.on(l);
  });
  await settle();
}
async function finish(s: Streamed, end: StreamEnd = { status: 200 }) {
  await act(async () => s.end(end));
  await settle();
}

test("it names the command, the package and what it does, and the field's hint is the usage", async () => {
  const m = await world({ streams: true }).mount();
  expect(m.text()).toContain("example-count");
  expect(m.text()).toContain("Example count · Counts to a number, one line at a time.");
  expect(attribute(field(m.root), "placeholder")).toBe("[--slow] [--json] [n]");
  expect(all(m.root, "label")[0]?.textContent).toBe("Arguments");
  expect(withRole(m.root, "log")).toHaveLength(0);
  expect(buttons(m.root)).toContain("Run");
  expect(buttons(m.root)).not.toContain("Stop");
});

test("Run sends the words as a shell splits them, with no terminal, and streams the reply", async () => {
  const w = world({ streams: true });
  const m = await w.mount();
  await type(m.root, `--slow "two words" 'it''s' \\$`);
  await press(buttonNamed(m.root, "Run"));
  expect(w.streams).toHaveLength(1);
  expect(w.streams[0]?.request).toEqual({
    package: "pluxy/example-count",
    command: "example-count",
    args: ["--slow", "two words", "its", "$"],
    tty: false,
    stream: true,
  });
  expect(state(m.root)).toBe("Running…");
  expect(buttons(m.root)).toContain("Stop");
  expect(w.posted).toEqual([]);
});

test("Enter in the field runs it, and only once while it runs", async () => {
  const w = world({ streams: true });
  const m = await w.mount();
  await type(m.root, "3");
  await enter(field(m.root));
  await enter(field(m.root));
  expect(w.streams).toHaveLength(1);
});

test("output shows as it arrives, errors apart from output, with terminal escapes gone, then the exit in words", async () => {
  const w = world({ streams: true });
  const m = await w.mount();
  await press(buttonNamed(m.root, "Run"));
  const s = w.streams[0];
  if (!s) throw new Error("no run");
  await send(
    s,
    { type: "start", package: "pluxy/example-count", command: "example-count" },
    { type: "out", text: "1\n2" },
  );
  expect(lines(m.root)).toEqual(["out:1", "out:2"]);
  expect(state(m.root)).toBe("Running…");
  await send(s, { type: "out", text: `${ESC}[32m3${ESC}[0m\n` }, { type: "err", text: "careful\n" });
  expect(lines(m.root)).toEqual(["out:1", "out:23", "err:careful"]);
  await send(s, { type: "exit", code: 3 });
  await finish(s);
  expect(state(m.root)).toBe("Ended with exit code 3");
  expect(buttons(m.root)).not.toContain("Stop");
  const log = withRole(m.root, "log")[0];
  expect(log && attribute(log, "aria-label")).toBe("Output");
});

test("an exit with no code is a finish", async () => {
  const w = world({ streams: true });
  const m = await w.mount();
  await press(buttonNamed(m.root, "Run"));
  const s = w.streams[0];
  if (!s) throw new Error("no run");
  await send(s, { type: "out", text: "1\n" }, { type: "exit" });
  await finish(s);
  expect(state(m.root)).toBe("Finished");
});

test("Stop cancels the request and says Stopped, keeping what had arrived", async () => {
  const w = world({ streams: true });
  const m = await w.mount();
  await press(buttonNamed(m.root, "Run"));
  const s = w.streams[0];
  if (!s) throw new Error("no run");
  await send(s, { type: "out", text: "1\n" });
  await press(buttonNamed(m.root, "Stop"));
  expect(s.signal.aborted).toBe(true);
  expect(state(m.root)).toBe("Stopped");
  expect(lines(m.root)).toEqual(["out:1"]);
  expect(buttons(m.root)).not.toContain("Stop");
});

test("closing the dialog while it runs cancels the request", async () => {
  const w = world({ streams: true });
  const m = await w.mount();
  await press(buttonNamed(m.root, "Run"));
  const s = w.streams[0];
  if (!s) throw new Error("no run");
  await m.unmount();
  expect(s.signal.aborted).toBe(true);
});

test("a failure the run reports is shown as its message", async () => {
  const w = world({ streams: true });
  const m = await w.mount();
  await press(buttonNamed(m.root, "Run"));
  const s = w.streams[0];
  if (!s) throw new Error("no run");
  await send(s, {
    type: "error",
    error: { code: "extension_timeout", message: "It ran past its 600 seconds." },
  });
  await finish(s);
  expect(state(m.root)).toBe("It ran past its 600 seconds.");
});

test("a refusal before the run is shown as its message, and a reply that ends early says so", async () => {
  const w = world({ streams: true });
  const m = await w.mount();
  await press(buttonNamed(m.root, "Run"));
  await finish(w.streams[0] as Streamed, {
    status: 404,
    error: { code: "not_found", message: "No package declares this." },
  });
  expect(state(m.root)).toBe("No package declares this.");
  await press(buttonNamed(m.root, "Run"));
  await finish(w.streams[1] as Streamed);
  expect(state(m.root)).toBe("The connection to pluxy ended before the command did.");
});

test("a second run starts from empty output", async () => {
  const w = world({ streams: true });
  const m = await w.mount();
  await press(buttonNamed(m.root, "Run"));
  await send(w.streams[0] as Streamed, { type: "out", text: "old\n" }, { type: "exit" });
  await finish(w.streams[0] as Streamed);
  await press(buttonNamed(m.root, "Run"));
  expect(lines(m.root)).toEqual([]);
  expect(w.streams).toHaveLength(2);
});

test("a 401 hands over to the shell's sign-in instead of showing a message", async () => {
  const w = world({ streams: true });
  const m = await w.mount();
  await press(buttonNamed(m.root, "Run"));
  await finish(w.streams[0] as Streamed, { status: 401 });
  expect(w.unauthorized()).toBe(1);
  expect(state(m.root)).toBe("");
});

test("an unclosed quote says so and runs nothing", async () => {
  const w = world({ streams: true });
  const m = await w.mount();
  await type(m.root, "--name 'Ada");
  await press(buttonNamed(m.root, "Run"));
  expect(w.streams).toHaveLength(0);
  expect(withRole(m.root, "alert")[0]?.textContent).toContain("opening ' with no closing one");
  await type(m.root, "--name Ada");
  expect(withRole(m.root, "alert")).toHaveLength(0);
});

test("a host that cannot stream runs it buffered: no Stop, a waiting line, then the whole output at once", async () => {
  const w = world({ streams: false });
  const m = await w.mount();
  await type(m.root, "5");
  await press(buttonNamed(m.root, "Run"));
  expect(w.posted).toEqual([
    {
      path: "POST /extensions/commands/run",
      body: {
        package: "pluxy/example-count",
        command: "example-count",
        args: ["5"],
        tty: false,
        stream: false,
      },
    },
  ]);
  expect(state(m.root)).toBe("Running… the output shows when it ends. Closing this does not stop it.");
  expect(buttons(m.root)).not.toContain("Stop");
  expect(buttons(m.root)).toContain("Run");
  await act(async () => {
    w.buffered[0]?.({
      status: 200,
      body: {
        package: "pluxy/example-count",
        command: "example-count",
        exit_code: 2,
        out: "1\n2\n",
        err: `${ESC}[31mbad${ESC}[0m\n`,
      },
    });
  });
  await settle();
  expect(lines(m.root)).toEqual(["out:1", "out:2", "err:bad"]);
  expect(state(m.root)).toBe("Ended with exit code 2");
});

test("a buffered run that was cut short says the output is incomplete, and one that failed shows its message", async () => {
  const w = world({ streams: false });
  const m = await w.mount();
  await press(buttonNamed(m.root, "Run"));
  await act(async () => {
    w.buffered[0]?.({
      status: 200,
      body: { package: "p", command: "c", exit_code: 0, out: "x\n", err: "", truncated: true },
    });
  });
  await settle();
  expect(m.text()).toContain("The command printed more than pluxy keeps, so some of its output is missing.");
  expect(state(m.root)).toBe("Finished");
  await press(buttonNamed(m.root, "Run"));
  await act(async () => {
    w.buffered[1]?.({
      status: 200,
      body: {
        package: "p",
        command: "c",
        exit_code: 0,
        out: "",
        err: "",
        failed: { code: "extension_crashed", message: "The program ended without an exit." },
      },
    });
  });
  await settle();
  expect(state(m.root)).toBe("The program ended without an exit.");
  expect(m.text()).not.toContain("some of its output is missing");
});

test("a buffered refusal shows its message", async () => {
  const w = world({ streams: false });
  const m = await w.mount();
  await press(buttonNamed(m.root, "Run"));
  await act(async () => {
    w.buffered[0]?.({ status: 409, error: { code: "conflict", message: "Two packages declare it." } });
  });
  await settle();
  expect(state(m.root)).toBe("Two packages declare it.");
});
