import type { SetupClient } from "../api/setup";

export function toolState(client: Pick<SetupClient, "installed" | "state">, unchecked?: boolean): string {
  if (unchecked) return "unchecked";
  if (!client.installed) return "not_installed";
  return client.state;
}
