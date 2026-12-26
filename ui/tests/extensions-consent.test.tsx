import { expect, test } from "bun:test";
import { act } from "preact/test-utils";
import type { Gate, Installed, Package } from "../kit/api";
import {
  type Attempt,
  type Consent,
  ConsentDialog,
  type Mode,
  useInstaller,
} from "../kit/extensions/consent";
import {
  attribute,
  buttonNamed,
  dialogText,
  gate,
  hasButton,
  lifecycle,
  pkg,
  press,
  SHA,
  withPart,
  world,
} from "./extensionsWorld";
import { all, type FakeNode, settle } from "./fakeDom";

lifecycle();

const made = pkg("jo/low-quota-ping");

function Harness(props: { attempt: Attempt; done: (p: Package, mode: Mode) => void }) {
  const installer = useInstaller(props.done);
  return (
    <div>
      <button type="button" onClick={() => installer.start(props.attempt)}>
        Start
      </button>
      <button type="button" onClick={installer.clear}>
        Clear
      </button>
      <span data-part="busy">{String(installer.busy)}</span>
      <span data-part="busy-mode">{installer.busyMode ?? "none"}</span>
      <span data-part="problem">{installer.error ?? ""}</span>
      {installer.dialog}
    </div>
  );
}

const read = (root: FakeNode, part: string) => withPart(root, part)[0]?.textContent;

function attempt(replies: (Installed | Promise<Installed>)[], mode: Mode = "install") {
  const consents: (Consent | undefined)[] = [];
  const attempt: Attempt = {
    mode,
    name: "Low quota ping",
    run: async (consent) => {
      consents.push(consent);
      const next = replies[Math.min(consents.length - 1, replies.length - 1)];
      if (!next) throw new Error("no reply");
      return next;
    },
  };
  return { attempt, consents };
}

const gateReply = (g: Gate): Installed => ({ kind: "gate", gate: g });
const failed = (status: number, message: string): Installed => ({
  kind: "failed",
  reply: { status, error: { code: "x", message } },
});

async function start(replies: (Installed | Promise<Installed>)[], mode: Mode = "install") {
  const w = world();
  const done: [Package, Mode][] = [];
  const a = attempt(replies, mode);
  const m = await w.mount(<Harness attempt={a.attempt} done={(p, md) => done.push([p, md])} />);
  await press(buttonNamed(m.root, "Start"));
  return { w, m, done, consents: a.consents };
}

test("an install that needs no consent finishes at once: done is told, the kit is told, no question", async () => {
  const { w, m, done, consents } = await start([{ kind: "done", package: made }], "try");
  expect(consents).toEqual([undefined]);
  expect(done).toEqual([[made, "try"]]);
  expect(w.changed()).toBe(1);
  expect(dialogText(m.root)).toBe("");
  expect(read(m.root, "busy")).toBe("false");
});

test("a notice core gives with the install is shown as a warning, after done is told", async () => {
  const notice =
    "jo/low-quota-ping adds the model auto, which acme/router also adds: requests for auto go to acme/router.";
  const { w, done } = await start([{ kind: "done", package: made, notice }]);
  expect(done).toEqual([[made, "install"]]);
  expect(w.toasts.list).toHaveLength(1);
  expect(w.toasts.list[0]).toMatchObject({ kind: "note", tone: "warn", title: notice });
});

test("an install with no notice shows no warning", async () => {
  const { w } = await start([{ kind: "done", package: made }]);
  expect(w.toasts.list).toHaveLength(0);
});

test("while the first attempt runs, it is busy with that mode", async () => {
  let release: (i: Installed) => void = () => {};
  const held = new Promise<Installed>((resolve) => {
    release = resolve;
  });
  const { m, done } = await start([held], "update");
  expect(read(m.root, "busy")).toBe("true");
  expect(read(m.root, "busy-mode")).toBe("update");
  release({ kind: "done", package: made });
  await settle();
  expect(read(m.root, "busy")).toBe("false");
  expect(read(m.root, "busy-mode")).toBe("none");
  expect(done).toHaveLength(1);
});

test("a gate opens the question and nothing is retried until the person confirms", async () => {
  const g = gate("jo/low-quota-ping", { version: "2.0.1" });
  const { m, done, consents } = await start([gateReply(g), { kind: "done", package: made }]);
  expect(dialogText(m.root)).toContain("Install Low quota ping?");
  expect(dialogText(m.root)).toContain(SHA);
  expect(consents).toEqual([undefined]);
  expect(done).toEqual([]);
  expect(read(m.root, "busy")).toBe("false");

  await press(buttonNamed(m.root, "Install anyway"));
  expect(consents).toEqual([undefined, { sha256: SHA, version: "2.0.1" }]);
  expect(done).toEqual([[made, "install"]]);
  expect(dialogText(m.root)).toBe("");
});

test("the confirm button says the mode: Try anyway, Update anyway", async () => {
  for (const [mode, confirm, heading] of [
    ["try", "Try anyway", "Try Low quota ping?"],
    ["update", "Update anyway", "Update Low quota ping to 1.5.0?"],
  ] as const) {
    const { m } = await start([gateReply(gate("jo/low-quota-ping", { version: "1.5.0" }))], mode);
    expect(dialogText(m.root)).toContain(heading);
    expect(hasButton(m.root, confirm)).toBe(true);
    expect(hasButton(m.root, "Install anyway")).toBe(false);
  }
});

