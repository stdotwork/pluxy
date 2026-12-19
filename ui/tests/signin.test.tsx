import { afterEach, expect, test } from "bun:test";
import type { Host } from "../kit/host";
import { SignIn } from "../kit/shell";
import { all, type FakeNode, mountIn, restoreDom } from "./fakeDom";

afterEach(restoreDom);

const host = { signIn: async () => undefined } as unknown as Host;

const REFUSAL = "This pluxy answers only the computer it runs on. On that computer, turn it on.";

const viewer = (extra: Partial<Host> = {}) =>
  ({
    signIn: async () => undefined,
    managementRefusal: async () => REFUSAL,
    address: "https://box.tail1234.ts.net",
    ...extra,
  }) as unknown as Host;

function part(root: FakeNode, name: string): FakeNode | undefined {
  if (root.attributes.some((a) => a.name === "data-part" && a.value === name)) return root;
  for (const child of root.childNodes) {
    const found = part(child, name);
    if (found) return found;
  }
  return undefined;
}

test("the sign-in screen says the key is shown once in the first start's terminal and the command that makes a new one", async () => {
  const m = await mountIn(<SignIn host={host} onDone={() => {}} />);
  const text = m.text();
  expect(text).toContain("The management key is the password for this page.");
  expect(text).toContain("pluxy shows it once, in the terminal where it first starts.");
  expect(text).not.toContain("when it was installed");
  expect(text).toContain("on the computer pluxy runs on");
  expect(text).toContain("pluxy key rotate-management --show-key");
  expect(text).toContain("the old one stops working");
  expect(text).not.toContain("config file");
  expect(text).not.toContain("core");
  expect(part(m.root, "signin-viewer")).toBeUndefined();
});

test("a host that cannot tell whether management is refused, or says it is not, keeps the plain sign-in", async () => {
  for (const h of [host, viewer({ managementRefusal: async () => undefined })]) {
    const m = await mountIn(<SignIn host={h} onDone={() => {}} />);
    expect(m.text()).toContain("Sign in to pluxy");
    expect(m.text()).not.toContain("runs on another computer");
    expect(part(m.root, "signin-owner")).toBeUndefined();
    await m.unmount();
  }
});

test("when management is refused to this browser, the screen leads with how to use pluxy from here", async () => {
  const m = await mountIn(<SignIn host={viewer()} onDone={() => {}} />);
  const text = m.text();
  expect(text).toContain("This pluxy runs on another computer");
  expect(text).toContain("From this device you can use it in your coding tools.");
  expect(text).toContain("https://box.tail1234.ts.net");
  expect(text).toContain("Your tools also need a client key.");
  expect(text).toContain("Whoever runs pluxy can make one in pluxy on that computer.");
  expect(text).toContain("Managing pluxy is done on the computer it runs on.");
  expect(text).not.toContain("Tailscale");
  expect(text).not.toContain("Sign in to pluxy");

  const copy = all(m.root, "button").find((b) => b.attributes.some((a) => a.value.startsWith("Copy ")));
  expect(copy?.attributes.find((a) => a.name === "aria-label")?.value).toBe(
    "Copy https://box.tail1234.ts.net",
  );
});

test("the key form and the refusal text stay reachable, folded under a disclosure", async () => {
  const m = await mountIn(<SignIn host={viewer()} onDone={() => {}} />);
  const owner = part(m.root, "signin-owner");
  expect(owner?.localName).toBe("details");
  expect(owner?.attributes.some((a) => a.name === "open")).toBe(false);
  expect(owner?.textContent).toContain("I run pluxy on that computer");
  expect(owner?.textContent).toContain(REFUSAL);
  expect(owner && all(owner, "input").length).toBe(2);
  expect(owner?.textContent).toContain("Management key");
  expect(owner?.textContent).toContain("pluxy key rotate-management --show-key");
});

test("the disclosure starts open when the page has a reason to show the form", async () => {
  const m = await mountIn(<SignIn host={viewer()} onDone={() => {}} reason="The key was refused." />);
  const owner = part(m.root, "signin-owner");
  expect(owner?.attributes.some((a) => a.name === "open")).toBe(true);
  expect(owner?.textContent).toContain("The key was refused.");
  expect(owner?.textContent).not.toContain(REFUSAL);
});
