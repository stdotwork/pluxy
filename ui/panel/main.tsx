import { render } from "preact";
import { useEffect, useState } from "preact/hooks";
import { waitForStyles } from "../kit/later";
import { corePages, loadCorePages } from "../kit/pages/core";
import { prefsPrivacy } from "../kit/privacy";
import { Shell } from "../kit/shell";
import { ThemeState } from "../kit/theme/state";
import atelier from "../themes/atelier.json";
import defaultTheme from "../themes/default.json";
import midnight from "../themes/midnight.json";
import paper from "../themes/paper.json";
import terminal from "../themes/terminal.json";
import { browserHost, watchPref } from "./browserHost";
import { pageStyles } from "./pageStyles";
import { readSignInLink, signInReason } from "./signInLink";
import { panelStatus, type Reach, ReachWatch } from "./status";

const PAGES_AFTER_MS = 1_500;

if ("serviceWorker" in navigator) {
  void navigator.serviceWorker.register("/panel/offline.js").catch(() => {});
}

const reached = new ReachWatch();
const host = browserHost({ heard: reached.heard });
const signedIn = host.whenSignedIn();
waitForStyles(signedIn.then(() => pageStyles(document)));

const themes = new ThemeState(host, document, [defaultTheme, atelier, midnight, terminal, paper]);
const privacy = prefsPrivacy(host);
watchPref("privacy", (value) => privacy.adopt(value === "on"));

const url = new URL(location.href);
if (url.searchParams.has("safe")) {
  themes.setSafe(true);
  url.searchParams.delete("safe");
  history.replaceState(null, "", url);
}
const link = readSignInLink(location.hash);
if (url.searchParams.has("access")) {
  url.searchParams.delete("access");
  url.hash = "/settings/access";
  history.replaceState(null, "", url);
} else if (link.kind !== "none") history.replaceState(null, "", location.pathname + location.search);

function Panel(props: { signInReason?: string }) {
  const [reach, setReach] = useState<Reach>("unknown");
  useEffect(() => reached.watch(host, setReach), []);
  return (
    <Shell
      host={host}
      themes={themes}
      privacy={privacy}
      pages={corePages()}
      status={panelStatus(reach, location)}
      extensionPages
      safeAddress
      signInReason={props.signInReason}
    />
  );
}

signInReason(link, host).then((reason) => {
  render(<Panel signInReason={reason} />, document.body);
  signedIn.then(() => setTimeout(loadCorePages, PAGES_AFTER_MS));
});
