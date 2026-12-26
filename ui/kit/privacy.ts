import { createContext } from "preact";
import { useContext, useEffect, useState } from "preact/hooks";
import type { Api } from "./api";
import type { DevicesReply, LinkStatus } from "./api/devices";
import type { Host } from "./host";
import { useKit } from "./ui";

const MASK = "***";
const EMAIL_PATTERN =
  /(?<![A-Za-z0-9._%+-])[A-Za-z0-9._%+-]+@[A-Za-z0-9-]+(?:\.[A-Za-z0-9-]+)*\.[A-Za-z]{2,}/g;
const URL_USERINFO_PATTERN = /(?<![A-Za-z0-9+.-])([A-Za-z][A-Za-z0-9+.-]*:\/\/)[^\s?#]{0,512}@/g;

const keepPrefix = (value: string, visible: number) => value.slice(0, Math.min(visible, value.length));

function maskOpaque(text: string): string {
  if (text.length <= 4) return MASK;
  const visible = text.length > 10 ? 2 : 1;
  return `${text.slice(0, visible)}${MASK}${text.slice(-visible)}`;
}

export function maskEmail(email: string): string {
  const at = email.lastIndexOf("@");
  if (at < 0) return maskIdentifier(email);
  if (at === 0) return maskOpaque(email.trim());
  const local = email.slice(0, at);
  const domain = email.slice(at + 1);
  const dot = domain.lastIndexOf(".");
  const host = dot > 0 ? domain.slice(0, dot) : domain;
  const suffix = dot > 0 ? domain.slice(dot) : "";
  return `${keepPrefix(local, local.length > 4 ? 2 : 1)}${MASK}@${keepPrefix(host, 1)}${MASK}${suffix}`;
}

export function maskIdentifier(value: string): string {
  const text = value.trim();
  if (!text) return value;
  if (text.includes("@")) return maskEmail(text);
  return maskOpaque(text);
}

function identityVariants(identity: string): string[] {
  const value = identity.trim();
  if (value.length < 3) return [];
  const variants = new Set([value]);
  if (value.includes("@")) {
    variants.add(value.replace(/[@.]/g, "_"));
    variants.add(value.replace(/[@.]/g, "-"));
    variants.add(value.replace("@", "_"));
  }
  variants.add(value.replace(/[^A-Za-z0-9._-]/g, "-"));
  return [...variants].sort((a, b) => b.length - a.length);
}

const escapeRegExp = (value: string) => value.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");

export interface Masker {
  (text: string): string;
  (text: string | undefined): string | undefined;
}

export function textMasker(identities: readonly string[]): Masker {
  const replacements = new Map<string, string>();
  for (const identity of identities) {
    const replacement = maskIdentifier(identity);
    for (const variant of identityVariants(identity)) {
      const key = variant.toLowerCase();
      if (!replacements.has(key)) replacements.set(key, replacement);
    }
  }
  const keys = [...replacements.keys()].sort((a, b) => b.length - a.length);
  const known = keys.length > 0 ? new RegExp(keys.map(escapeRegExp).join("|"), "gi") : undefined;
  return ((text: string | undefined) => {
    if (!text) return text;
    const masked = text
      .replace(URL_USERINFO_PATTERN, `$1${MASK}@`)
      .replace(EMAIL_PATTERN, (email) => maskEmail(email));
    return known ? masked.replace(known, (m) => replacements.get(m.toLowerCase()) ?? MASK) : masked;
  }) as Masker;
}

export function maskSensitiveText(text: string, identities: readonly string[] = []): string {
  return textMasker(identities)(text);
}

export function accountIdentities(a: { label?: string; settings?: Record<string, unknown> }): string[] {
  const out: string[] = [];
  const label = a.label?.trim();
  if (label) {
    out.push(label);
    const open = label.indexOf(" (");
    if (open > 0 && label.endsWith(")")) out.push(label.slice(0, open), label.slice(open + 2, -1));
  }
  const vertex = a.settings?.vertex;
  const project =
    typeof vertex === "object" && vertex !== null ? (vertex as { project?: unknown }).project : undefined;
  if (typeof project === "string" && project.trim() && !out.includes(project.trim()))
    out.push(project.trim());
  return out;
}

export function usePrivacyOn(privacy: PrivacyState): boolean {
  const [on, setOn] = useState(privacy.on);
  useEffect(() => {
    setOn(privacy.on);
    return privacy.subscribe(() => setOn(privacy.on));
  }, [privacy]);
  return on;
}

export class PrivacyState {
  private listeners = new Set<() => void>();
  private saving: Promise<void> = Promise.resolve();

  constructor(
    private value: boolean,
    private readonly save: (on: boolean) => unknown,
  ) {}

  get on(): boolean {
    return this.value;
  }

  set(on: boolean) {
    if (on === this.value) return;
    this.value = on;
    this.saving = this.saving
      .then(() => this.save(on))
      .then(
        () => {},
        () => console.error("privacy mode: the choice was not saved"),
      );
    for (const fn of this.listeners) fn();
  }

  adopt(on: boolean) {
    if (on === this.value) return;
    this.value = on;
    for (const fn of this.listeners) fn();
  }

  subscribe(fn: () => void) {
    this.listeners.add(fn);
    return () => {
      this.listeners.delete(fn);
    };
  }
}

const PREF = "privacy";

export function prefsPrivacy(host: Host): PrivacyState {
  return new PrivacyState(host.prefs.get(PREF) === "on", (on) => host.prefs.set(PREF, on ? "on" : null));
}

export interface Privacy {
  on: boolean;
  id(value: string): string;
  id(value: string | undefined): string | undefined;
  text(value: string, identities?: readonly (string | undefined)[]): string;
  text(value: string | undefined, identities?: readonly (string | undefined)[]): string | undefined;
  masker(identities: readonly (string | undefined)[] | undefined): Masker;
}

const unchanged = ((text: string | undefined) => text) as Masker;
const hidden = ((text: string | undefined) => (text ? MASK : text)) as Masker;
const known = (identities: readonly (string | undefined)[]) => identities.filter((i): i is string => !!i);

export function privacyMasks(on: boolean, home?: string): Privacy {
  const homeless = (value: string) =>
    home ? value.replaceAll(`home ${home}`, `home ${maskIdentifier(home)}`) : value;
  return {
    on,
    id: ((value: string | undefined) => (on && value ? maskIdentifier(value) : value)) as Privacy["id"],
    text: ((value: string | undefined, identities: readonly (string | undefined)[] = []) =>
      on && value ? maskSensitiveText(homeless(value), known(identities)) : value) as Privacy["text"],
    masker: (identities) => (!on ? unchanged : identities ? textMasker(known(identities)) : hidden),
  };
}

export const PrivacyContext = createContext<Privacy>(privacyMasks(false));

export function usePrivacy(): Privacy {
  return useContext(PrivacyContext);
}

const NONE: string[] = [];

function computerNames(devices: DevicesReply, link: LinkStatus): string[] {
  return known([
    ...devices.devices.map((d) => d.name),
    ...devices.requests.flatMap((r) => [r.name, r.replaces]),
    link.name,
    link.home?.name,
    link.ended?.home?.name,
  ]);
}

export async function knownNames(
  api: Pick<Api, "accounts" | "devices" | "linkStatus">,
): Promise<string[] | undefined> {
  const [accounts, devices, link] = await Promise.all([api.accounts(), api.devices(), api.linkStatus()]);
  if (!accounts.body || !devices.body || !link.body) return undefined;
  return [...accounts.body.accounts.flatMap(accountIdentities), ...computerNames(devices.body, link.body)];
}

export function useKnownNames(version?: unknown): string[] | undefined {
  const { api } = useKit();
  const { on } = usePrivacy();
  const [labels, setLabels] = useState<string[]>();
  useEffect(() => {
    if (!on) {
      setLabels(undefined);
      return;
    }
    let live = true;
    knownNames(api).then(
      (next) => {
        if (!live || !next) return;
        setLabels((old) => (old && old.join("\n") === next.join("\n") ? old : next));
      },
      () => {},
    );
    return () => {
      live = false;
    };
  }, [on, api, version]);
  return on ? labels : NONE;
}
