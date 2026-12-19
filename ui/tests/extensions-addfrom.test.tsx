import { expect, test } from "bun:test";
import { act } from "preact/test-utils";
import { AddFromDialog, isAbsolutePath, sourceOfLink } from "../kit/extensions/addFrom";
import type { Mode } from "../kit/extensions/consent";
import {
  attribute,
  buttonNamed,
  dialogText,
  gate,
  hasButton,
  lifecycle,
  press,
  SHA,
  segment,
  submit,
  tick,
  type,
  withPart,
  world,
} from "./extensionsWorld";
import { all, type FakeNode, settle } from "./fakeDom";

lifecycle();

test("a link is read as a GitHub release, a git address, or nothing", () => {
  const read: [string, ReturnType<typeof sourceOfLink>][] = [
    ["github:jo/notes", { kind: "github", repo: "jo/notes" }],
    ["github:jo/notes@v1.2.0", { kind: "github", repo: "jo/notes", tag: "v1.2.0" }],
    ["  github:jo/my.notes-2@v1  ", { kind: "github", repo: "jo/my.notes-2", tag: "v1" }],
    ["https://github.com/jo/notes/releases/tag/v1.2.0", { kind: "github", repo: "jo/notes", tag: "v1.2.0" }],
    ["https://github.com/jo/notes/releases/latest", { kind: "github", repo: "jo/notes" }],
    ["https://github.com/jo/notes/releases/latest/", { kind: "github", repo: "jo/notes" }],
    ["https://github.com/jo/notes", { kind: "git", url: "https://github.com/jo/notes" }],
    ["https://example.invalid/jo/notes.git", { kind: "git", url: "https://example.invalid/jo/notes.git" }],
    [
      "https://example.invalid/jo/notes.git#v2",
      { kind: "git", url: "https://example.invalid/jo/notes.git", ref: "v2" },
    ],
    ["https://example.invalid/jo/notes.git#", { kind: "git", url: "https://example.invalid/jo/notes.git" }],
    ["file:///home/you/notes.git", { kind: "git", url: "file:///home/you/notes.git" }],
    [
      "ssh://git@example.invalid/jo/notes.git#main",
      { kind: "git", url: "ssh://git@example.invalid/jo/notes.git", ref: "main" },
    ],
  ];
  for (const [text, source] of read) expect(sourceOfLink(text), text).toEqual(source);
});

test("text that is not a link is nothing", () => {
  for (const junk of [
    "",
    "   ",
    "notes",
    "jo/notes",
    "github:",
    "github:jo",
    "github:jo/notes@",
    "github:jo/notes extra",
    "hello world",
    "https://",
    "https://a b",
    "/home/you/notes",
    "mailto:jo@example.invalid",
  ]) {
    expect(sourceOfLink(junk), JSON.stringify(junk)).toBeUndefined();
  }
});

test("a folder path is absolute when it starts at a root, a drive or a share", () => {
  for (const yes of [
    "/home/you/notes",
    "  /home/you ",
    "C:\\Users\\you",
    "c:/Users/you",
    "\\\\server\\share",
  ]) {
    expect(isAbsolutePath(yes), yes).toBe(true);
  }
  for (const no of ["", "home/you", "~/notes", "./notes", "../notes", "C:", "https://example.invalid/x"]) {
    expect(isAbsolutePath(no), no).toBe(false);
  }
});

const GIT = "https://example.invalid/jo/notes.git";

async function open(init: Parameters<typeof world>[0] = {}) {
  const w = world({ registries: [], ...init });
  const closed: string[] = [];
  const added: [string, Mode][] = [];
  const m = await w.mount(
    <AddFromDialog onClose={() => closed.push("closed")} onAdded={(id, mode) => added.push([id, mode])} />,
  );
  const field = (placeholder: string) => {
    const found = all(m.root, "input").find((i) => attribute(i, "placeholder") === placeholder);
    if (!found) throw new Error(`no field ${placeholder}`);
    return found;
  };
  const link = () => field("https://github.com/owner/extension");
  const folder = () => field("/home/you/my-extension");
  const fileBox = () => {
    const found = all(m.root, "input").find((i) => attribute(i, "type") === "file");
    if (!found) throw new Error("no file box");
    return found;
  };
  const choosePackage = async (name: string, content = "package bytes") => {
    (fileBox() as FakeNode & { files?: File[] }).files = [new File([content], name)];
    await act(async () => {
      fileBox().dispatchEvent(new Event("change"));
    });
    await settle();
  };
  const problem = () => all(m.root, "p").find((p) => attribute(p, "role") === "alert")?.textContent;
  const posts = () => w.sent("POST", "/packages").filter((c) => c.path === "/packages");
  return { w, m, closed, added, link, folder, fileBox, choosePackage, problem, posts };
}

