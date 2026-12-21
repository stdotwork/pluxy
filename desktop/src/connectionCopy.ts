import { isLoopbackHost } from "../../ui/kit/loopback";
import type { Connection, Mode } from "./host";

export const FIRST = {
  heading: "Where should pluxy run?",
  lead: "pluxy is a small program that connects your coding tools to your AI accounts. Pick where it runs.",
  recommended: "Most people pick this",
  here: {
    title: "On this computer",
    about:
      "The app can run its own copy of pluxy. If it has none, install pluxy separately and connect to it.",
  },
  there: {
    title: "On another computer",
    about: "pluxy already runs on a server or another computer, and this app connects to it.",
  },
  device: {
    title: "On this computer, as a device of my home",
    about:
      "Another computer of yours runs pluxy as your home and keeps the sign-ins. pluxy runs here too and uses them.",
  },
  steps: "Setup steps",
  rail: ["Where it runs", "Found", "Install", "Accounts", "Tools", "Done"],
  later: "You can change this later in Settings, under Where pluxy runs.",
  startingHeading: "Setting up pluxy on this computer…",
  startingAbout: "Once pluxy starts, it looks for your coding tools.",
  startingAboutDevice: "This takes a few seconds the first time. Next, pluxy looks for your home.",
  damaged: "The app could not read its saved settings, so it is starting fresh.",
};

export const FORM = {
  address: "Address",
  lookTailscale: "Look on my Tailscale network",
  lookingTailscale: "Looking…",
  foundTailscale: "Found on your Tailscale network. Choose one to fill in its address:",
  foundNone: "No pluxy you can manage was found on your Tailscale network.",
  lookFailed: "Could not look on the Tailscale network.",
  useWay: "{name}, {url}",
  certificate: "It uses a certificate I made myself",
  certificateFile: "Certificate authority file",
  certificateHint:
    "The file of the certificate authority that signed its certificate, often ca.pem, or rootCA.pem if mkcert made it. Not the certificate pluxy itself uses.",
  choose: "Choose…",
  connect: "Connect",
  connected: "Connected",
  waiting: "Waiting for the key…",
  note: "Next, a small window asks for its management key. pluxy shows it once, in the terminal where it first starts. If you no longer have it, run pluxy key rotate-management --show-key on the computer pluxy runs on: it makes a new one and shows it once.",
  noteHere:
    "The app signs in by itself when this is the pluxy in pluxy's home folder or the one its background service runs. Otherwise a small window asks for its management key: pluxy key rotate-management --show-key on this computer makes a new one and shows it once.",
};

export const HINT = {
  empty: "Such as https://pluxy.example, a Tailscale address, or http://127.0.0.1:7589 on this computer.",
  local: "On this computer. It runs on its own; the app only connects to it.",
  remote: "On another computer, over https.",
  remoteWithCertificate: "Over https, trusting that certificate authority file.",
  plainHttp:
    "On another computer, over plain http. Unless Tailscale carries it, the key window warns that others on the network could read what is sent, and asks whether you trust this network.",
  notAnAddress: "Start with https:// or http://, then the computer's name or number.",
};

export interface AddressKind {
  ok: boolean;
  mode?: Extract<Mode, "local" | "remote">;
  hint: string;
}

export function addressKind(text: string, certificateFile?: string): AddressKind {
  const value = text.trim();
  if (!value) return { ok: false, hint: HINT.empty };
  let url: URL;
  try {
    url = new URL(value);
  } catch {
    return { ok: false, hint: HINT.notAnAddress };
  }
  if (url.protocol !== "http:" && url.protocol !== "https:") return { ok: false, hint: HINT.notAnAddress };
  const onThisComputer = isLoopbackHost(url.hostname);
  if (url.protocol === "https:" && certificateFile?.trim())
    return { ok: true, mode: "remote", hint: HINT.remoteWithCertificate };
  if (onThisComputer) return { ok: true, mode: "local", hint: HINT.local };
  if (url.protocol === "https:") return { ok: true, mode: "remote", hint: HINT.remote };
  return { ok: true, mode: "remote", hint: HINT.plainHttp };
}

const TLS = "TLS verification or handshake failed; check the certificate authority";

