export type Kind = "terminal" | "direct";
export type Lifetime = "detached" | "managed";

export const lifetimeFor = (kind: Kind, chosen: Lifetime): Lifetime =>
  kind === "direct" ? chosen : "detached";
