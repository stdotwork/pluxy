import { afterEach, expect, test } from "bun:test";
import type { Host } from "../kit/host";
import { SignIn } from "../kit/shell";
import { mountIn, restoreDom } from "./fakeDom";

afterEach(restoreDom);

const host = { signIn: async () => undefined } as unknown as Host;

test("the sign-in screen says where the management key is and the command that prints it", async () => {
  const m = await mountIn(<SignIn host={host} onDone={() => {}} />);
  const text = m.text();
  expect(text).toContain("The management key is the password for this page.");
  expect(text).toContain("pluxy made one the first time it started, and keeps it in its config file.");
  expect(text).not.toContain("when it was installed");
  expect(text).toContain("on the computer pluxy runs on");
  expect(text).toContain("pluxy key management --show-key");
  expect(text).toContain("pluxy help");
  expect(text).not.toContain("core");
});
