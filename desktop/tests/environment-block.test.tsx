import { expect, test } from "bun:test";
import { KitContext, useKit } from "../../ui/kit/ui";
import { ClaudeCodePage } from "../src/claudeCode";
import { channel, later, mount, settle } from "./pageHarness";

const wsl = { distros: ["Ubuntu", "Debian"] };
const record = (distro: string) => ({
  distro,
  user: "me",
  uid: 1000,
  home: "/home/me",
  arch: "amd64",
  wsl: 2,
  checked_at: 1,
});
const debian = { wsl: { distro: "Debian", user: "me" } };

test("switching distributions while listing users shows the new distribution's users", async () => {
  const wait = later();
  const ch = channel({ wsl });
  let first = true;
  const page = await mount(
    () => <ClaudeCodePage />,
    (cmd, args) => {
      if (args?.op === "users" && first) {
        first = false;
        return wait.promise;
      }
      return ch.invoke(cmd, args);
    },
  );
  await page.pick("WSL");
  await page.pick("Ubuntu");
  expect(first).toBe(false);
  await page.pick("Debian");
  wait.give({ users: [{ name: "alice", uid: 1000, home: "/home/alice", default: false, root: false }] });
  await settle();
  expect(page.text()).not.toContain("alice");
  await page.pick("me");
  expect(ch.pending()?.environment).toEqual(debian);
});

async function pendingAdd() {
  const wait = later();
  const ch = channel({
    wsl,
    commands: { environment_add: ({ distro }) => (distro === "Ubuntu" ? wait.promise : record("Debian")) },
  });
  const prefs = new Map<string, string | null>();
  function Page() {
    const kit = useKit();
    const host = {
      ...kit.host,
      prefs: {
        get: (key: string) => prefs.get(key) ?? null,
        set: (key: string, value: string | null) => prefs.set(key, value),
      },
    };
    return (
      <KitContext.Provider value={{ ...kit, host }}>
        <ClaudeCodePage />
      </KitContext.Provider>
    );
  }
  const page = await mount(() => <Page />, ch.invoke);
  await page.pick("WSL");
  await page.pick("Ubuntu");
  await page.pick("me");
  expect(ch.calls.some((c) => c.cmd === "environment_add")).toBe(true);
  return { ch, page, wait, saved: () => prefs.get("environment.pluxy/claude-code") };
}

for (const choice of ["Windows", "leave", "Debian"]) {
  const action = choice === "leave" ? "leaving the page" : `switching to ${choice}`;
  test(`a pending WSL add cannot overwrite the choice after ${action}`, async () => {
    const { ch, page, wait, saved } = await pendingAdd();
    if (choice === "leave") await page.leave();
    else await page.pick(choice);
    if (choice === "Debian") await page.pick("me");
    wait.give(record("Ubuntu"));
    await settle();
    const expected = choice === "Debian" ? debian : null;
    expect(saved()).toBe(expected ? JSON.stringify(expected) : null);
    expect(ch.pending()?.environment).toEqual(expected);
  });
}

test("a failed WSL add stays with its distribution", async () => {
  const { page, wait, ch } = await pendingAdd();
  wait.give(new Error("Ubuntu failed"));
  await settle();
  expect(page.text()).toContain("Ubuntu failed");
  await page.pick("Debian");
  expect(page.text()).not.toContain("Ubuntu failed");
  await page.pick("me");
  expect(ch.pending()?.environment).toEqual(debian);
});
