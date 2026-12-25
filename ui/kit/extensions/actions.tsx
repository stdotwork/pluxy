import { useState } from "preact/hooks";
import { problem } from "../api";
import type { Package } from "../api/packages";
import { strings } from "../strings";
import { useKit } from "../ui";
import type { Entry } from "./catalog";
import { type Mode, useInstaller } from "./consent";

const t = strings("extensions.actions", {
  installed: "{name} is installed",
  installedProvider: "Add an account to use it.",
  updated: "{name} is updated to {version}",
  updatedUndo: "Undo goes back to {version}.",
  turnedOff: "{name} is turned off",
  removed: "{name} is removed",
  undoFailed: "Could not undo that for {name}",
  offProvider: "Its accounts stop taking requests until you turn it back on.",
  offOther: "What it adds stops until you turn it back on. Its settings stay.",
});

export type Doing = Mode | "power" | "remove" | "keep" | "pin" | "rollback";

const noticeOf = (body: unknown): string | undefined =>
  typeof body === "object" && body !== null && "notice" in body && typeof body.notice === "string"
    ? body.notice
    : undefined;

export function useExtensionActions(e: Entry, reload: () => void) {
  const { api, toasts, unauthorized, extensionsChanged } = useKit();
  const [calling, setCalling] = useState<Doing>();
  const [failed, setFailed] = useState<string>();
  const p = e.installed;
  const isProvider = e.kinds.includes("provider");
  const call = async (
    what: Doing,
    send: () => Promise<{ status: number; body?: unknown }>,
    then?: () => void,
    undoing = false,
  ) => {
    setCalling(what);
    setFailed(undefined);
    const r = await send();
    setCalling(undefined);
    if (r.status === 401) return unauthorized();
    const why = problem(r);
    if (why !== undefined) {
      if (undoing)
        toasts?.show({ kind: "note", tone: "bad", title: t("undoFailed", { name: e.title }), body: why });
      else setFailed(why);
      return;
    }
    extensionsChanged();
    reload();
    then?.();
    const notice = noticeOf(r.body);
    if (notice) toasts?.show({ kind: "note", tone: "warn", title: notice });
  };
  const remove = (then?: () => void, undoing = false) =>
    call(
      "remove",
      () => api.removePackage(e.id),
      () => {
        toasts?.show({ kind: "note", tone: "good", title: t("removed", { name: e.title }) });
        then?.();
      },
      undoing,
    );
  const done = (pkg: Package, mode: Mode) => {
    reload();
    if (mode === "update" && p) {
      toasts?.show({
        kind: "undo",
        title: t("updated", { name: e.title, version: pkg.version }),
        body: t("updatedUndo", { version: p.version }),
        undo: () => void call("rollback", () => api.rollbackPackage(pkg.id), undefined, true),
      });
      return;
    }
    if (mode === "try") return;
    toasts?.show({
      kind: "undo",
      title: t("installed", { name: e.title }),
      body: isProvider ? t("installedProvider") : undefined,
      undo: () => void remove(undefined, true),
    });
  };
  const installer = useInstaller(done);
  const registry = e.offer?.registry;
  const newest = e.offer?.newest;
  const install = (mode: Mode) => {
    setFailed(undefined);
    if (mode === "update")
      return installer.start({ mode, name: e.title, run: (consent) => api.updatePackage(e.id, consent) });
    if (!registry) return;
    return installer.start({
      mode,
      name: e.title,
      run: (consent) =>
        api.installFrom(
          { kind: "registry", id: e.id, registry },
          {
            trial: mode === "try",
            version: consent?.version ?? newest?.version,
            ...(consent ? { consent } : {}),
          },
        ),
    });
  };
  const power = (on: boolean) =>
    call(
      "power",
      () => api.setEnabled(e.id, on),
      on
        ? undefined
        : () =>
            toasts?.show({
              kind: "undo",
              title: t("turnedOff", { name: e.title }),
              body: isProvider ? t("offProvider") : t("offOther"),
              undo: () => void power(true),
            }),
    );
  return {
    busy: installer.busy || calling !== undefined,
    doing: calling ?? installer.busyMode,
    error: failed ?? installer.error,
    dialog: installer.dialog,
    install,
    power,
    remove,
    keep: () => call("keep", () => api.keepPackage(e.id)),
    rollback: () => call("rollback", () => api.rollbackPackage(e.id)),
    pin: (on: boolean) => call("pin", () => (on ? api.pinPackage(e.id) : api.unpinPackage(e.id))),
  };
}

export type ExtensionActions = ReturnType<typeof useExtensionActions>;
