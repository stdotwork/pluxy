import { strings } from "../strings";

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

export type PieceShape = "stat" | "meters" | "list" | "chart";

export interface Suggestion {
  id: string;
  title: string;
  line: string;
  shape: PieceShape;
  package?: string;
}

export const SUGGESTIONS_SHOWN = 3;

const t = strings("extensions.suggest", {
  usageChart: "Usage chart",
  usageChartLine: "Requests and tokens per day, beside your quota.",
  quotaForecast: "Quota forecast",
  quotaForecastLine: "When each account runs out at the pace you use it.",
  quotaAlerts: "Quota alerts",
  quotaAlertsLine: "A notice before an account runs out, not after.",
});

export function offlineSuggestions(slot: Slot): Suggestion[] {
  switch (slot) {
    case "home.card":
      return [
        { id: "quota-forecast", title: t("quotaForecast"), line: t("quotaForecastLine"), shape: "meters" },
        { id: "usage-chart", title: t("usageChart"), line: t("usageChartLine"), shape: "chart" },
        { id: "quota-alerts", title: t("quotaAlerts"), line: t("quotaAlertsLine"), shape: "list" },
      ];
    default:
      return [];
  }
}
