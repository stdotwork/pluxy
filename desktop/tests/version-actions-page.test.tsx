import { afterEach, expect, test } from "bun:test";
import { PrivacyContext, privacyMasks } from "../../ui/kit/privacy";
import type { Connection, Versions } from "../src/host";
import { VersionActions } from "../src/versionActions";
import { restoreDom } from "./fakeDom";
import { mount } from "./pageMount";

afterEach(() => {
  restoreDom();
  Reflect.deleteProperty(globalThis, "location");
});

const managed: Connection = {
  mode: "managed",
  target: "http://127.0.0.1:8317",
  signed_in: true,
  remembered: true,
  core: { state: "running", version: "0.1.0", background: false },
};
const versions = (available: string[]): Versions => ({
  available: available.map((version) => ({ version })),
  installed: [{ id: "0.1.0", kind: "signed", version: "0.1.0" }],
});

test("an older app is told to update the app, and the button goes to Updates", async () => {
  const m = await mount(<VersionActions connection={managed} mismatch={{ older: "client" }} />);
  await m.click("Update the app");
  expect((globalThis as unknown as { location: { hash: string } }).location.hash).toBe(
    "#/settings/updates/app",
  );
});

test("an older managed pluxy gets a button that installs the newest release, then waits for the confirmation", async () => {
  const m = await mount(<VersionActions connection={managed} mismatch={{ older: "pluxy" }} />, {
    core_versions: versions(["0.1.0", "0.3.0", "0.2.0"]),
    core_install: undefined,
  });
  await m.click("Update pluxy to 0.3.0");
  expect(m.commands("core_install")).toEqual([{ version: "0.3.0" }]);
  expect(m.text()).toContain("Answer the confirmation window pluxy opened.");
});

test("a cancelled or failed update lets the person retry while the same version keeps running", async () => {
  const view = (version = "0.1.0") => (
    <VersionActions
      connection={{ ...managed, core: { state: "running", version, background: false } }}
      mismatch={{ older: "pluxy" }}
    />
  );
  const releases = versions(["0.2.0"]);
  const previous = { seq: 1, action: "install", version: "0.2.0", result: "cancelled" } as const;
  releases.outcome = previous;
  const m = await mount(view(), { core_versions: () => ({ ...releases }), core_install: undefined });
  const label = "Update pluxy to 0.2.0";
  await m.click(label);
  await m.show(view());
  expect(m.button(label).disabled).toBe(true);
  releases.outcome = { ...previous, seq: 2, action: "rollback" };
  await m.show(view());
  expect(m.button(label).disabled).toBe(true);
  releases.outcome = { ...previous, seq: 3, version: "0.3.0" };
  await m.show(view());
  expect(m.button(label).disabled).toBe(true);
  releases.outcome = { ...previous, seq: 4 };
  await m.show(view());
  expect(m.button(label).disabled).toBe(false);
  expect(m.text()).not.toContain("Answer the confirmation window");
  expect(m.text()).toContain("Update cancelled.");
  await m.click(label);
  expect(m.text()).not.toContain("Update cancelled.");
  expect(m.commands("core_install")).toHaveLength(2);
  releases.outcome = { ...previous, seq: 5, result: "failed", detail: "download interrupted" };
  await m.show(view());
  expect(m.button(label).disabled).toBe(false);
  expect(m.text()).toContain("download interrupted");
  await m.click(label);
  releases.outcome = { ...previous, seq: 6, result: "done" };
  releases.installed.push({ id: "0.2.0", kind: "signed", version: "0.2.0" });
  await m.show(view("0.2.0"));
  expect(m.has("See Updates")).toBe(true);
  expect(m.text()).not.toContain("Answer the confirmation window");
  expect(m.text()).not.toContain("download interrupted");
});

test("with no newer release to install, an older managed pluxy points to Updates", async () => {
  const m = await mount(<VersionActions connection={managed} mismatch={{ older: "pluxy" }} />, {
    core_versions: versions(["0.1.0"]),
  });
  expect(m.has("See Updates")).toBe(true);
  expect(m.has("Update pluxy to 0.1.0")).toBe(false);
});

test("a refused install says so and lets the person try again", async () => {
  const m = await mount(<VersionActions connection={managed} mismatch={{ older: "pluxy" }} />, {
    core_versions: versions(["0.2.0"]),
    core_install: () => Promise.reject("the release list is unreachable"),
  });
  await m.click("Update pluxy to 0.2.0");
  expect(m.text()).toContain("Could not start the update: the release list is unreachable");
  expect(m.button("Update pluxy to 0.2.0").disabled).toBe(false);
});

test("a pluxy the app does not run is updated where it runs", async () => {
  const remote: Connection = { ...managed, mode: "remote", target: "https://pluxy.home.example:8317" };
  const m = await mount(<VersionActions connection={remote} mismatch={{ older: "pluxy" }} />);
  expect(m.text()).toContain("pluxy runs on pluxy.home.example:8317. Update it there.");
  const local = await mount(
    <VersionActions connection={{ ...managed, mode: "local" }} mismatch={{ older: "pluxy" }} />,
  );
  expect(local.text()).toContain("not run by the app");
});

test("Hide names masks the computer in the version mismatch prompt", async () => {
  const remote: Connection = { ...managed, mode: "remote", target: "https://pluxy.home.example:8317" };
  const m = await mount(
    <PrivacyContext.Provider value={privacyMasks(true)}>
      <VersionActions connection={remote} mismatch={{ older: "pluxy" }} />
    </PrivacyContext.Provider>,
  );
  expect(m.text()).toContain("pluxy runs on pl***le:8317. Update it there.");
});
