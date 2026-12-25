import { strings } from "./strings";

const READS = {
  accounts: "accounts",
  accountModels: "the models of this account",
  appAccess: "what extensions may do on this computer",
  appExtensions: "extensions on this computer",
  backups: "backups",
  chains: "fallbacks",
  clientPaste: "the settings to paste",
  commands: "extension commands",
  configHistory: "earlier settings files",
  devices: "devices",
  environments: "environments",
  extensionCards: "extension cards",
  extensionViews: "extension pages",
  failed: "failed requests",
  failedFiles: "saved failed requests",
  keys: "API keys",
  latest: "the latest requests",
  launcher: "started programs",
  link: "the link to your home",
  log: "the log",
  loginMethods: "ways to sign in",
  models: "models",
  network: "network settings",
  packages: "extensions",
  pools: "model groups",
  quota: "quota",
  quotaKeys: "quota keys",
  quotaSource: "the quota source",
  registries: "extension lists",
  requests: "requests",
  route: "the route of a request",
  running: "running requests",
  secrets: "saved secrets",
  settings: "settings",
  settingsFile: "the settings file",
  setup: "coding tools",
  status: "pluxy's status",
  strategies: "routing strategies",
  terminals: "terminals",
  turns: "which account is next",
  updates: "updates",
  usage: "usage",
  version: "the app's version",
  week: "this week's usage",
} as const;

export type ReadName = keyof typeof READS;

export const readWord: (name: ReadName) => string = strings("reads", READS);

export const isReadName = (key: string): key is ReadName => Object.hasOwn(READS, key);
