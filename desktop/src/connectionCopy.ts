import { isLoopbackHost } from "../../ui/kit/loopback";
import type { Privacy } from "../../ui/kit/privacy";
import { type Connection, type Mode, usable } from "./host";

export const FIRST = {
  heading: "Welcome to pluxy",
  lead: "pluxy keeps your AI subscriptions and API keys in one place. Claude Code, Codex and your other coding tools send their requests through it, and it picks an account that can answer.",
  recommended: "Recommended",
  here: {
    title: "Set up pluxy on this computer",
    about: "Next, add an AI account and connect your coding tools.",
  },
  have: {
    title: "I already use pluxy",
    about: "Connect to pluxy on this computer or another one.",
  },
  device: {
    title: "Use accounts from another computer",
    about: "Link this computer so your coding tools can share those accounts.",
  },
  there: {
    title: "Connect by address",
    about: "Manage pluxy without changing your coding tools.",
  },
  connectLead: "Enter the address where pluxy is running, such as localhost:7589 or my-server.",
  back: "Back",
  steps: "Setup steps",
  rail: ["Where it runs", "Accounts", "Tools", "Done"],
  startingHeading: "Setting up pluxy on this computer…",
  damaged: "The app could not read its saved settings, so it is starting fresh.",
};

export const FORM = {
  address: "Address",
  lookTailscale: "Look on my Tailscale network",
  lookingTailscale: "Looking…",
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
  waiting: "Connecting…",
  note: "Next, a window asks for its management key.",
  noteHere:
    "The app signs you in automatically if it finds the settings on this computer. Otherwise, it asks for a management key.",
  keyAbout: "Where to find the key",
  keyWhere:
    "pluxy shows it once, in the terminal where it first starts. If you no longer have it, run pluxy key rotate-management --show-key on the computer pluxy runs on: it makes a new one and shows it once.",
};

export const HINT = {
  example: "my-server",
  plainHttp:
    "On another computer, over plain http. Unless Tailscale carries it, the key window warns that others on the network could read what is sent, and asks whether you trust this network.",
  notAnAddress: "Type the computer's name or number, such as my-server or 192.168.1.20.",
  goesTo: "Connects to {address}.",
};

const DEFAULT_PORT = "7589";

const isPrivateName = (host: string) =>
  !host.includes(".") ||
  /^[\d.]+$/.test(host) ||
  host.startsWith("[") ||
  /\.(local|lan|home|internal|ts\.net)$/i.test(host);

