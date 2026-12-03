import type { PageDef } from "../shell";
import { accountPage } from "./account";
import { accountsPage } from "./accounts";
import { addAccountPage } from "./addAccount";
import { anotherToolPage } from "./anotherTool";
import { configPage } from "./config";
import { extensionPage } from "./extension";
import { extensionsPage } from "./extensions";
import { type GeneralOptions, generalPage } from "./general";
import { homePage } from "./home";
import { logsPage } from "./logs";
import { requestsPage } from "./requests";
import { routingPage } from "./routing";
import { type SetupOptions, setupPage } from "./setup";
import { systemPage } from "./system";
import { themesPage } from "./themes";
import { type ToolPageOptions, toolPage } from "./tool";
import { type ToolsOptions, toolsPage } from "./tools";
import { usageTabPage } from "./usage";

export interface CorePageOptions {
  general?: GeneralOptions;
  setup?: SetupOptions;
  tools?: ToolsOptions;
  tool?: ToolPageOptions;
}

export const corePages = (options?: CorePageOptions): PageDef[] => [
  homePage(),
  accountsPage(),
  accountPage(),
  addAccountPage(),
  routingPage(),
  requestsPage(),
  usageTabPage(),
  toolsPage(options?.tools),
  anotherToolPage(),
  toolPage(options?.tool),
  generalPage(options?.general),
  themesPage(),
  configPage(),
  extensionsPage(),
  extensionPage(),
  logsPage(),
  systemPage(),
  setupPage(options?.setup),
];