test("the dialog opens on Link, with Folder and File beside it, and Cancel closes it", async () => {
  const d = await open();
  expect(dialogText(d.m.root)).toContain("Add an extension");
  expect(dialogText(d.m.root)).toContain("Extensions from a link, a folder or a file are unverified");
  expect(withPart(d.m.root, "segment").map((s) => s.textContent)).toEqual(["Link", "Folder", "File"]);
  expect(segment(d.m.root, "Link").checked).toBe(true);
  expect(d.link()).toBeDefined();
  await press(buttonNamed(d.m.root, "Cancel"));
  expect(d.closed).toEqual(["closed"]);
});

test("a link that is not one says so and sends nothing", async () => {
  const d = await open();
  await type(d.link(), "notes");
  await press(buttonNamed(d.m.root, "Install"));
  expect(d.problem()).toBe("Paste a link that starts with https:// or github:owner/repo.");
  expect(d.w.calls.filter((c) => c.method === "POST")).toEqual([]);
});

test("a git link installs from that address at that ref, and says what was added", async () => {
  const d = await open();
  await type(d.link(), `${GIT}#v2`);
  await press(buttonNamed(d.m.root, "Install"));
  expect(d.posts()[0]?.body).toEqual({ source: { kind: "git", url: GIT, ref: "v2" }, enable: true });
  expect(d.added).toEqual([["acme/git-added", "install"]]);
  expect(d.problem()).toBeUndefined();
});

test("Try it installs the same link for one run", async () => {
  const d = await open();
  await type(d.link(), "github:jo/notes@v1.2.0");
  await press(buttonNamed(d.m.root, "Try it"));
  expect(d.posts()[0]?.body).toEqual({
    source: { kind: "github", repo: "jo/notes", tag: "v1.2.0" },
    enable: true,
    trial: true,
  });
  expect(d.added).toEqual([["acme/github-added", "try"]]);
});

test("pressing Enter in the form installs", async () => {
  const d = await open();
  await type(d.link(), "https://github.com/jo/notes/releases/latest");
  await submit(withPart(d.m.root, "ext-add")[0] as FakeNode);
  expect(d.posts()[0]?.body).toEqual({ source: { kind: "github", repo: "jo/notes" }, enable: true });
  expect(d.added).toHaveLength(1);
});

test("a folder needs its full path, and installs from it trimmed", async () => {
  const d = await open();
  await tick(segment(d.m.root, "Folder"), true);
  await type(d.folder(), "my-extension");
  await press(buttonNamed(d.m.root, "Install"));
  expect(d.problem()).toBe("Give the folder's full path, starting with / (or a drive letter on Windows).");
  expect(d.posts()).toEqual([]);

  await type(d.folder(), "  /home/you/notes  ");
  await press(buttonNamed(d.m.root, "Install"));
  expect(d.posts()[0]?.body).toEqual({ source: { kind: "folder", path: "/home/you/notes" }, enable: true });
  expect(d.added).toEqual([["acme/folder-added", "install"]]);
  expect(d.problem()).toBeUndefined();
});

test("a file goes up through the host, to /packages/upload, and Try it marks it a trial", async () => {
  const d = await open();
  await tick(segment(d.m.root, "File"), true);
  await press(buttonNamed(d.m.root, "Install"));
  expect(d.problem()).toBe("Choose a package file first.");
  expect(d.w.uploads).toEqual([]);

  await d.choosePackage("notes.tar.gz", "twelve bytes");
  await press(buttonNamed(d.m.root, "Install"));
  expect(d.w.uploads).toEqual([{ path: "/packages/upload?enable=true", size: 12 }]);
  expect(d.posts()).toEqual([]);
  expect(d.added).toEqual([["acme/uploaded", "install"]]);

  await press(buttonNamed(d.m.root, "Try it"));
  expect(d.w.uploads.at(-1)?.path).toBe("/packages/upload?enable=true&trial=true");
  expect(d.added.at(-1)).toEqual(["acme/uploaded", "try"]);
});

test("a window that cannot send files says so and cannot install a file", async () => {
  const d = await open({ upload: false });
  await tick(segment(d.m.root, "File"), true);
  expect(dialogText(d.m.root)).toContain(
    "This window can't send files to pluxy. Use the web panel, or a folder.",
  );
  expect(all(d.m.root, "input").some((i) => attribute(i, "type") === "file")).toBe(false);
  expect(buttonNamed(d.m.root, "Install").disabled).toBe(true);
  expect(buttonNamed(d.m.root, "Try it").disabled).toBe(true);
  await tick(segment(d.m.root, "Link"), true);
  expect(buttonNamed(d.m.root, "Install").disabled).toBe(false);
});