test("Cancel closes the question and asks nothing more", async () => {
  const { m, consents, done } = await start([gateReply(gate("jo/low-quota-ping"))]);
  await press(buttonNamed(m.root, "Cancel"));
  expect(dialogText(m.root)).toBe("");
  expect(consents).toEqual([undefined]);
  expect(done).toEqual([]);
  expect(read(m.root, "problem")).toBe("");
});

test("while the retry runs the question stays, busy, and cannot be cancelled", async () => {
  let release: (i: Installed) => void = () => {};
  const held = new Promise<Installed>((resolve) => {
    release = resolve;
  });
  const { m } = await start([gateReply(gate("jo/low-quota-ping")), held]);
  await press(buttonNamed(m.root, "Install anyway"));
  expect(read(m.root, "busy")).toBe("true");
  expect(attribute(buttonNamed(m.root, "Install anyway"), "aria-busy")).toBe("true");
  expect(buttonNamed(m.root, "Cancel").disabled).toBe(true);
  expect(dialogText(m.root)).toContain("Install Low quota ping?");
  release({ kind: "done", package: made });
  await settle();
  expect(dialogText(m.root)).toBe("");
});

test("a refusal after the question keeps the question and says why inside it, and it can be tried again", async () => {
  const g = gate("jo/low-quota-ping");
  const { m, consents, done } = await start([
    gateReply(g),
    failed(400, "the file changed"),
    { kind: "done", package: made },
  ]);
  await press(buttonNamed(m.root, "Install anyway"));
  expect(dialogText(m.root)).toContain("Could not finish: the file changed");
  const alert = all(m.root, "p").find((p) => attribute(p, "role") === "alert");
  expect(alert?.textContent).toBe("Could not finish: the file changed");
  expect(read(m.root, "problem")).toBe("");
  expect(done).toEqual([]);

  await press(buttonNamed(m.root, "Install anyway"));
  expect(consents).toHaveLength(3);
  expect(dialogText(m.root)).toBe("");
  expect(done).toHaveLength(1);
});

test("a package that changed after the question asks again with what it is now, and installs only what was shown then", async () => {
  const shown = { ...gate("jo/low-quota-ping"), sha256: "old", summary: "Pings you." };
  const now = { ...gate("jo/low-quota-ping"), sha256: "new", summary: "Pings you and reads your usage." };
  const conflict: Installed = {
    kind: "failed",
    reply: {
      status: 409,
      error: { code: "changed", message: "the files in folder /x are not the ones you were shown" },
    },
  };
  const { m, consents, done } = await start([
    gateReply(shown),
    conflict,
    gateReply(now),
    { kind: "done", package: made },
  ]);
  await press(buttonNamed(m.root, "Install anyway"));
  expect(consents).toEqual([undefined, { sha256: "old", version: shown.version }, undefined]);
  expect(dialogText(m.root)).toContain("Pings you and reads your usage.");
  expect(dialogText(m.root)).toContain("It changed after you were shown it, so nothing was installed.");
  expect(dialogText(m.root)).not.toContain("Could not finish");
  expect(done).toEqual([]);

  await press(buttonNamed(m.root, "Install anyway"));
  expect(consents[3]).toEqual({ sha256: "new", version: now.version });
  expect(dialogText(m.root)).toBe("");
  expect(done).toHaveLength(1);
});

test("a conflict that is not a change keeps the question with core's reason, and says nothing changed", async () => {
  const shown = { ...gate("jo/low-quota-ping"), sha256: "same" };
  const conflict: Installed = {
    kind: "failed",
    reply: {
      status: 409,
      error: { code: "conflict", message: "jo/low-quota-ping is installed from folder /a. Remove it first" },
    },
  };
  const { m, consents } = await start([gateReply(shown), conflict]);
  await press(buttonNamed(m.root, "Install anyway"));
  expect(consents).toHaveLength(2);
  expect(dialogText(m.root)).toContain(
    "Could not finish: jo/low-quota-ping is installed from folder /a. Remove it first",
  );
  expect(dialogText(m.root)).not.toContain("It changed after you were shown it");
});

test("a refusal with no question is the installer's error, with no dialog", async () => {
  const { m, done } = await start([failed(500, "disk gone")]);
  expect(read(m.root, "problem")).toBe("disk gone");
  expect(dialogText(m.root)).toBe("");
  expect(done).toEqual([]);
  await press(buttonNamed(m.root, "Clear"));
  expect(read(m.root, "problem")).toBe("");
});

test("a reply with no error says what core answered", async () => {
  const { m } = await start([{ kind: "failed", reply: { status: 503 } }]);
  expect(read(m.root, "problem")).toBe("pluxy returned HTTP 503; check Logs and try again");
});

