import { expect, type Page, test } from "@playwright/test";
import type { Account } from "../kit/api/accounts";
import { accountRow, goTo, openPanel, signIn, useCore } from "./support";

const core = useCore();

async function upload(page: Page, files: { name: string; mimeType: string; buffer: Buffer }[]) {
  const chooser = page.waitForEvent("filechooser");
  await page.getByRole("button", { name: "Choose files…", exact: true }).click();
  await (await chooser).setFiles(files);
}

const ids = async () =>
  (await core.mgmt<{ accounts: Account[] }>("GET", "/accounts")).body.accounts.map((a) => a.id).sort();

test("Import files… adds an auth file, and refuses one that is not JSON or is too large before sending", async ({
  page,
}) => {
  const before = await ids();
  const imports: string[] = [];
  page.on("request", (r) => {
    if (r.method() === "POST" && r.url().endsWith("/v0/management/accounts/import"))
      imports.push(r.postDataJSON().name);
  });
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Add an account");
  await expect(page.getByText("Import from CLIProxyAPI", { exact: true })).toBeVisible();
  await expect(
    page.getByText("Its sign-in files (.json), from its auth folder", { exact: true }),
  ).toBeVisible();

  const file = {
    type: "devin",
    session_token: "fake-devin-upload-token",
    user_name: "upload-user",
    proxy_url: "http://proxy.example:8080",
  };
  await upload(page, [
    { name: "devin-upload.json", mimeType: "application/json", buffer: Buffer.from(JSON.stringify(file)) },
  ]);
  const results = page.locator('[data-part="upload-results"]');
  await expect(results).toContainText("Added devin-upload (Devin)");
  await expect(results).not.toContainText("not supported yet");
  const added = (await core.mgmt<{ accounts: Account[] }>("GET", "/accounts")).body.accounts.find(
    (a) => a.id === "devin-upload",
  );
  expect(added).toMatchObject({
    source: "login",
    extension: "pluxy/devin",
    kind: "api_key",
    label: "upload-user",
    proxy_url: "http://proxy.example:8080",
  });

  await upload(page, [
    { name: "notes.txt", mimeType: "text/plain", buffer: Buffer.from("not an auth file") },
    { name: "huge.json", mimeType: "application/json", buffer: Buffer.alloc(2 << 20, 32) },
    { name: "broken.json", mimeType: "application/json", buffer: Buffer.from("{not json") },
  ]);
  await expect(results).toContainText("Choose .json files.");
  await expect(results).toContainText("huge.json is larger than 1 MB.");
  await expect(results).toContainText("Not added: not a JSON object");
  expect(imports).toEqual(["devin-upload.json", "broken.json"]);
  expect(await ids()).toEqual([...before, "devin-upload"].sort());

  await goTo(page, "Accounts");
  await expect(accountRow(page, "devin-upload")).toContainText("upload-user");
});
