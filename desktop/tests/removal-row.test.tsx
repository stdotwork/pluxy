import { afterEach, expect, test } from "bun:test";
import type { RemovalPlan, RemovalReport } from "../src/host";
import { RemoveRow } from "../src/removal";
import { all, type FakeNode, restoreDom } from "./fakeDom";
import { type Handlers, mount } from "./pageMount";

afterEach(() => {
  restoreDom();
  Reflect.deleteProperty(globalThis, "location");
});

const plan: RemovalPlan = { program: "by_hand", store: "Credential Manager" };

const clean: RemovalReport = {
  steps: [
    {
      what: "core",
      outcome: "done",
      detail: "Put back the settings of Claude Code. Stopped and removed the background service.",
    },
  ],
};

const finished: RemovalReport = {
  steps: [{ what: "data", outcome: "done", detail: "Removed the app's data and caches." }],
};

const open = (more: Handlers = {}) =>
  mount(<RemoveRow />, { removal_plan: plan, removal_run: clean, removal_finish: finished, ...more });

const keepBox = (m: Awaited<ReturnType<typeof open>>) =>
  all(m.root, "input").find((i) => m.attr(i, "role") === "switch") as FakeNode;

test("the row offers Remove… and does nothing until it is confirmed", async () => {
  const m = await open();
  expect(m.text()).toContain("Remove pluxy from this computer");
  expect(m.labels()).toEqual(["Remove…"]);
  expect(m.commands("removal_run")).toEqual([]);
  expect(m.commands("removal_finish")).toEqual([]);
});

test("asking lists what goes, names the system's store and can be cancelled", async () => {
  const m = await open();
  await m.click("Remove…");
  const text = m.text();
  expect(text).toContain("Disconnects every coding tool pluxy connected");
  expect(text).toContain("Stops pluxy and removes its background service.");
  expect(text).toContain("Removes the keys the app kept in the Credential Manager");
  expect(text).toContain("Deletes the app's data and caches.");
  expect(text).toContain("The app's own file stays: delete it yourself afterwards.");
  expect(keepBox(m).checked).toBe(false);
  await m.click("Cancel");
  expect(m.labels()).toEqual(["Remove…"]);
  expect(m.commands("removal_run")).toEqual([]);
});

test("an installed app says its uninstaller removes it", async () => {
  const started: RemovalReport = {
    steps: [{ what: "program", outcome: "done", detail: "Started the uninstaller." }],
  };
  const m = await open({
    removal_plan: { program: "uninstaller", store: "Credential Manager" },
    removal_finish: started,
  });
  await m.click("Remove…");
  expect(m.text()).toContain("Then removes the app itself.");
  expect(m.text()).not.toContain("delete it yourself");
  await m.click("Remove pluxy");
  expect(m.text()).toContain("The uninstaller will continue");
  expect(m.text()).not.toContain("pluxy is removed");
});

test("confirming checks the tools and services first, then removes the data and says the window closes", async () => {
  const m = await open();
  await m.click("Remove…");
  await m.click("Remove pluxy");
  expect(m.commands("removal_run")).toEqual([{}]);
  expect(m.commands("removal_finish")).toEqual([{ keepSignIns: false }]);
  expect(m.text()).toContain("pluxy is removed. This window closes in a few seconds.");
  expect(m.text()).toContain("Put back the settings of Claude Code");
  expect(m.text()).toContain("Removed the app's data and caches.");
});

test("keeping sign-ins is passed on", async () => {
  const m = await open();
  await m.click("Remove…");
  keepBox(m).checked = true;
  await m.fire(keepBox(m), "change");
  await m.click("Remove pluxy");
  expect(m.commands("removal_finish")).toEqual([{ keepSignIns: true }]);
});

test("a failed data inspection shows what to retry as the window closes", async () => {
  const detail = "Could not list /example/cache (permission denied).";
  const failed: RemovalReport = { steps: [{ what: "data", outcome: "failed", detail }] };
  const m = await open({ removal_finish: failed });
  await m.click("Remove…");
  await m.click("Remove pluxy");
  expect(m.text()).toContain(detail);
  expect(m.text()).not.toContain("pluxy is removed");
  expect(m.text()).toContain("Removal was incomplete. This window closes in a few seconds.");
});

test("a step that fails stops before anything is deleted, and offers to try again or go on", async () => {
  const broken: RemovalReport = {
    steps: [
      {
        what: "core",
        outcome: "failed",
        detail: "pluxy would not start, so the coding tools could not be checked: x",
      },
    ],
  };
  let run = 0;
  const m = await open({ removal_run: () => (++run === 1 ? broken : clean) });
  await m.click("Remove…");
  await m.click("Remove pluxy");
  expect(m.commands("removal_finish")).toEqual([]);
  expect(m.text()).toContain("Some steps did not finish.");
  expect(m.text()).toContain("pluxy would not start");
  expect(m.labels()).toEqual(["Remove…", "Try again", "Remove anyway", "Cancel"]);

  await m.click("Try again");
  expect(m.commands("removal_run").length).toBe(2);
  expect(m.commands("removal_finish")).toEqual([{ keepSignIns: false }]);
  expect(m.text()).not.toContain("pluxy would not start");
});

test("removing anyway keeps the failure in the report and skips the checks", async () => {
  const broken: RemovalReport = {
    steps: [{ what: "core", outcome: "failed", detail: "Claude Code: the settings file is open elsewhere" }],
  };
  const m = await open({ removal_run: broken });
  await m.click("Remove…");
  await m.click("Remove pluxy");
  await m.click("Remove anyway");
  expect(m.commands("removal_run").length).toBe(1);
  expect(m.commands("removal_finish")).toEqual([{ keepSignIns: false }]);
  expect(m.text()).toContain("Claude Code: the settings file is open elsewhere");
  expect(m.text()).toContain("Removed the app's data and caches.");
});

test("a refusal from the app is shown and nothing more is tried", async () => {
  const m = await open({
    removal_run: () => {
      throw "the app is quitting";
    },
  });
  await m.click("Remove…");
  await m.click("Remove pluxy");
  expect(m.text()).toContain("pluxy could not finish removing itself. the app is quitting");
  expect(m.commands("removal_finish")).toEqual([]);
});
