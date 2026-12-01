import type { PieceShape } from "../api/pieces";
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

export interface Suggestion {
  id: string;
  title: string;
  line: string;
  shape: PieceShape;
}

export const SUGGESTIONS_SHOWN = 3;

const t = strings("extensions.suggest", {
  usageChart: "Usage chart",
  usageChartLine: "Requests and tokens per day, beside your quota.",
  quotaForecast: "Quota forecast",
  quotaForecastLine: "When each account runs out at the pace you use it.",
  quotaAlerts: "Quota alerts",
  quotaAlertsLine: "A notice before an account runs out, not after.",
  quotaHistory: "Quota history",
  quotaHistoryLine: "How this account's limits filled and reset over the last weeks.",
  modelCheck: "Model check",
  modelCheckLine: "Spots when the model that answers is not the one you asked for.",
  costByModel: "Cost by model",
  costByModelLine: "What each model costs you, from its published prices.",
  latency: "Latency",
  latencyLine: "How long each provider takes to start answering.",
  secretGuard: "Secret guard",
  secretGuardLine: "Removes API keys and tokens from requests before they leave this computer.",
  tokenSaver: "Token saver",
  tokenSaverLine: "Trims long tool output before it is sent.",
  quotaPacing: "Quota pacing",
  quotaPacingLine: "Spreads requests so each account lasts until its reset.",
  planWeights: "Plan weights",
  planWeightsLine: "Sends more requests to the accounts with bigger plans.",
  costAware: "Cost-aware",
  costAwareLine: "Prefers the account that costs least for each request.",
});

export function offlineSuggestions(slot: Slot): Suggestion[] {
  switch (slot) {
    case "home.card":
      return [
        { id: "quota-forecast", title: t("quotaForecast"), line: t("quotaForecastLine"), shape: "meters" },
        { id: "usage-chart", title: t("usageChart"), line: t("usageChartLine"), shape: "chart" },
        { id: "quota-alerts", title: t("quotaAlerts"), line: t("quotaAlertsLine"), shape: "list" },
      ];
    case "account.detail":
      return [
        { id: "quota-history", title: t("quotaHistory"), line: t("quotaHistoryLine"), shape: "chart" },
        { id: "model-check", title: t("modelCheck"), line: t("modelCheckLine"), shape: "list" },
      ];
    case "usage.chart":
      return [
        { id: "cost-by-model", title: t("costByModel"), line: t("costByModelLine"), shape: "chart" },
        { id: "latency", title: t("latency"), line: t("latencyLine"), shape: "chart" },
      ];
    case "request.detail":
      return [
        { id: "secret-guard", title: t("secretGuard"), line: t("secretGuardLine"), shape: "annotations" },
        { id: "token-saver", title: t("tokenSaver"), line: t("tokenSaverLine"), shape: "annotations" },
      ];
    case "routing.strategy":
      return [
        { id: "quota-pacing", title: t("quotaPacing"), line: t("quotaPacingLine"), shape: "list" },
        { id: "plan-weights", title: t("planWeights"), line: t("planWeightsLine"), shape: "list" },
        { id: "cost-aware", title: t("costAware"), line: t("costAwareLine"), shape: "list" },
      ];
    default:
      return [];
  }
}