test("an unverified link asks first: nothing is installed until Install anyway, and the retry carries the checksum", async () => {
  const d = await open({
    gate: (a) =>
      a.kind === "install"
        ? gate("jo/notes", { title: undefined, source: a.body.source, version: "0.3.0" })
        : undefined,
  });
  await type(d.link(), GIT);
  await press(buttonNamed(d.m.root, "Install"));
  expect(dialogText(d.m.root)).toContain("Install Notes?");
  expect(dialogText(d.m.root)).not.toContain("Add an extension");
  expect(d.posts()).toHaveLength(1);
  expect(d.posts()[0]?.body).not.toHaveProperty("allow_unverified");
  expect(d.w.packages.some((p) => p.source?.kind === "git")).toBe(false);
  expect(d.added).toEqual([]);

  await press(buttonNamed(d.m.root, "Install anyway"));
  expect(d.posts()).toHaveLength(2);
  expect(d.posts()[1]?.body).toMatchObject({
    source: { kind: "git", url: GIT },
    enable: true,
    version: "0.3.0",
    allow_unverified: true,
    expect_sha256: SHA,
  });
  expect(d.added).toEqual([["acme/git-added", "install"]]);
});

test("cancelling the question brings the dialog back with what was typed, and installs nothing", async () => {
  const d = await open({
    gate: (a) => (a.kind === "install" ? gate("jo/notes", { source: a.body.source }) : undefined),
  });
  await type(d.link(), GIT);
  await press(buttonNamed(d.m.root, "Try it"));
  expect(dialogText(d.m.root)).toContain("Try Low quota ping?");
  await press(buttonNamed(d.m.root, "Cancel"));
  expect(dialogText(d.m.root)).toContain("Add an extension");
  expect(d.link().value).toBe(GIT);
  expect(d.posts()).toHaveLength(1);
  expect(d.added).toEqual([]);
  expect(d.closed).toEqual([]);
});

test("an unverified file asks first, and the retry uploads again bound to the checksum", async () => {
  const d = await open({
    gate: (a) =>
      a.kind === "upload" ? gate("jo/notes", { source: { kind: "file" }, title: "Notes" }) : undefined,
  });
  await tick(segment(d.m.root, "File"), true);
  await d.choosePackage("notes.tar.gz");
  await press(buttonNamed(d.m.root, "Install"));
  expect(dialogText(d.m.root)).toContain("Install Notes?");
  expect(dialogText(d.m.root)).toContain("from a package file");
  expect(d.w.uploads.map((u) => u.path)).toEqual(["/packages/upload?enable=true"]);
  expect(d.w.packages.some((p) => p.id === "acme/uploaded")).toBe(false);

  await press(buttonNamed(d.m.root, "Install anyway"));
  expect(d.w.uploads.map((u) => u.path)).toEqual([
    "/packages/upload?enable=true",
    `/packages/upload?enable=true&version=2.0.0&allow_unverified=true&expect_sha256=${SHA}`,
  ]);
  expect(d.added).toEqual([["acme/uploaded", "install"]]);
});

test("a refused add says why, and the same dialog can try again", async () => {
  let refuse = true;
  const d = await open({
    fail: (c) =>
      refuse && c.method === "POST"
        ? { status: 400, error: { code: "bad_request", message: "no pluxy-extension.json in it" } }
        : undefined,
  });
  await type(d.link(), GIT);
  await press(buttonNamed(d.m.root, "Install"));
  expect(d.problem()).toBe("Could not add it: no pluxy-extension.json in it");
  expect(d.added).toEqual([]);
  refuse = false;
  await press(buttonNamed(d.m.root, "Install"));
  expect(d.problem()).toBeUndefined();
  expect(d.added).toHaveLength(1);
});

test("a problem is cleared when the person switches between Link, Folder and File", async () => {
  const d = await open();
  await press(buttonNamed(d.m.root, "Install"));
  expect(d.problem()).toBeDefined();
  await tick(segment(d.m.root, "Folder"), true);
  expect(d.problem()).toBeUndefined();
  expect(hasButton(d.m.root, "Install")).toBe(true);
});

test("while it adds, nothing can be pressed twice", async () => {
  let release: () => void = () => {};
  const hold = new Promise<void>((resolve) => {
    release = resolve;
  });
  const d = await open({ hold });
  await type(d.link(), GIT);
  await press(buttonNamed(d.m.root, "Install"));
  expect(buttonNamed(d.m.root, "Install").disabled).toBe(true);
  expect(buttonNamed(d.m.root, "Try it").disabled).toBe(true);
  expect(buttonNamed(d.m.root, "Cancel").disabled).toBe(true);
  expect(attribute(buttonNamed(d.m.root, "Install"), "aria-busy")).toBe("true");
  release();
  await settle();
  expect(d.posts()).toHaveLength(1);
  expect(d.added).toHaveLength(1);
});