const NO_ANSWER: Record<string, string> = {
  [TLS]:
    'Its certificate could not be checked. If you made it yourself, open "It uses a certificate I made myself" and give the file of the certificate authority that signed it.',
  "The connection to pluxy timed out.": "It did not answer in time.",
  "The host name could not be resolved.": "Its name could not be found.",
  "The connection to pluxy failed (I/O).": "The connection to it failed.",
  "The reply from pluxy was not a valid HTTP response.": "Something answered, but not as pluxy does.",
  "Could not reach pluxy, or could not read its reply.": "It could not be reached.",
  "No pluxy answered at this address.": "No pluxy answered at this address.",
};

const REFUSED_KEY = "That pluxy refused the key. Check it and try again.";

const CERTIFICATE_REFUSED =
  "Its certificate could not be checked with that file. Give the file of the certificate authority that signed it, not the certificate pluxy itself uses. If its certificate signed itself, the app may not be able to check it: then use its Tailscale address, or its http:// address on a network you trust.";

export const noAnswer = (error?: string) => !!error && Object.hasOwn(NO_ANSWER, error);

export const keyRefused = (error?: string) => error === "This management key was not accepted.";

export function plainReason(error: string | undefined, certificateFile?: string): string | undefined {
  if (!error) return undefined;
  if (keyRefused(error)) return REFUSED_KEY;
  if (error === TLS && certificateFile) return CERTIFICATE_REFUSED;
  if (noAnswer(error)) return NO_ANSWER[error];
  if (error === "native key entry is already open") return "The key window is already open.";
  if (error === "the app is quitting") return "The app is quitting.";
  const prefix = "certificate authority ";
  if (error.startsWith(prefix)) {
    const rest = error.slice(prefix.length);
    const at = rest.lastIndexOf(": ");
    if (at > 0) return `The certificate authority file ${rest.slice(0, at)} could not be read.`;
  }
  if (certificateFile && error.startsWith(`${certificateFile}: `))
    return `The certificate authority file ${certificateFile} could not be read.`;
  return undefined;
}

export const plainError = (error: string | undefined, certificateFile?: string) =>
  plainReason(error, certificateFile) ?? error;

export function hostOf(address?: string): string | undefined {
  try {
    return address ? new URL(address).host : undefined;
  } catch {
    return undefined;
  }
}

export const PANE = {
  stopped: "pluxy is stopped",
  stoppedFromTray: "It was stopped from the tray.",
  notStarted: "The app is set not to start it when it opens.",
  stoppedWithError: "pluxy stopped with an error",
  restarting: "pluxy stopped with an error. The app is starting it again.",
  paused: "pluxy kept stopping, so the app stopped restarting it",
  missing: "No pluxy is installed",
  needsProgram: "The app has no pluxy program to start",
  installProgram:
    "To run it here, install pluxy separately. Follow docs/install.md in stdotwork/pluxy on GitHub, then run “pluxy serve” in a terminal.",
  connectProgram:
    "If pluxy is already running here or on another computer, connect with its address and management key.",
  missingWithProgram: "There is a pluxy program at {path}. The app can copy it in and run it.",
  missingWithoutProgram: "This copy of the app has no pluxy to start.",
  signedOutHere: "Not signed in to pluxy on this computer",
  signedOut: "Not signed in to pluxy at {host}",
  signedOutAbout: "The app needs its management key.",
  silentHere: "pluxy on this computer is not answering",
  silent: "pluxy at {host} is not answering",
  cannotHere: "Cannot connect to pluxy on this computer",
  cannot: "Cannot connect to pluxy at {host}",
  managedSilent: "pluxy is not answering",
  keyring: "Waiting for this computer's keyring…",
  keyringAbout:
    "The app keeps management keys there. If the keyring asks you to unlock it, answer it: the app goes on by itself.",
  safeMode: "Safe mode is on: add-ons are paused.",
  openAddOns: "Open Add-ons",
  details: "Details",
};

export type Act = "start" | "start-now" | "restart" | "adopt" | "key" | "connect" | "where";

export const ACTIONS: Record<Act, { label: string; busy?: string }> = {
  start: { label: "Start pluxy", busy: "Starting…" },
  "start-now": { label: "Start now", busy: "Starting…" },
  restart: { label: "Restart pluxy", busy: "Restarting…" },
  adopt: { label: "Use this program", busy: "Answer the confirmation window…" },
  key: { label: "Enter management key", busy: "Waiting for the key…" },
  connect: { label: "Connect to a pluxy that is already running" },
  where: { label: "Change where pluxy runs" },
};

