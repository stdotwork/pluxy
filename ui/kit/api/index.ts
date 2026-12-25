import type { Host, Reply } from "../host";
import { strings } from "../strings";
import { accountsApi } from "./accounts";
import { chainsApi } from "./chains";
import { configApi } from "./config";
import { devicesApi } from "./devices";
import { extensionsApi } from "./extensions";
import { loginsApi } from "./logins";
import { logsApi } from "./logs";
import { networkApi } from "./network";
import { outagesApi } from "./outages";
import { packagesApi } from "./packages";
import { piecesApi } from "./pieces";
import { quotaApi } from "./quota";
import { quotaSourceApi } from "./quotaSource";
import { requestsApi } from "./requests";
import { routeApi } from "./route";
import { settingsApi } from "./settings";
import { setupApi } from "./setup";
import { statusApi } from "./status";
import { systemApi } from "./system";
import { themesApi } from "./themes";
import { updateApi } from "./update";
import { usageApi } from "./usage";
import { usageEventsApi } from "./usageEvents";

export * from "./accounts";
export * from "./chains";
export * from "./config";
export * from "./devices";
export * from "./extensions";
export * from "./logins";
export * from "./logs";
export * from "./network";
export * from "./packages";
export * from "./pieces";
export * from "./quota";
export * from "./quotaSource";
export * from "./requests";
export * from "./route";
export * from "./settings";
export * from "./setup";
export * from "./status";
export * from "./system";
export * from "./themes";
export * from "./update";
export * from "./usage";
export * from "./usageEvents";

export const api = (host: Host) => ({
  ...logsApi(host),
  ...configApi(host),
  ...devicesApi(host),
  ...networkApi(host),
  ...statusApi(host),
  ...accountsApi(host),
  ...chainsApi(host),
  ...outagesApi(host),
  ...packagesApi(host),
  ...piecesApi(host),
  ...quotaApi(host),
  ...quotaSourceApi(host),
  ...requestsApi(host),
  ...routeApi(host),
  ...extensionsApi(host),
  ...loginsApi(host),
  ...settingsApi(host),
  ...setupApi(host),
  ...systemApi(host),
  ...themesApi(host),
  ...updateApi(host),
  ...usageApi(host),
  ...usageEventsApi(host),
});

export type Api = ReturnType<typeof api>;

const t = strings("api", {
  unreachable: "cannot reach pluxy; check that it is running and the address is right, then try again",
  answered: "pluxy returned HTTP {status}; check Logs and try again",
});

export function problem(r: Reply<unknown>): string | undefined {
  if (r.status >= 200 && r.status < 300) return undefined;
  if (r.status === 0) return r.error?.code === "timeout" ? r.error.message : t("unreachable");
  return r.error?.message ?? t("answered", { status: r.status });
}
