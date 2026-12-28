import { expect, type Locator, type Page, test } from "@playwright/test";
import { openAccount as openAccountPage, openPanel, signIn, useCore } from "./support";

const core = useCore();
const id = "verify-alias";

interface ModelsReply {
  models: { id: string; names: string[] | null; excluded?: boolean }[];
}

async function addAccount(account = id) {
  const r = await core.mgmt<{ login: { id: string } }>("POST", "/accounts", {
    id: account,
    extension: "test/alpha",
    method: "api_key",
    input: { api_key: "verify-model-alias-ui-key", label: account },
  });
  expect(r.status).toBe(202);
  await expect
    .poll(
      async () =>
        (await core.mgmt<{ login: { state: string } }>("GET", `/logins/${r.body.login.id}`)).body.login.state,
    )
    .toBe("done");
}

async function openAccount(page: Page, account = id) {
  await openAccountPage(page, account);
  const main = page.getByRole("main");
  await main.locator('[data-part="account-more"] summary').click();
  await expect(main.locator('[data-part="account-more"]')).toHaveJSProperty("open", true);
  return main;
}

async function edit(page: Page, detail: Locator, account = id) {
  const saved = await core.mgmt<{ account: { settings_revision: string } }>("GET", `/accounts/${account}`);
  expect(saved.status).toBe(200);
  const revision = saved.body.account.settings_revision;
  expect(revision).toBeTruthy();
  await detail.getByRole("button", { name: "Edit settings", exact: true }).click();
  const form = page.getByRole("dialog", { name: `Edit ${account}`, exact: true });
  const aliases = form.getByRole("group", { name: "Account model aliases", exact: true });
  const models = form.getByRole("group", { name: "Models (models)", exact: true });
  const hidden = form.getByRole("group", { name: "Excluded models (excluded_models)", exact: true });
  return { form, aliases, models, hidden, revision };
}

async function names(model: string, account = id): Promise<string[] | null> {
  const r = await core.mgmt<ModelsReply>("GET", `/accounts/${account}/models`);
  expect(r.status).toBe(200);
  return r.body.models.find((m) => m.id === model)?.names ?? null;
}

test("an account model alias is saved, followed through GET /models, edited, and deleted", async ({
  page,
}) => {
  await addAccount();
  await openPanel(page, core);
  await signIn(page, core);
  let detail = await openAccount(page);

  let { form, aliases, revision } = await edit(page, detail);
  await aliases.getByRole("button", { name: "Add alias", exact: true }).click();
  await aliases.getByLabel("Model name", { exact: true }).fill("fake-model");
  await aliases.getByLabel("Alias", { exact: true }).fill("panel-alias");
  await aliases.getByLabel("Display name", { exact: true }).fill("Panel Alias");
  const added = page.waitForRequest((r) => r.method() === "PATCH" && r.url().endsWith(`/accounts/${id}`));
  await form.getByRole("button", { name: "Save", exact: true }).click();
  expect((await added).postDataJSON()).toEqual({
    settings_revision: revision,
    model_alias: [{ name: "fake-model", alias: "panel-alias", display_name: "Panel Alias" }],
  });
  await expect(form).toHaveCount(0);

  expect(await names("fake-model")).toEqual(["panel-alias"]);
  await expect(detail.locator('[data-part="account-settings"]')).toContainText("fake-model → panel-alias");
  const listed = detail.locator('[data-part="account-models"]');
  await expect(listed.getByRole("listitem").filter({ hasText: "panel-alias" })).toContainText(
    "uses fake-model",
  );

  await page.reload();
  detail = await openAccount(page);
  ({ form, aliases, revision } = await edit(page, detail));
  await expect(aliases.getByLabel("Model name", { exact: true })).toHaveValue("fake-model");
  await expect(aliases.getByLabel("Alias", { exact: true })).toHaveValue("panel-alias");
  await aliases.getByLabel("Alias", { exact: true }).fill("panel-alias-v2");
  const changed = page.waitForRequest((r) => r.method() === "PATCH" && r.url().endsWith(`/accounts/${id}`));
  await form.getByRole("button", { name: "Save", exact: true }).click();
  expect((await changed).postDataJSON()).toEqual({
    settings_revision: revision,
    model_alias: [{ name: "fake-model", alias: "panel-alias-v2", display_name: "Panel Alias" }],
  });
  await expect(form).toHaveCount(0);
  expect(await names("fake-model")).toEqual(["panel-alias-v2"]);

  ({ form, aliases, revision } = await edit(page, detail));
  await aliases.getByRole("button", { name: "Remove alias", exact: true }).click();
  const removed = page.waitForRequest((r) => r.method() === "PATCH" && r.url().endsWith(`/accounts/${id}`));
  await form.getByRole("button", { name: "Save", exact: true }).click();
  expect((await removed).postDataJSON()).toEqual({ settings_revision: revision, model_alias: null });
  await expect(form).toHaveCount(0);
  expect(await names("fake-model")).toEqual(["fake-model"]);
  await page.reload();
  detail = await openAccount(page);
  await expect(detail.locator('[data-part="account-settings"]')).not.toContainText("panel-alias-v2");
  await expect(detail.locator('[data-part="account-settings"]')).not.toContainText("fake-model →");
});

