import { afterEach, expect, test } from "bun:test";
import { act } from "preact/test-utils";
import { api } from "../kit/api";
import type { Host, Method, Reply } from "../kit/host";
import { aliasHref, modelsByAccount, NoServeHelp } from "../kit/pages/requestNoServe";
import { type Kit, KitContext } from "../kit/ui";
import { all, type FakeNode, mountIn, restoreDom, settle } from "./fakeDom";

afterEach(restoreDom);

const model = (id: string, accounts: string[]) => ({ id, upstream: id, extension: "x/y", accounts });

async function mount(models: Reply<unknown> | (() => Reply<unknown>), editable = (_: string) => true) {
  const host: Host = {
    call: async <T,>(_m: Method, path: string) => {
      if (path !== "/models") return { status: 404 };
      return (typeof models === "function" ? models() : models) as Reply<T>;
    },
    signedIn: () => true,
    signIn: async () => undefined,
    signOut: () => {},
    prefs: { get: () => null, set: () => {} },
    features: new Set(),
    address: "http://127.0.0.1:8317",
  };
  const kit = { host, api: api(host), unauthorized: () => {}, extensionsChanged: () => {} } as Kit;
  const m = await mountIn(
    <KitContext.Provider value={kit}>
      <NoServeHelp
        model="claude-opus-5-5"
        name={(a) => `name of ${a}`}
        idOf={(a) => `id-${a}`}
        editable={editable}
      />
    </KitContext.Provider>,
  );
  await settle();
  return m;
}

const href = (node: FakeNode) => node.attributes.find((a) => a.name === "href")?.value;
const links = (root: FakeNode) =>
  all(root, "a").map((a) => [
    a.attributes.find((attr) => attr.name === "aria-label")?.value ?? a.textContent,
    href(a),
  ]);

test("the models are grouped by the accounts that serve them, in the order accounts first appear", () => {
  expect(modelsByAccount([model("m1", ["a", "b"]), model("m2", ["b"]), model("m3", ["c", "a"])])).toEqual([
    { account: "a", models: ["m1", "m3"] },
    { account: "b", models: ["m1", "m2"] },
    { account: "c", models: ["m3"] },
  ]);
});

test("the alias link names the account's page and the model the tool asked for, encoded", () => {
  expect(aliasHref("acc one", "claude-opus-5-5")).toBe("#/accounts/acc%20one?alias=claude-opus-5-5");
  expect(aliasHref("a", "gpt 6/sol")).toBe("#/accounts/a?alias=gpt%206%2Fsol");
});

test("it lists each account's models and says both fixes, with a link per account to its alias form", async () => {
  const m = await mount({
    status: 200,
    body: { models: [model("fake-gpt-1", ["a", "b"]), model("fake-gpt-mini", ["a"])] },
  });
  expect(m.text()).toContain("These accounts serve:");
  expect(all(m.root, "li").map((item) => all(item, "span").map((part) => part.textContent))).toEqual([
    ["name of a", "Add an alias", "fake-gpt-1, fake-gpt-mini"],
    ["name of b", "Add an alias", "fake-gpt-1"],
  ]);
  expect(all(m.root, "a").map((link) => link.textContent)).toEqual(["Add an alias", "Add an alias", "Tools"]);
  expect(m.text()).toContain("set the tool's model to one of these (Tools has the text for each tool)");
  expect(m.text()).toContain("an alias makes claude-opus-5-5 go to one of that account's models.");
  expect(links(m.root)).toEqual([
    ["Add an alias on name of a", "#/accounts/id-a?alias=claude-opus-5-5"],
    ["Add an alias on name of b", "#/accounts/id-b?alias=claude-opus-5-5"],
    ["Tools", "#/tools"],
  ]);
});

test("an account set in the settings file links to its page, which says where to change it", async () => {
  const m = await mount({ status: 200, body: { models: [model("fake-gpt-1", ["a"])] } }, () => false);
  expect(links(m.root)).toEqual([
    ["Open name of a", "#/accounts/id-a"],
    ["Tools", "#/tools"],
  ]);
});

test("with no model served it says to add an account", async () => {
  const none = await mount({ status: 200, body: { models: [] } });
  expect(none.text()).toContain("pluxy serves no models yet.");
  expect(links(none.root)).toEqual([["Add an account", "#/add-account"]]);
});

test("an unreadable model list can be retried before recommending models", async () => {
  let reply: Reply<unknown> = { status: 502, error: { code: "bad_gateway", message: "models unavailable" } };
  const m = await mount(() => reply);
  expect(m.text()).not.toContain("one of these");
  expect(m.text()).toContain("models unavailable");
  expect(m.text()).not.toContain("These accounts serve:");
  expect(m.text()).toContain("add a model alias to an account");
  expect(links(m.root)).toEqual([["Tools", "#/tools"]]);
  reply = { status: 200, body: { models: [model("fake-gpt-1", ["a"])] } };
  const retry = all(m.root, "button").find((b) => b.textContent === "Try again");
  if (!retry) throw new Error("missing retry");
  await act(async () => {
    retry.dispatchEvent(new Event("click"));
  });
  await settle();
  expect(m.text()).not.toContain("models unavailable");
  expect(m.text()).toContain("fake-gpt-1");
  expect(m.text()).toContain("one of these");
});
