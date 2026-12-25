import type { ClientTest } from "../api";
import { strings } from "../strings";

const t = strings("toolFix", {
  auth: "{tool}'s key is not one pluxy accepts. Connect it again to give it a new one.",
  model: "No account serves {model}. Pick another model and connect again.",
  modelShort: "Pick another model and connect again.",
  busy: "Every account that serves {model} is busy or out of quota right now. Try again later.",
});

export function testFix(
  result: Pick<ClientTest, "status" | "model" | "error">,
  tool: string,
): string | undefined {
  if (result.status === 401 || result.status === 403) return t("auth", { tool });
  if (result.status === 404) {
    return result.error?.includes(result.model) ? t("modelShort") : t("model", { model: result.model });
  }
  if (result.status === 429 || result.status === 503) return t("busy", { model: result.model });
  return undefined;
}
