import { afterEach, expect, test } from "bun:test";
import type { Host } from "../kit/host";
import { SignIn } from "../kit/shell";
import { mountIn, restoreDom } from "./fakeDom";

afterEach(restoreDom);

const host = { signIn: async () => undefined } as unknown as Host;

test("the sign-in screen says the key was shown once at setup and the command that makes a new one", async () => {
  const m = await mountIn(<SignIn host={host} onDone={() => {}} />);
  const text = m.text();
  expect(text).toContain("The management key is the password for this page.");
  expect(text).toContain("pluxy showed it once when it was set up.");
  expect(text).not.toContain("when it was installed");
  expect(text).toContain("on the computer pluxy runs on");
  expect(text).toContain("pluxy key rotate-management --show-key");
  expect(text).toContain("the old one stops working");
  expect(text).not.toContain("config file");
  expect(text).not.toContain("core");
});
