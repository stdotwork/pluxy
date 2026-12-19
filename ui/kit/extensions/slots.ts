export const SLOTS = [
  "nav",
  "home.card",
  "account.glance",
  "account.detail",
  "usage.chart",
  "request.detail",
  "routing.strategy",
  "settings.section",
  "tools.connection",
  "palette",
  "extension.detail",
  "tray",
] as const;

export type Slot = (typeof SLOTS)[number];

export const SUGGESTIONS_SHOWN = 3;
