import { afterEach, expect, test } from "bun:test";
import { act } from "preact/test-utils";
import { HomeTrouble, LinkToHome } from "../kit/pages/deviceLink";
import { all, restoreDom } from "./fakeDom";
import { buttonIn, flush, hasButton, must, press, world } from "./setupWorld";

afterEach(restoreDom);

async function form(moved = false) {
  const w = world({
    reply: ({ path }) =>
      path === "/link"
        ? { status: 400, error: { code: "invalid_request", message: "Try again" } }
        : undefined,
  });
  const link = { core_id: "guest", name: "Laptop" };
  const m = await w.mount(
    moved ? (
      <HomeTrouble
        link={{ ...link, state: "linked", connection: "offline", switch_revision: "original" }}
        reload={() => {}}
        makeHome={() => {}}
      />
    ) : (
      <LinkToHome name="Join" about="" link={{ ...link, state: "none" }} reload={() => {}} startOpen />
    ),
  );
  const root = must(all(m.root, "form")[0]);
  const field = must(all(root, "input")[0]);
  const edit = async (value: string) => {
    field.value = value;
    await act(async () => {
      field.dispatchEvent(new Event("input"));
    });
    await flush();
  };
  const submit = async () => {
    await act(async () => {
      root.dispatchEvent(new Event("submit"));
    });
    await flush();
  };
  const use = () => press(buttonIn(root, "Use this address"));
  const posts = () => w.sent("POST", "/link").map((c) => c.body);
  return { ...m, root, field, edit, submit, use, posts, w };
}

test("a panel link offers its browser address, then waits for the user to ask to link", async () => {
  const m = await form();
  for (const [url, expected] of [
    ["http://home.local/panel/", "http://home.local:80"],
    ["http://192.168.1.20:7589/panel/#/", "http://192.168.1.20:7589"],
    ["https://home.example/panel/#/settings/general", "https://home.example"],
    ["https://[2001:db8::9]:8443/panel/#/devices", "https://[2001:db8::9]:8443"],
  ] as const) {
    await m.edit(url);
    expect(m.field.value).toBe(url);
    expect(m.text()).toContain(expected);
    expect(buttonIn(m.root, "Ask to link").disabled).toBe(true);
    await m.submit();
    expect(m.posts()).toEqual([]);
    await m.use();
    expect(m.field.value).toBe(expected);
    expect(buttonIn(m.root, "Ask to link").disabled).toBe(false);
    expect(m.posts()).toEqual([]);
  }
  await m.submit();
  expect(m.posts()).toEqual([{ address: "https://[2001:db8::9]:8443" }]);
  await m.unmount();
});

test("an unsupported link stays in the form without offering or sending a different address", async () => {
  const m = await form();
  for (const url of [
    "https://user@home/panel/",
    "https://@home/panel/",
    "https://home/panel/?name=x",
    "https://home/panel/#/devices?link",
    "https://home/panel/#//example.org",
    "https://home/panel/#https://other",
    "https://home/other/../panel/",
    "https://home/%2e/panel/",
    "https://home/proxy/panel/",
    "https://home/panel/more",
    "https://home/panel",
    "https://home//panel/",
    "https://home\\panel/",
    "https://home:65536/panel/",
    "https://home:0/panel/",
    "ftp://home/panel/",
    "file:///panel/",
    "//home/panel/",
    "https://0.0.0.0/panel/",
    "http://127.1/panel/",
    "https://home..example/panel/",
    "https://home/panel/#/devices//more",
    "https://home/panel/#/devices/../home",
    "https://home/other",
    "https://home/?x=y",
  ]) {
    await m.edit(url);
    expect(hasButton(m.root, "Use this address")).toBe(false);
    await m.submit();
    expect(m.posts()).toEqual([]);
    expect(m.text()).not.toContain(url);
  }
  await m.edit("pluxy link [fd00::1]:9000");
  await m.submit();
  expect(m.posts()).toEqual([{ address: "[fd00::1]:9000" }]);
  await m.unmount();
});

test("a join command with a wrapped code keeps its normal Link action", async () => {
  const m = await form();
  await m.edit("pluxy link pxj_first part");
  expect(hasButton(m.root, "Use this address")).toBe(false);
  expect(buttonIn(m.root, "Link").disabled).toBe(false);
  await m.submit();
  expect(m.posts()).toEqual([{ address: "pxj_first part" }]);
  await m.unmount();
});

test("a panel link to loopback explains which computer would answer, including during recovery", async () => {
  const m = await form(true);
  for (const host of ["localhost", "127.0.0.1", "[::1]"]) {
    await m.edit(`http://${host}:7589/panel/#/`);
    expect(m.text()).toContain("computer running this pluxy");
    await m.submit();
    await m.use();
    expect(m.posts()).toEqual([]);
    expect(m.w.sent("DELETE", "/link/switch/original")).toEqual([]);
    expect(m.field.value).toBe(`http://${host}:7589`);
  }
  await m.submit();
  expect(m.posts()).toEqual([{ address: "http://[::1]:7589" }]);
  await m.unmount();
});
