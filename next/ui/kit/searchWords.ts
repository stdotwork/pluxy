import type { Place } from "./nav";

export interface SettingWords {
  section: string;
  view?: string;
  title: string;
  keywords: string[];
}

export const PLACE_WORDS: Record<Place, string[]> = {
  home: ["dashboard", "overview", "status", "quota management", "quota lookup", "glance"],
  accounts: [
    "auth files",
    "auth files management",
    "authentication files",
    "credentials",
    "quota management",
    "quota lookup",
    "subscriptions",
  ],
  usage: [
    "usage statistics",
    "statistics",
    "stats",
    "tokens",
    "cost",
    "estimated cost",
    "analysis",
    "price statistics",
  ],
  requests: ["request details", "request log", "activity", "history", "failures", "errors", "traffic"],
  tools: [
    "agent configuration",
    "quick configuration",
    "connect a tool",
    "coding tools",
    "clients",
    "claude code",
    "codex",
    "api base url",
    "endpoint",
  ],
  extensions: ["plugin store", "plugins", "local plugins", "add-ons", "marketplace", "providers"],
};

export const ADD_ACCOUNT_WORDS = [
  "oauth login",
  "oauth",
  "sign in",
  "login",
  "new account",
  "add api key",
  "ai providers",
  "upload file",
  "connect",
];

export const SECTION_WORDS: Record<string, string[]> = {
  general: ["preferences", "app preferences", "appearance", "privacy"],
  themes: ["look", "colours", "colors", "skin", "custom css"],
  routing: [
    "routing strategy",
    "gateway policy",
    "order and fallback",
    "round-robin",
    "round robin",
    "fill first",
    "session affinity",
    "disable cooling",
    "cooldown",
    "retry",
    "retries",
    "failover",
    "fallback",
  ],
  models: ["model list", "available models", "model names", "aliases"],
  access: [
    "client api keys",
    "api keys",
    "access keys",
    "access key",
    "manage keys",
    "management key",
    "remote management",
  ],
  logging: [
    "logging to file",
    "enable logging to file",
    "log file",
    "logging & diagnostics",
    "logs viewer",
    "logs",
  ],
  "config-file": ["config panel", "source", "config.yaml", "config.json", "yaml", "settings file"],
  network: ["remote management", "external access", "other computers", "network", "listen", "port"],
  connection: [
    "where pluxy runs",
    "remote core",
    "switch core",
    "cpa target",
    "external cpa",
    "this computer",
  ],
  updates: ["version management", "upgrade", "new version", "download"],
  about: ["version", "build", "commit", "licence", "license", "system", "health", "troubleshoot"],
};