export type Tone = "neutral" | "warn" | "danger";

export interface Pane {
  key:
    | "stopped"
    | "stopped-with-error"
    | "restarting"
    | "paused"
    | "missing"
    | "not-answering-managed"
    | "signed-out"
    | "not-answering"
    | "cannot-connect"
    | "keyring";
  tone: Tone;
  heading: string;
  about?: string;
  lines: string[];
  mono?: string;
  details?: string;
  primary?: Act;
  secondary?: Act;
  working?: boolean;
}

const fill = (text: string, values: Record<string, string>) =>
  text.replace(/\{(\w+)\}/g, (m, name: string) =>
    Object.hasOwn(values, name) ? (values[name] as string) : m,
  );

export function whereLine(version?: string): string | undefined {
  return version ? `On this computer, version ${version}.` : undefined;
}

const NO_PLUXY = "No core is installed yet";

function missingProblem(c: Connection): string | undefined {
  const detail = c.core?.detail ?? c.error;
  return detail && !detail.startsWith(NO_PLUXY) ? detail : undefined;
}

export function needsSeparateProgram(c: Connection): boolean {
  return (
    c.mode === "managed" &&
    c.core?.state === "missing" &&
    !c.core.adopt &&
    !c.core_source &&
    !missingProblem(c)
  );
}

export function paneOf(c: Connection): Pane | undefined {
  if (!c.mode) return undefined;
  if (c.keyring_pending)
    return {
      key: "keyring",
      tone: "neutral",
      heading: PANE.keyring,
      lines: [PANE.keyringAbout],
      working: true,
    };
  if (c.target && c.signed_in) return undefined;
  if (c.mode === "managed") return managedPane(c);
  return connectedPane(c);
}

function managedPane(c: Connection): Pane {
  const core = c.core;
  const version = core?.version;
  const detail = core?.detail ?? c.error;
  if (!core || core.state === "missing") {
    const program = core?.adopt;
    const other = missingProblem(c);
    const needsProgram = needsSeparateProgram(c);
    return program
      ? {
          key: "missing",
          tone: "neutral",
          heading: PANE.missing,
          lines: [PANE.missingWithProgram],
          mono: program,
          details: other,
          primary: "adopt",
          secondary: "where",
        }
      : {
          key: "missing",
          tone: "neutral",
          heading: needsProgram ? PANE.needsProgram : PANE.missing,
          lines: needsProgram ? [PANE.installProgram, PANE.connectProgram] : [PANE.missingWithoutProgram],
          details: other,
          primary: "connect",
        };
  }
  const about = whereLine(version);
  if (core.state === "recovering")
    return {
      key: "restarting",
      tone: "warn",
      heading: PANE.restarting,
      about,
      lines: [],
      details: detail,
      primary: "start-now",
      secondary: "where",
      working: true,
    };
  if (core.state === "paused")
    return {
      key: "paused",
      tone: "danger",
      heading: PANE.paused,
      about,
      lines: [],
      details: detail,
      primary: "start",
      secondary: "where",
    };
  if (core.state === "stopped") {
    if (detail)
      return {
        key: "stopped-with-error",
        tone: "danger",
        heading: PANE.stoppedWithError,
        about,
        lines: [],
        details: detail,
        primary: "start",
        secondary: "where",
      };
    const why =
      core.stop_reason === "stopped_by_user"
        ? [PANE.stoppedFromTray]
        : core.stop_reason === "not_started"
          ? [PANE.notStarted]
          : [];
    return {
      key: "stopped",
      tone: "neutral",
      heading: PANE.stopped,
      about,
      lines: why,
      primary: "start",
      secondary: "where",
    };
  }
  return {
    key: "not-answering-managed",
    tone: "danger",
    heading: PANE.managedSilent,
    about,
    lines: [],
    details: detail,
    primary: "restart",
    secondary: "where",
  };
}

