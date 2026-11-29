import type { Host } from "../host";

export interface ServedModel {
  id: string;
  owned_by?: string;
  display_name?: string;
  description?: string;
  upstream: string;
  extension: string;
  accounts: string[];
}

export const systemApi = (host: Host) => ({
  servedModels: () => host.call<{ models: ServedModel[] }>("GET", "/models"),
});