export const SETTING_ROWS: SettingWords[] = [
  { section: "general", title: "Appearance", keywords: ["light", "dark", "mode", "follow the system"] },
  {
    section: "general",
    title: "Hide names",
    keywords: ["privacy", "mask", "e-mail", "email", "screen share", "streaming", "names hidden"],
  },
  {
    section: "general",
    title: "Suggest extensions",
    keywords: ["hide suggestions", "show suggestions", "suggested extensions", "greyed cards"],
  },
  { section: "general", title: "Sign out", keywords: ["log out", "logout", "forget key"] },
  {
    section: "general",
    title: "Run setup again",
    keywords: ["setup", "guided setup", "wizard", "quick start", "onboarding", "beginner mode"],
  },
  { section: "themes", title: "Theme", keywords: ["theme", "dark", "colours"] },
  { section: "themes", title: "Layout", keywords: ["frame", "navigation", "width", "sidebar", "rail"] },
  { section: "themes", title: "Density", keywords: ["compact", "roomy", "spacing"] },
  { section: "themes", title: "Custom CSS", keywords: ["css", "style", "stylesheet"] },
  {
    section: "routing",
    title: "Account order",
    keywords: [
      "priority",
      "order",
      "routing strategy",
      "weight",
      "weighted round-robin",
      "scheduling weight",
    ],
  },
  {
    section: "routing",
    view: "rules",
    title: "How a group shares requests",
    keywords: ["routing strategy", "round-robin", "round robin", "fill first", "take turns", "least busy"],
  },
  {
    section: "routing",
    view: "rules",
    title: "Keep a conversation on one account",
    keywords: ["session affinity", "sticky", "affinity"],
  },
  {
    section: "routing",
    view: "rules",
    title: "Subscriptions and API keys",
    keywords: ["mix", "api key fallback", "subscription only", "paid credits"],
  },
  {
    section: "routing",
    view: "rules",
    title: "Rest an account after it fails",
    keywords: ["cooldown", "cooling", "disable cooling", "pause an account when limited", "rest"],
  },
  {
    section: "routing",
    view: "rules",
    title: "Extra rounds when every account fails",
    keywords: ["retry", "retries", "retry rounds", "request retry count", "failover"],
  },
  {
    section: "routing",
    view: "rules",
    title: "Show tools when a limit resets",
    keywords: ["report usage limit on quota exhaustion", "quota reset", "limit resets"],
  },
  {
    section: "routing",
    title: "Fallbacks",
    keywords: ["fallback chains", "model fallback", "another model"],
  },
  {
    section: "access",
    title: "Keys for coding tools",
    keywords: ["client api keys", "api keys", "access key", "generate key"],
  },
  {
    section: "access",
    title: "Management key",
    keywords: ["management password", "admin key", "secret", "rotate key", "replace key"],
  },
  {
    section: "access",
    title: "Let other computers manage pluxy",
    keywords: ["remote management", "allow remote", "remote access"],
  },
  {
    section: "logging",
    title: "Write pluxy's log to a file",
    keywords: ["logging to file", "enable logging to file", "log file"],
  },
  { section: "logging", title: "Largest log size (MB)", keywords: ["log size", "rotation"] },
  { section: "logging", title: "Failed requests to keep", keywords: ["error request logs", "error logs"] },
  {
    section: "logging",
    title: "Keep a record of requests",
    keywords: ["usage statistics", "usage recording", "statistics", "record"],
  },
  {
    section: "logging",
    title: "Keep history for (days)",
    keywords: ["keep days", "history", "retention", "usage"],
  },
  { section: "logging", title: "Log every request", keywords: ["request log", "debug", "full log"] },
  {
    section: "network",
    title: "Open to other computers",
    keywords: ["allow lan", "lan", "local network", "0.0.0.0", "external access"],
  },
  {
    section: "network",
    title: "Address and port",
    keywords: ["port", "host", "listen", "bind", "8317", "listening port"],
  },
  {
    section: "network",
    title: "Addresses for other programs",
    keywords: [
      "base url",
      "endpoint",
      "api url",
      "api base url",
      "openai api",
      "anthropic api",
      "gemini api",
    ],
  },
  { section: "network", title: "Outbound proxy", keywords: ["proxy url", "socks5", "http proxy"] },
  {
    section: "network",
    title: "Use HTTPS",
    keywords: ["https", "tls", "ssl", "certificate"],
  },
  {
    section: "network",
    title: "Trusted proxies",
    keywords: ["trusted proxies", "x-forwarded-for", "nginx", "caddy", "reverse proxy"],
  },
  {
    section: "models",
    title: "Model names",
    keywords: [
      "model alias",
      "aliases",
      "oauth model alias",
      "rename model",
      "excluded models",
      "model disablement",
      "hide model",
      "disable model",
    ],
  },
  {
    section: "models",
    title: "Changes to requests",
    keywords: [
      "payload",
      "payload rules",
      "default rules",
      "override rules",
      "filter rules",
      "request body",
      "inject parameters",
    ],
  },
  {
    section: "models",
    title: "Prefixed accounts answer only prefixed names",
    keywords: ["force model prefix", "prefix"],
  },
  {
    section: "models",
    title: "Estimate token counts",
    keywords: ["count tokens", "token count"],
  },
  {
    section: "models",
    title: "Models your tools can ask for",
    keywords: ["models", "model list", "available models", "model names", "aliases"],
  },
  {
    section: "updates",
    title: "Check for updates every day",
    keywords: ["update check", "updates", "extensions"],
  },
  {
    section: "updates",
    title: "Install verified updates by themselves",
    keywords: ["auto update", "automatic updates", "extensions"],
  },
  {
    section: "updates",
    title: "Keep model prices and limits up to date",
    keywords: ["models.dev", "catalogue", "catalog", "model prices", "update model catalog"],
  },
  {
    section: "about",
    title: "Start with the computer",
    keywords: ["start at boot", "reboot", "on boot", "start on login", "service", "systemd", "autostart"],
  },
  {
    section: "logging",
    view: "log",
    title: "Failed requests",
    keywords: ["error request logs", "errors", "failed"],
  },
];
