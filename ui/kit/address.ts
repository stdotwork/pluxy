import type { Privacy } from "./privacy";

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