test("a pool, names shown in replies and hidden models are set in Edit settings and read back from core", async ({
  page,
}) => {
  const pool = "verify-pool";
  await addAccount(pool);
  await openPanel(page, core);
  await signIn(page, core);
  const detail = await openAccount(page, pool);
  const { form, models, hidden, revision } = await edit(page, detail, pool);

  await models.getByRole("button", { name: "Add model", exact: true }).click();
  await models.getByLabel("Model name", { exact: true }).fill("fake-model");
  await models.getByLabel("Alias (optional)", { exact: true }).fill("pooled");
  const pools = models.locator('[data-part="model-pools"]');
  await expect(pools).toContainText("uses fake-model");
  await pools.getByRole("button", { name: "Make pooled a pool", exact: true }).click();
  await expect(models.getByLabel("Model name", { exact: true }).nth(1)).toBeFocused();
  await models.getByLabel("Model name", { exact: true }).nth(1).fill("alpha-model");
  await expect(pools).toContainText("Pool of 2 models");
  await expect(pools).toContainText(
    "pluxy takes turns between them, and moves to the next when one fails before answering.",
  );
  for (const box of await models.getByLabel("Show this name in replies", { exact: true }).all())
    await box.check();

  await models.getByRole("button", { name: "Add model", exact: true }).click();
  await models.getByLabel("Model name", { exact: true }).nth(2).fill("alpha-model");
  await models.getByLabel("Alias (optional)", { exact: true }).nth(2).fill("pooled");
  await form.getByRole("button", { name: "Save", exact: true }).click();
  await expect(form.getByText("alpha-model is listed twice under pooled. Remove one of them.")).toBeVisible();
  await models.getByRole("button", { name: "Remove model", exact: true }).nth(2).click();

  await hidden.getByRole("button", { name: "Add a model to hide", exact: true }).click();
  await hidden.getByLabel("Hidden model pattern", { exact: true }).fill("POOL*");
  await expect(hidden.locator("summary").filter({ hasText: "matches 1 model" })).toBeVisible();
  await hidden.getByRole("button", { name: "Clear", exact: true }).click();
  await expect(hidden.getByLabel("Hidden model pattern", { exact: true })).toHaveCount(0);

  const saved = page.waitForRequest((r) => r.method() === "PATCH" && r.url().endsWith(`/accounts/${pool}`));
  await form.getByRole("button", { name: "Save", exact: true }).click();
  expect((await saved).postDataJSON()).toEqual({
    settings_revision: revision,
    models: [
      { name: "fake-model", alias: "pooled", force_mapping: true },
      { name: "alpha-model", alias: "pooled", force_mapping: true },
    ],
  });
  await expect(form).toHaveCount(0);

  const read = await core.mgmt<{ accounts: { id: string; models?: unknown }[] }>("GET", "/accounts");
  expect(read.body.accounts.find((a) => a.id === pool)?.models).toEqual([
    { name: "fake-model", alias: "pooled", force_mapping: true },
    { name: "alpha-model", alias: "pooled", force_mapping: true },
  ]);
  expect(await names("fake-model", pool)).toEqual(["pooled"]);
  expect(await names("alpha-model", pool)).toEqual(["pooled"]);
  await expect(detail.locator('[data-part="account-settings"]')).toContainText(
    "fake-model + alpha-model → pooled (pool, shown in replies)",
  );
  const listed = detail.locator('[data-part="account-models"]');
  await expect(listed.getByRole("listitem").filter({ hasText: "pooled" })).toContainText(
    "pool: fake-model, alpha-model",
  );
});
