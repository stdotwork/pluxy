import type { Account, ClientTest, ServedModel, SetupClient, UsageEvent } from "../api";
import { checksSubscriptionQuota } from "./accountQuotaCheck";

export type Proof =
  | { phase: "waiting" }
  | { phase: "sending" }
  | {
      phase: "passed";
      own?: boolean;
      account?: string;
      accountName?: string;
      provider?: string;
      model?: string;
      ms: number;
      request?: string;
    }
  | { phase: "failed"; own?: boolean; status?: number; model?: string; message: string };

export const proofKey = (c: SetupClient) => JSON.stringify([c.id, c.key_id, c.model]);

export type Proofs = Readonly<Record<string, Proof>>;

export function needsOwnRequest(
  client: Pick<SetupClient, "model">,
  accounts: readonly Account[],
  models: readonly ServedModel[] | undefined,
): boolean {
  const subscriptions = new Set(accounts.filter(checksSubscriptionQuota).map((a) => a.id));
  if (subscriptions.size === 0) return false;
  const serving = models?.find((m) => m.id === client.model)?.accounts;
  return serving ? serving.some((id) => subscriptions.has(id)) : true;
}

export function proofOfTest(result: ClientTest): Proof {
  if (!result.ok)
    return { phase: "failed", status: result.status, model: result.model, message: result.error ?? "" };
  return {
    phase: "passed",
    account: result.account,
    accountName: result.account_name,
    provider: result.provider,
    model: result.served_model ?? result.model,
    ms: result.latency_ms,
    request: result.request_id,
  };
}

export function proofOfRequest(e: UsageEvent): Proof {
  if (e.failed)
    return { phase: "failed", own: true, status: e.status, model: e.model, message: e.error ?? "" };
  return {
    phase: "passed",
    own: true,
    account: e.account,
    accountName: e.account_name,
    provider: e.provider,
    model: e.served_model || e.upstream_model || e.model,
    ms: e.latency_ms,
    request: e.id,
  };
}

export function afterRequest(
  now: Proof | undefined,
  e: UsageEvent,
  configuredModel?: string,
): Proof | undefined {
  if (now?.phase === "sending") return now;
  if (configuredModel && e.model !== configuredModel) return now;
  if (now?.phase === "passed" && (now.request === e.id || (!configuredModel && e.failed))) return now;
  return proofOfRequest(e);
}

export type ProofSum = "none" | "sending" | "waiting" | "failed" | "passed";

export function sumOf(proofs: readonly (Proof | undefined)[]): ProofSum {
  if (proofs.length === 0) return "none";
  const has = (phase: Proof["phase"]) => proofs.some((p) => p?.phase === phase);
  if (has("sending")) return "sending";
  if (has("failed")) return "failed";
  return proofs.every((p) => p?.phase === "passed") ? "passed" : "waiting";
}
