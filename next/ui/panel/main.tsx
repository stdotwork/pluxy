import { render } from "preact";
import { useEffect, useState } from "preact/hooks";
import { corePages } from "../kit/pages/core";
import { prefsPrivacy } from "../kit/privacy";
import { Shell } from "../kit/shell";
import { ThemeState } from "../kit/theme/state";
import defaultTheme from "../themes/default.json";
import paper from "../themes/paper.json";
import terminal from "../themes/terminal.json";
import { browserHost, watchPref } from "./browserHost";
import { DAMAGED_LINK, readSignInLink } from "./signInLink";
import { panelStatus, type Reach, ReachWatch } from "./status";

const reached = new ReachWatch();
const host = browserHost({ heard: reached.heard });
const themes = new ThemeState(host, document, [defaultTheme, terminal, paper]);
const privacy = prefsPrivacy(host);
watchPref("privacy", (value) => privacy.adopt(value === "on"));

const url = new URL(location.href);
if (url.searchParams.has("safe")) {
  themes.setSafe(true);
  url.searchParams.delete("safe");
  history.replaceState(null, "", url);
}
const link = readSignInLink(location.hash);
if (link.kind !== "none") history.replaceState(null, "", location.pathname + location.search);

async function signInReason(): Promise<string | undefined> {
  if (link.kind === "none") return undefined;
  if (link.kind === "damaged") return DAMAGED_LINK;
  return host.signInWithCode(link.code);
}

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

signInReason().then((reason) => render(<Panel signInReason={reason} />, document.body));
