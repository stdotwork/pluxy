import { existsSync } from "node:fs";

export interface Service {
  what: string;
  package: string;
  file: string;
}

export const portalFrontend: Service = {
  what: "the portal frontend",
  package: "xdg-desktop-portal",
  file: "/usr/libexec/xdg-desktop-portal",
};
export const documentPortal: Service = {
  what: "the document portal",
  package: "xdg-desktop-portal",
  file: "/usr/libexec/xdg-document-portal",
};
export const gtkBackend: Service = {
  what: "the gtk portal backend",
  package: "xdg-desktop-portal-gtk",
  file: "/usr/libexec/xdg-desktop-portal-gtk",
};
export const trayWatcher: Service = {
  what: "the tray watcher service",
  package: "ayatana-indicator-application",
  file: "/usr/libexec/ayatana-indicator-application/ayatana-indicator-application-service",
};

const squashfs = { package: "squashfs-tools" };

export const busNames = {
  desktop: "org.freedesktop.portal.Desktop",
  documents: "org.freedesktop.portal.Documents",
  permissionStore: "org.freedesktop.impl.portal.PermissionStore",
  gtkBackend: "org.freedesktop.impl.portal.desktop.gtk",
  watcher: "org.kde.StatusNotifierWatcher",
};

export function missingPrerequisites(): string[] {
  const missing: string[] = [];
  for (const s of [portalFrontend, documentPortal, gtkBackend, trayWatcher]) {
    if (!existsSync(s.file)) missing.push(`${s.what}: ${s.file} is not there (package ${s.package})`);
  }
  for (const tool of ["mksquashfs", "unsquashfs"]) {
    if (!Bun.which(tool)) missing.push(`${tool}: not on PATH (package ${squashfs.package})`);
  }
  if (!Bun.which("xdotool")) missing.push("xdotool: not on PATH (package xdotool)");
  if (!Bun.which("openssl")) missing.push("openssl: not on PATH (package openssl)");
  return missing;
}