function connectedPane(c: Connection): Pane {
  const here = c.mode === "local";
  const address = c.target ?? c.url;
  const host = hostOf(address);
  const named = (onThisComputer: string, atHost: string, bare: string) =>
    here ? onThisComputer : host ? fill(atHost, { host }) : bare;
  const reason = plainReason(c.error, c.ca_file);
  const raw = c.error && reason === undefined ? c.error : undefined;
  if (!c.target) {
    return {
      key: "cannot-connect",
      tone: "danger",
      heading: named(PANE.cannotHere, PANE.cannot, "Cannot connect to pluxy"),
      lines: reason ? [reason] : [],
      mono: address,
      details: raw,
      primary: "where",
    };
  }
  if (noAnswer(c.error))
    return {
      key: "not-answering",
      tone: "danger",
      heading: named(PANE.silentHere, PANE.silent, "pluxy is not answering"),
      lines: reason ? [reason] : [],
      mono: address,
      primary: "key",
      secondary: "where",
    };
  return {
    key: "signed-out",
    tone: "warn",
    heading: named(PANE.signedOutHere, PANE.signedOut, "Not signed in to pluxy"),
    lines: [reason ?? PANE.signedOutAbout],
    mono: address,
    details: raw,
    primary: "key",
    secondary: "where",
  };
}

export const WHERE = {
  title: "Where pluxy runs",
  now: "Now",
  where: "Where",
  thereTitle: "Connect to a pluxy that is already running",
  thereAbout: "Enter the address of pluxy on this computer or another.",
  thisApp: "Starting pluxy",
  app: "This app",
  advanced: "Versions and advanced",
  runningHere: "Running on this computer",
  connectedTo: "Connected to {host}",
  connectedHere: "Connected to pluxy on this computer",
  copy: "Copy",
  copied: "Copied",
  runsManaged: "This app runs pluxy and stops it when you quit the app.",
  runsInBackground: "pluxy runs in the background and keeps running when you quit the app.",
  runsLocal: "It runs on its own; the app only connects to it.",
  runsRemote: "Over https.",
  runsRemoteWithCertificate: "Over https, trusting your certificate authority file.",
  runsTailscale: "Only over Tailscale, which encrypts the connection.",
  runsTailscaleOff: "Only over Tailscale: nothing is sent unless Tailscale is on and reaches it.",
  runsPlainHttp: "Over plain http, on a network you said you trust.",
  signOut: "Sign out",
  openPanel: "Open in browser",
  openingPanel: "Opening…",
  switchHere: "Switch to this computer",
  switching: "Switching…",
  leaves: "Switching stops using {host}. Tools set up for it stop getting answers until you switch back.",
  leavesManaged: "Switching stops the pluxy this app runs.",
  leavesBackground:
    "Switching stops the pluxy this app runs and takes it out of the background, so it no longer starts with the computer.",
};

export function stateHeading(c: Connection): string {
  const pane = paneOf(c);
  if (pane) return pane.heading;
  if (c.mode === "managed") return WHERE.runningHere;
  if (c.mode === "local") return WHERE.connectedHere;
  return fill(WHERE.connectedTo, { host: hostOf(c.target ?? c.url) ?? "another computer" });
}

const inBackground = (c: Connection) => c.mode === "managed" && c.core?.background === true;

export const quitStops = (c: Connection) => c.mode === "managed" && !inBackground(c);

export function whoRuns(c: Connection): string | undefined {
  if (needsSeparateProgram(c)) return undefined;
  if (inBackground(c)) return WHERE.runsInBackground;
  if (c.mode === "managed") return WHERE.runsManaged;
  if (c.mode === "local") return WHERE.runsLocal;
  if (c.mode === "remote") {
    if (c.link === "tailscale") return WHERE.runsTailscale;
    if (c.link === "tailscale_off") return WHERE.runsTailscaleOff;
    if (c.link === "plain") return WHERE.runsPlainHttp;
    return c.ca_file ? WHERE.runsRemoteWithCertificate : WHERE.runsRemote;
  }
  return undefined;
}

export function leaves(c: Connection): string | undefined {
  if (needsSeparateProgram(c)) return undefined;
  if (inBackground(c)) return WHERE.leavesBackground;
  if (c.mode === "managed") return WHERE.leavesManaged;
  const host = hostOf(c.target ?? c.url);
  return host ? fill(WHERE.leaves, { host }) : undefined;
}

export { fill };
