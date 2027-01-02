import { strings } from "../strings";
import type { Picked } from "./activity";

export const usageText = strings("usage.names", {
  provider: "Provider",
  model: "Model",
  account: "Account",
  key: "Tool",
  device: "Computer",
  noKey: "Extensions",
  thisPluxy: "This computer",
  noAccount: "No account took them",
  noProvider: "No provider took them",
  other: "Other",
  keyElsewhere: "A key not on this pluxy ({id})",
  keyUnread: "Key {id}",
  requests: "Requests",
  tokens: "Tokens",
  perUse: "Paid per use",
  inPlan: "Covered by plans",
  failed: "Failed",
  about: "≈ {amount}",
  onComputer: "{name} · {computer}",
  same: "No change",
  new: "New",
  up: "{percent}% up",
  down: "{percent}% down",
  times: "{times} times",
});

export const restName = (by: Picked, folded = 0): string => {
  if (folded > 0 || by === "model") return usageText("other");
  if (by === "key") return usageText("noKey");
  if (by === "device") return usageText("thisPluxy");
  return by === "provider" ? usageText("noProvider") : usageText("noAccount");
};
