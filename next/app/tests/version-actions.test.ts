import { expect, test } from "bun:test";
import type { Versions } from "../src/host";
import { compareVersions, newerOffer } from "../src/versionActions";

const versions = (available: string[], installed: string[] = []): Versions => ({
  available: available.map((version) => ({ version })),
  installed: installed.map((id) => ({ id, kind: "signed" as const, version: id })),
});

test("versions compare by number, not by text", () => {
  expect(compareVersions("0.10.0", "0.9.0")).toBeGreaterThan(0);
  expect(compareVersions("1.0", "1.0.0")).toBe(0);
  expect(compareVersions("v0.2.0", "0.3.0")).toBeLessThan(0);
});

test("the offer is the newest release newer than the running pluxy that is not installed yet", () => {
  expect(newerOffer(versions(["0.2.0", "0.10.0", "0.9.0"]), "0.2.0")).toBe("0.10.0");
  expect(newerOffer(versions(["0.2.0", "0.3.0"], ["0.3.0"]), "0.2.0")).toBeUndefined();
  expect(newerOffer(versions(["0.1.0"]), "0.2.0")).toBeUndefined();
  expect(newerOffer(versions(["0.1.0"]), undefined)).toBe("0.1.0");
});
