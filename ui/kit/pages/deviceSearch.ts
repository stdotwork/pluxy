const revisionKey = "pluxy.devices.searchRevision";
let revision: string | undefined;

export function searchRevision() {
  if (revision === undefined) {
    try {
      revision = sessionStorage.getItem(revisionKey) ?? "";
    } catch {
      revision = "";
    }
  }
  return revision;
}

export function clearDeviceSearches() {
  revision = String(performance.timeOrigin + performance.now());
  try {
    sessionStorage.setItem(revisionKey, revision);
  } catch {}
}
