import { originOf, type Secret } from "./clientPage";
import { nativeReply } from "./toolWords";

export function ownersOf(secrets: Secret[] | undefined, target: string | undefined): Map<string, string> {
  const here = originOf(target);
  const owners = new Map<string, string>();
  if (here === undefined) return owners;
  for (const s of secrets ?? []) {
    const k = s.client_key;
    const key = k?.key_id ?? k?.masked;
    if (!k || !key || !s.label || originOf(k.core?.origin) !== here) continue;
    owners.set(key, s.label);
  }
  return owners;
}

export async function readKeyOwners(target: string | undefined): Promise<Map<string, string>> {
  const r = await nativeReply<{ secrets?: Secret[] }>("vault_secrets").catch(() => undefined);
  return ownersOf(r?.body?.secrets, target);
}
