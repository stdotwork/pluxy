import type { PageDef } from "../shell";
import { type AboutOptions, aboutPage } from "./about";
import { accessPage } from "./access";
import { accountPage } from "./account";
import { accountsPage } from "./accounts";
import { addAccountPage } from "./addAccount";
import { anotherToolPage } from "./anotherTool";
import { configPage } from "./config";
import { devicesPage } from "./devices";
import { extensionPage } from "./extension";
import { extensionsPage } from "./extensions";
import { failedRequestsPage } from "./failedRequests";
import { type GeneralOptions, generalPage } from "./general";
import { homePage } from "./home";
import { loggingPage } from "./logging";
import { logsPage } from "./logs";
import { modelsPage } from "./models";
import { networkPage } from "./network";
import { type RemoteAccessOptions, remoteAccessPage } from "./remoteAccess";
import { requestsPage } from "./requests";
import { routingPage } from "./routing";
import { routingRulesPage } from "./routingRulesPage";
import { type SetupOptions, setupPage } from "./setup";
import { themesPage } from "./themes";
import { type ToolPageOptions, toolPage } from "./tool";
import { type ToolsOptions, toolsPage } from "./tools";
import { updatesPage } from "./updates";
import { usageTabPage } from "./usage";

export interface CorePageOptions {
  about?: AboutOptions;
  general?: GeneralOptions;
  setup?: SetupOptions;
  tools?: ToolsOptions;
  tool?: ToolPageOptions;
  remoteAccess?: RemoteAccessOptions;
}

export const corePages = (options?: CorePageOptions): PageDef[] => [
  homePage(),
  accountsPage(),
  accountPage(),
  addAccountPage(),
  routingPage(),
  routingRulesPage(),
  requestsPage(),
  usageTabPage(),
  toolsPage(options?.tools),
  anotherToolPage(),
  toolPage(options?.tool),
  generalPage(options?.general),
  themesPage(),
  networkPage(),
  remoteAccessPage(options?.remoteAccess),
  accessPage(),
  devicesPage(),
  loggingPage(),
  updatesPage(),
  modelsPage(),
  aboutPage(options?.about),
  configPage(),
  extensionsPage(),
  extensionPage(),
  logsPage(),
  failedRequestsPage(),
  setupPage(options?.setup),
];
