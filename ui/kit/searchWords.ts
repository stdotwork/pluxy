import type { Place } from "./nav";

export interface SettingWords {
  section?: string;
  view?: string;
  page?: string;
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
  devices: [
    "home",
    "link",
    "pair",
    "link a device",
    "linked devices",
    "home link",
    "unlink",
    "match phrase",
    "lend accounts",
    "computers",
    "join code",
    "network map",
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

export const VIEW_WORDS: Record<string, string[]> = {
  routing: [
    "routing",
    "account order",
    "order and fallback",
    "which account is used first",
    "priority",
    "failover",
    "fallback",
    "fallbacks",
    "fallback chain",
  ],
  "routing-rules": [
    "routing rules",
    "rules",
    "gateway policy",
    "disable cooling",
    "cooldown",
    "retry",
    "retries",
    "timeout",
  ],
  models: ["model list", "available models", "model names", "aliases"],
  "failed-requests": ["error request logs", "error logs", "errors", "trace"],
  logs: ["logs viewer", "log", "logs", "log file", "diagnostics", "troubleshoot"],
};

export const SECTION_WORDS: Record<string, string[]> = {
  general: ["preferences", "app preferences", "privacy"],
  themes: [
    "themes",
    "look",
    "colours",
    "colors",
    "skin",
    "custom css",
    "dark mode",
    "light mode",
    "vs code",
    "t3 code",
  ],
  access: [
    "client api keys",
    "api keys",
    "access keys",
    "access key",
    "manage keys",
    "management key",
    "remote management",
  ],
  logging: ["logging to file", "enable logging to file", "log file", "logging & diagnostics", "logs"],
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
  remote: ["tailscale", "tailnet", "share", "sharing", "other devices", "magicdns", "remote access"],
  updates: ["version management", "upgrade", "new version", "download"],
  about: ["version", "build", "commit", "licence", "license", "system", "health", "troubleshoot"],
};

export const SETTING_ROWS: SettingWords[] = [
  { section: "themes", title: "Appearance", keywords: ["light", "dark", "mode", "follow the system"] },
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
  {
    section: "themes",
    title: "Plan badges",
    keywords: ["plan", "tier", "badge", "pill", "subscription", "metal", "gold"],
  },
  { section: "themes", title: "Layout", keywords: ["frame", "navigation", "width", "sidebar", "rail"] },
  { section: "themes", title: "Density", keywords: ["compact", "roomy", "spacing"] },
  { section: "themes", title: "Custom CSS", keywords: ["css", "style", "stylesheet"] },
  {
    page: "routing",
    title: "Account order",
    keywords: ["priority", "order", "weight", "scheduling weight"],
  },
  {
    page: "routing",
    title: "How pluxy chooses",
    keywords: [
      "routing strategy",
      "round-robin",
      "round robin",
      "fill first",
      "take turns",
      "spread evenly",
      "load balance",
      "soonest reset",
      "most quota left",
      "least busy",
      "one then the next",
    ],
  },
  {
    page: "routing",
    title: "Keep a conversation on one account",
    keywords: ["session affinity", "sticky", "affinity"],
  },
  {
    page: "routing-rules",
    title: "Rest an account after it fails",
    keywords: ["cooldown", "cooling", "disable cooling", "pause an account when limited", "rest"],
  },
  {
    page: "routing-rules",
    title: "Extra rounds when every account fails",
    keywords: ["retry", "retries", "retry rounds", "request retry count", "failover"],
  },
  {
    page: "routing-rules",
    title: "Show tools when a limit resets",
    keywords: ["report usage limit on quota exhaustion", "quota reset", "limit resets"],
  },
  {
    page: "routing",
    title: "Fallbacks",
    keywords: [
      "fallback chains",
      "model fallback",
      "another model",
      "api key fallback",
      "paid credits",
      "when subscriptions run out",
    ],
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
    keywords: ["port", "host", "listen", "bind", "7589", "listening port"],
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
    page: "models",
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
    page: "models",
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
    page: "models",
    title: "Prefixed accounts answer only prefixed names",
    keywords: ["force model prefix", "prefix"],
  },
  {
    page: "models",
    title: "Estimate token counts",
    keywords: ["count tokens", "token count"],
  },
  {
    page: "models",
    title: "Models your tools can ask for",
    keywords: ["models", "model list", "available models", "model names", "aliases"],
  },
  {
    section: "updates",
    title: "This pluxy",
    keywords: ["update pluxy", "upgrade", "new version", "version", "roll back", "rollback", "self update"],
  },
  {
    section: "updates",
    title: "Check for new pluxy versions every day",
    keywords: ["update check", "updates", "new version", "release"],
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
    keywords: ["start at boot", "reboot", "on boot", "service", "systemd", "autostart"],
  },
];
