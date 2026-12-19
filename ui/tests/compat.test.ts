import { expect, test } from "bun:test";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { MANAGEMENT_API, mismatchAbout, mismatchOf, mismatchTitle } from "../kit/compat";

test("the kit's newest management API is the one core reports", () => {
  const types = readFileSync(join(import.meta.dir, "..", "..", "management", "types.go"), "utf8");
  const reported = Number(/^const APIVersion = (\d+)$/m.exec(types)?.[1]);
  expect(MANAGEMENT_API.newest).toBe(reported);
  expect(MANAGEMENT_API.oldest).toBeLessThanOrEqual(MANAGEMENT_API.newest);
  const oldest = Number(/^const OldestAPIVersion = (\d+)$/m.exec(types)?.[1]);
  expect(MANAGEMENT_API.oldest).toBe(oldest);
});

test("a core inside the kit's range is no mismatch", () => {
  for (let api = MANAGEMENT_API.oldest; api <= MANAGEMENT_API.newest; api++)
    expect(mismatchOf({ management_api: api, version: "0.1.0" })).toBeUndefined();
});

test("a core below the range is older, and so is one that reports no API at all", () => {
  expect(mismatchOf({ management_api: MANAGEMENT_API.oldest - 1, version: "0.0.9" })).toEqual({
    older: "pluxy",
    coreApi: MANAGEMENT_API.oldest - 1,
    coreVersion: "0.0.9",
  });
  expect(mismatchOf({ version: "0.0.1" })).toEqual({ older: "pluxy", coreVersion: "0.0.1" });
});

test("a core above the range means the app or page is older", () => {
  expect(mismatchOf({ management_api: MANAGEMENT_API.newest + 1, version: "9.0.0" })?.older).toBe("client");
});

test("a reply that is not a status says nothing", () => {
  expect(mismatchOf(undefined)).toBeUndefined();
  expect(mismatchOf({} as { version: string })).toBeUndefined();
});

test("each side and surface gets its own plain words", () => {
  const core = { older: "pluxy" } as const;
  const client = { older: "client" } as const;
  expect(mismatchTitle(core, "app")).toBe("pluxy is older than this app.");
  expect(mismatchTitle(core, "page")).toBe("pluxy is older than this page.");
  expect(mismatchTitle(client, "app")).toBe("This app is older than pluxy.");
  expect(mismatchTitle(client, "page")).toBe("pluxy was updated after this page opened.");
  expect(mismatchAbout(client, "page")).toContain("Reload");
  expect(mismatchAbout(core, "app")).toContain("hidden or turned off");
});
