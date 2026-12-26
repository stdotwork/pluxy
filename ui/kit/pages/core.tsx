import type { PageDef } from "../destinations";
import { type Later, later, loadQuietly, shownLater } from "../later";
import { overlays } from "../shell";
import type { AboutOptions } from "./about";
import type { GeneralOptions } from "./general";
import { HomePage } from "./home";
import type { AccessOptions } from "./remoteAccess";
import type { SetupOptions } from "./setup";
import { pageTitle } from "./titles";
import type { ToolPageOptions } from "./tool";
import type { ToolsOptions } from "./tools";

export interface CorePageOptions {
  about?: AboutOptions;
  general?: GeneralOptions;
  managedVersions?: string;
  setup?: SetupOptions;
  tools?: ToolsOptions;
  tool?: ToolPageOptions;
  access?: AccessOptions;
}

const accounts = later(() => import("./groups/accounts"));
const routing = later(() => import("./groups/routing"));
const activity = later(() => import("./groups/activity"));
const tools = later(() => import("./groups/tools"));
const devices = later(() => import("./groups/devices"));
const extensions = later(() => import("./groups/extensions"));
const settings = later(() => import("./groups/settings"));
const setup = later(() => import("./groups/setup"));

const EVERY_DAY: readonly Later<unknown>[] = [
  overlays,
  accounts,
  activity,
  tools,
  settings,
  routing,
  devices,
  extensions,
];

export const loadCorePages = () => loadQuietly(EVERY_DAY);

export const corePages = (options?: CorePageOptions): PageDef[] => [
  { id: "home", title: pageTitle("home"), render: () => <HomePage /> },
  {
    id: "accounts",
    title: pageTitle("accounts"),
    label: pageTitle("allAccounts"),
    render: () => shownLater(accounts, (m) => m.AccountsPage, {}),
  },
  {
    id: "account",
    under: "accounts",
    title: pageTitle("account"),
    addresses: ["accounts/"],
    render: () => shownLater(accounts, (m) => m.AccountPage, {}),
  },
  {
    id: "add-account",
    under: "accounts",
    title: pageTitle("addAccount"),
    render: () => shownLater(accounts, (m) => m.AddAccountPage, { embedded: false }),
  },
  {
    id: "routing",
    title: pageTitle("routing"),
    label: pageTitle("routing"),
    render: () => shownLater(routing, (m) => m.RoutingPage, {}),
  },
  {
    id: "routing-rules",
    under: "accounts",
    title: pageTitle("routingRules"),
    render: () => shownLater(routing, (m) => m.RoutingRulesPage, {}),
  },
  {
    id: "requests",
    title: pageTitle("requests"),
    label: pageTitle("requests"),
    render: () => shownLater(activity, (m) => m.RequestsPage, {}),
  },
  {
    id: "usage",
    title: pageTitle("usage"),
    label: pageTitle("usage"),
    render: () => shownLater(activity, (m) => m.UsagePage, {}),
  },
  {
    id: "tools",
    title: pageTitle("tools"),
    render: () => shownLater(tools, (m) => m.ToolsPage, { options: options?.tools }),
  },
  {
    id: "another-tool",
    under: "tools",
    title: pageTitle("anotherTool"),
    addresses: ["tools/other"],
    render: () => shownLater(tools, (m) => m.AnotherToolPage, {}),
  },
  {
    id: "tool",
    under: "tools",
    title: pageTitle("tool"),
    addresses: ["tools/"],
    render: () => shownLater(tools, (m) => m.ToolPage, { options: options?.tool }),
  },
  {
    id: "settings",
    title: pageTitle("general"),
    render: () => shownLater(settings, (m) => m.GeneralPage, { options: options?.general }),
  },
  { id: "alerts", title: pageTitle("alerts"), render: () => shownLater(settings, (m) => m.AlertsPage, {}) },
  { id: "themes", title: pageTitle("themes"), render: () => shownLater(settings, (m) => m.ThemesPage, {}) },
  {
    id: "network",
    title: pageTitle("network"),
    render: () => shownLater(settings, (m) => m.NetworkPage, {}),
  },
  {
    id: "access",
    title: pageTitle("access"),
    render: () => shownLater(settings, (m) => m.AccessPage, { options: options?.access }),
  },
  { id: "devices", title: pageTitle("devices"), render: () => shownLater(devices, (m) => m.DevicesPage, {}) },
  {
    id: "logging",
    title: pageTitle("logging"),
    render: () => shownLater(settings, (m) => m.LoggingPage, {}),
  },
  {
    id: "updates",
    title: pageTitle("updates"),
    render: () => shownLater(settings, (m) => m.UpdatesPage, { managedVersions: options?.managedVersions }),
  },
  { id: "models", title: pageTitle("models"), render: () => shownLater(routing, (m) => m.ModelsPage, {}) },
  {
    id: "changed-settings",
    title: pageTitle("changedSettings"),
    render: () => shownLater(settings, (m) => m.ChangedSettingsPage, {}),
  },
  { id: "config", title: pageTitle("config"), render: () => shownLater(settings, (m) => m.ConfigPage, {}) },
  {
    id: "about",
    title: pageTitle("about"),
    render: () => shownLater(settings, (m) => m.AboutPage, { options: options?.about }),
  },
  {
    id: "extensions",
    title: pageTitle("extensions"),
    addresses: ["extensions/"],
    render: () => shownLater(extensions, (m) => m.ExtensionsPage, {}),
  },
  { id: "logs", title: pageTitle("logs"), render: () => shownLater(activity, (m) => m.LogsPage, {}) },
  {
    id: "failed-requests",
    title: pageTitle("failedRequests"),
    render: () => shownLater(activity, (m) => m.FailedRequestsPage, {}),
  },
  {
    id: "setup",
    title: pageTitle("setup"),
    render: () => shownLater(setup, (m) => m.SetupPage, { options: options?.setup }),
  },
];