export function fullAddress(text: string): string {
  const value = text.trim();
  if (!value || /^[a-z][a-z\d+.-]*:\/\//i.test(value)) return value;
  let url: URL;
  try {
    url = new URL(`http://${value}`);
  } catch {
    return value;
  }
  const authority = value.split(/[/?#\\]/, 1)[0] ?? "";
  if (url.port || /:\d+$/.test(authority)) return `http://${value}`;
  if (!isPrivateName(url.hostname)) return `https://${value}`;
  url.port = DEFAULT_PORT;
  return url.origin;
}

export interface AddressKind {
  ok: boolean;
  mode?: Extract<Mode, "local" | "remote">;
  hint?: string;
}

export function addressKind(text: string, certificateFile?: string): AddressKind {
  const value = fullAddress(text);
  if (!value) return { ok: false };
  const guessed = value === text.trim() ? undefined : fill(HINT.goesTo, { address: value });
  const say = (hint?: string) => [guessed, hint].filter(Boolean).join(" ") || undefined;
  let url: URL;
  try {
    url = new URL(value);
  } catch {
    return { ok: false, hint: HINT.notAnAddress };
  }
  if (url.protocol !== "http:" && url.protocol !== "https:") return { ok: false, hint: HINT.notAnAddress };
  const onThisComputer = isLoopbackHost(url.hostname);
  if (url.protocol === "https:" && certificateFile?.trim()) return { ok: true, mode: "remote", hint: say() };
  if (onThisComputer) return { ok: true, mode: "local", hint: say() };
  if (url.protocol === "https:") return { ok: true, mode: "remote", hint: say() };
  return { ok: true, mode: "remote", hint: say(HINT.plainHttp) };
}

const TLS = "TLS verification or handshake failed; check the certificate authority";

const UNREACHABLE = "Check that pluxy is running and the address is correct, then try again.";

const NO_ANSWER: Record<string, string> = {
  [TLS]:
    'Its certificate could not be checked. If you made it yourself, open "It uses a certificate I made myself" and give the file of the certificate authority that signed it.',
  "The connection to pluxy timed out.": "It did not answer in time.",
  "The host name could not be resolved.": "Its name could not be found.",
  "The connection to pluxy failed (I/O).": UNREACHABLE,
  "The reply from pluxy was not a valid HTTP response.": "Something answered, but not as pluxy does.",
  "Could not reach pluxy, or could not read its reply.": UNREACHABLE,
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

export function displayAddress(address: string | undefined, privacy?: Privacy, home?: string) {
  if (!address) return undefined;
  try {
    const { protocol, hostname, port } = new URL(address);
    const masked = home && privacy?.text(hostname, [home]);
    const name = masked && masked !== hostname ? masked : (privacy?.id(hostname) ?? hostname);
    const host = port ? `${name}:${port}` : name;
    const settingsHost = port ? host : `${name}:${protocol === "https:" ? 443 : 80}`;
    return { host, settingsHost, origin: `${protocol}//${host}` };
  } catch {
    return undefined;
  }
}

export function shownAddress(address: string, privacy: Privacy, home?: string) {
  if (!privacy.on) return address;
  return displayAddress(address, privacy, home)?.origin ?? privacy.id(address);
}

export const hostOf = (address?: string, privacy?: Privacy) => displayAddress(address, privacy)?.host;

export const PANE = {
  starting: "Starting pluxy…",
  stopped: "pluxy is stopped",
  stoppedFromTray: "It was stopped from the tray.",
  notStarted: "The app is set not to start it when it opens.",
  stoppedWithError: "pluxy stopped with an error",
  restarting: "pluxy stopped with an error. The app is starting it again.",
  paused: "pluxy kept stopping, so the app stopped restarting it",
  settingsDamaged: "pluxy cannot read its settings",
  settingsDamagedAbout:
    "Its settings file has a mistake in it. The app can put back the last settings that worked. The damaged file is kept beside them.",
  addressTaken: "Another program is using pluxy's address",
  addressTakenAbout: "The app can move pluxy to a free address and point your coding tools there.",
  missing: "No pluxy is installed",
  needsProgram: "The app has no pluxy program to start",
  installProgram:
    "To run it here, install pluxy separately. Follow docs/user/install.md in stdotwork/pluxy on GitHub, then run “pluxy serve” in a terminal.",
  connectProgram:
    "If pluxy is already running here or on another computer, connect with its address and management key.",
  missingWithProgram: "There is a pluxy program at {path}. The app can copy it in and run it.",
  missingWithoutProgram: "This copy of the app has no pluxy to start.",
  signedOutHere: "Not signed in to pluxy on this computer",
  signedOut: "Not signed in to pluxy at {host}",
  signedOutAbout: "The app needs its management key.",
  stillOffline: "pluxy still isn’t answering.",
  silentHere: "pluxy on this computer is not answering",
  silent: "pluxy at {host} is not answering",
  cannotHere: "Cannot connect to pluxy on this computer",
  cannot: "Cannot connect to pluxy at {host}",
  managedSilent: "pluxy is not answering",
  otherHere: "A different pluxy is running on this computer",
  other: "A different pluxy answers at {host}",
  otherAbout: "It is not the one this app was signed in to, so the app did not send it your management key.",
  otherNext: "If you set pluxy up again there, sign in to the new one with its own key.",
  otherHome: "Check your home's address on this computer's Devices page.",
  keyring: "Waiting for this computer's keyring…",
  keyringAbout:
    "The app keeps management keys there. If the keyring asks you to unlock it, answer it: the app goes on by itself.",
  safeMode: "Safe mode is on: add-ons are paused.",
  openAddOns: "Open Add-ons",
  details: "Details",
};

export type Act =
  | "repair-settings"
  | "repair-address"
  | "start"
  | "start-now"
  | "restart"
  | "reconnect"
  | "ask-again"
  | "device"
  | "adopt"
  | "key"
  | "connect"
  | "where";

export const ACTIONS: Record<Act, { label: string; busy?: string }> = {
  "repair-settings": { label: "Put back the last settings", busy: "Repairing…" },
  "repair-address": { label: "Use a free address", busy: "Moving…" },
  start: { label: "Start pluxy", busy: "Starting…" },
  "start-now": { label: "Start now", busy: "Starting…" },
  restart: { label: "Restart pluxy", busy: "Restarting…" },
  reconnect: { label: "Try again", busy: "Connecting…" },
  "ask-again": { label: "Try again", busy: "Checking…" },
  device: { label: "Show this computer", busy: "Switching…" },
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
    | "settings-damaged"
    | "address-taken"
    | "restarting"
    | "paused"
    | "missing"
    | "not-answering-managed"
    | "signed-out"
    | "not-answering"
    | "cannot-connect"
    | "other-core"
    | "keyring"
    | "starting";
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

export function paneOf(c: Connection, privacy?: Privacy): Pane | undefined {
  if (!c.mode) return undefined;
  if (c.keyring_pending)
    return {
      key: "keyring",
      tone: "neutral",
      heading: PANE.keyring,
      lines: [PANE.keyringAbout],
      working: true,
    };
  if (c.starting)
    return { key: "starting", tone: "neutral", heading: PANE.starting, lines: [], working: true };
  if (usable(c)) return undefined;
  if (c.other_core) return otherPane(c, privacy);
  if (c.mode === "managed") return managedPane(c);
  return connectedPane(c, privacy);
}

function otherPane(c: Connection, privacy?: Privacy): Pane {
  const address = c.target ?? c.url;
  const host = hostOf(address, privacy);
  const mono = address && privacy ? shownAddress(address, privacy, c.home) : address;
  const home = c.home !== undefined;
  return {
    key: "other-core",
    tone: "danger",
    heading: c.mode === "local" || !host ? PANE.otherHere : fill(PANE.other, { host }),
    lines: [PANE.otherAbout, home ? PANE.otherHome : PANE.otherNext],
    mono,
    primary: home ? "device" : c.mode === "managed" ? "restart" : "key",
    secondary: "ask-again",
  };
}

function repairPane(repair?: "settings" | "address"): Pane | undefined {
  if (!repair) return undefined;
  return repair === "settings"
    ? {
        key: "settings-damaged",
        tone: "danger",
        heading: PANE.settingsDamaged,
        lines: [PANE.settingsDamagedAbout],
        primary: "repair-settings",
      }
    : {
        key: "address-taken",
        tone: "danger",
        heading: PANE.addressTaken,
        lines: [PANE.addressTakenAbout],
        primary: "repair-address",
      };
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
  const broken = repairPane(core.repair);
  if (broken) return { ...broken, about, details: detail, secondary: "where" };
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

function connectedPane(c: Connection, privacy?: Privacy): Pane {
  const here = c.mode === "local";
  const address = c.target ?? c.url;
  const host = hostOf(address, privacy);
  const mono = address && privacy ? shownAddress(address, privacy, c.home) : address;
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
      mono,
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
      mono,
      primary: "reconnect",
      secondary: "where",
    };
  return {
    key: "signed-out",
    tone: "warn",
    heading: named(PANE.signedOutHere, PANE.signedOut, "Not signed in to pluxy"),
    lines: [reason ?? PANE.signedOutAbout],
    mono,
    details: raw,
    primary: "key",
    secondary: "where",
  };
}

export const WHERE = {
  title: "Where pluxy runs",
  now: "Now",
  where: "Where",
  hereTitle: "On this computer",
  thereTitle: "Connect to a pluxy that is already running",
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
  leaves:
    "The app will manage its own pluxy on this computer. Tools connected directly to {host} will keep using that address.",
  leavesManaged: "Switching stops the pluxy this app runs.",
  leavesBackground:
    "Switching stops the pluxy this app runs and takes it out of the background, so it no longer starts with the computer.",
};

export function stateHeading(c: Connection, privacy: Privacy): string {
  const pane = paneOf(c, privacy);
  if (pane) return pane.heading;
  if (c.mode === "managed") return WHERE.runningHere;
  if (c.mode === "local") return WHERE.connectedHere;
  return fill(WHERE.connectedTo, { host: hostOf(c.target ?? c.url, privacy) ?? "another computer" });
}

const inBackground = (c: Connection) => c.mode === "managed" && c.core?.background === true;

export const quitStops = (c: Connection) => c.quit_stops ?? (c.mode === "managed" && !inBackground(c));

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

export function leaves(c: Connection, privacy: Privacy): string | undefined {
  if (needsSeparateProgram(c)) return undefined;
  if (inBackground(c)) return WHERE.leavesBackground;
  if (c.mode === "managed") return WHERE.leavesManaged;
  const host = hostOf(c.target ?? c.url, privacy);
  return host ? fill(WHERE.leaves, { host }) : undefined;
}

export { fill };
