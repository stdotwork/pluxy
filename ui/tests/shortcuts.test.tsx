import { afterEach, expect, test } from "bun:test";
import { pageCommands, shortcutRows } from "../kit/commands";
import { buildNav } from "../kit/nav";
import { corePages } from "../kit/pages/core";
import { ShortcutsDialog } from "../kit/shortcuts";
import { all, mountIn, restoreDom } from "./fakeDom";

afterEach(restoreDom);

test("the dialog is named Keyboard shortcuts and lists each row with its keys, a G shortcut as two keys", async () => {
  const rows = shortcutRows(pageCommands(buildNav(corePages())), false);
  let closed = 0;
  const { root } = await mountIn(<ShortcutsDialog rows={rows} onClose={() => closed++} />);
  expect(root.textContent).toContain("Keyboard shortcuts");
  const lines = all(root, "dt").map((dt) => dt.textContent);
  expect(lines).toEqual(rows.map((r) => r.label));
  const requests = all(root, "div").find((d) => d.textContent.startsWith("Go to Requests"));
  expect(requests && all(requests, "kbd").map((k) => k.textContent)).toEqual(["G", "R"]);
  expect(requests?.textContent).toContain("then");
  const menu = all(root, "div").find((d) => d.textContent.startsWith("Search pluxy and run actions"));
  expect(menu?.textContent).not.toContain("then");
  expect(closed).toBe(0);
});