test("being signed out ends it quietly and tells the kit", async () => {
  const { w, m, done } = await start([failed(401, "no key")]);
  expect(w.signedOut()).toBe(1);
  expect(read(m.root, "problem")).toBe("");
  expect(dialogText(m.root)).toBe("");
  expect(done).toEqual([]);
});

test("being signed out on the retry also ends it", async () => {
  const { w, m } = await start([gateReply(gate("jo/low-quota-ping")), failed(401, "no key")]);
  await press(buttonNamed(m.root, "Install anyway"));
  expect(w.signedOut()).toBe(1);
  expect(dialogText(m.root)).toBe("");
});

async function dialog(g: Gate, more: Partial<Parameters<typeof ConsentDialog>[0]> = {}) {
  const w = world();
  const calls: string[] = [];
  const m = await w.mount(
    <ConsentDialog
      gate={g}
      mode="install"
      busy={false}
      onCancel={() => calls.push("cancel")}
      onConfirm={() => calls.push("confirm")}
      {...more}
    />,
  );
  return { m, calls };
}

test("the question says who made it, which version, where from, what it is, who has not checked it, and what it can do", async () => {
  const { m } = await dialog(
    gate("jo/low-quota-ping", { signed_by: "acme-co", kinds: ["hook"], permissions: ["usage.read"] }),
  );
  const text = dialogText(m.root);
  expect(text).toContain("Install Low quota ping?");
  expect(text).toContain("by jo · version 2.0.0 · from the community list");
  expect(text).toContain("Tells you when an account is running low.");
  expect(text).toContain(
    "No one pluxy trusts has checked this extension. Its list is signed by acme-co, a key pluxy trusts, but acme-co does not vouch for this extension.",
  );
  expect(text).toContain("If you go ahead, it:");
  expect(text).toContain("Runs as a program on this computer, as you.");
  expect(text).toContain("Reads your requests before they are sent, and can change or stop them.");
  expect(text).toContain("Sees your usage: which models and accounts your requests used.");
  expect(text).not.toContain("It runs as you.");
  const list = all(m.root, "ul")[0] as FakeNode;
  expect(attribute(list, "aria-label")).toBe("If you go ahead, it:");
});

test("the name is the gate's title, then the one given, then the ID's, then the source's", async () => {
  const bare = gate("jo/low-quota-ping", { title: undefined });
  expect(
    dialogText((await dialog(gate("jo/x", { title: "From gate" }), { name: "Given" })).m.root),
  ).toContain("Install From gate?");
  expect(dialogText((await dialog(bare, { name: "Given" })).m.root)).toContain("Install Given?");
  expect(dialogText((await dialog(bare)).m.root)).toContain("Install Low quota ping?");
  const folder: Gate = {
    ...bare,
    id: undefined,
    version: undefined,
    source: { kind: "folder", path: "/home/you/notes" },
  };
  const named = await dialog(folder);
  expect(dialogText(named.m.root)).toContain("Install notes?");
  expect(dialogText(named.m.root)).toContain("from the folder /home/you/notes");
  expect(dialogText(named.m.root)).not.toContain("by ");
  expect(dialogText(named.m.root)).not.toContain("version");
  const file: Gate = { ...folder, source: { kind: "file" } };
  expect(dialogText((await dialog(file)).m.root)).toContain("Install a package file?");
});

test("a gate with no kinds says pluxy cannot see what it adds", async () => {
  const { m } = await dialog(gate("jo/x", { kinds: undefined, permissions: undefined }));
  expect(dialogText(m.root)).toContain("pluxy can't see what it adds until it is downloaded.");
});

test("Try says it runs until pluxy restarts, and an update's version is in its title, not its facts", async () => {
  const trial = await dialog(gate("jo/low-quota-ping"), { mode: "try" });
  expect(dialogText(trial.m.root)).toContain("Try Low quota ping?");
  expect(dialogText(trial.m.root)).toContain(
    "It runs until pluxy restarts, then it is gone unless you keep it.",
  );
  const update = await dialog(gate("jo/low-quota-ping", { version: "1.5.0" }), { mode: "update" });
  expect(dialogText(update.m.root)).toContain("Update Low quota ping to 1.5.0?");
  expect(dialogText(update.m.root)).not.toContain("version 1.5.0");
  expect(dialogText(update.m.root)).not.toContain("It runs until pluxy restarts");
});

test("an error is shown as an alert, and Cancel and the confirm button call back, until busy", async () => {
  const { m, calls } = await dialog(gate("jo/low-quota-ping"), { error: "the file changed" });
  expect(dialogText(m.root)).toContain("Could not finish: the file changed");
  await press(buttonNamed(m.root, "Cancel"));
  await press(buttonNamed(m.root, "Install anyway"));
  expect(calls).toEqual(["cancel", "confirm"]);

  const busy = await dialog(gate("jo/low-quota-ping"), { busy: true });
  expect(buttonNamed(busy.m.root, "Cancel").disabled).toBe(true);
  expect(buttonNamed(busy.m.root, "Install anyway").disabled).toBe(true);
  await act(async () => {
    buttonNamed(busy.m.root, "Install anyway").dispatchEvent(new Event("click"));
  });
  expect(busy.calls).toEqual([]);
});
