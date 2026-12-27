import { useState } from "preact/hooks";
import type { Host } from "./host";
import { usePrivacy } from "./privacy";
import { strings } from "./strings";
import { Notice, useKit } from "./ui";

const t = strings("save", {
  saved: "Saved to {path}",
  cancelled: "Save cancelled.",
  hidden: "Names are hidden on screen only. The file includes them.",
  notSaved: "Not saved: {error}",
});

export async function saveFile(
  host: Pick<Host, "saveFile">,
  name: string,
  text: string,
  type: string,
): Promise<string | undefined> {
  if (host.saveFile) return host.saveFile(name, text);
  const url = URL.createObjectURL(new Blob([text], { type }));
  const anchor = document.createElement("a");
  anchor.href = url;
  anchor.download = name;
  document.body.append(anchor);
  anchor.click();
  anchor.remove();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
  return undefined;
}

export function shownPath(path: string, privacy: boolean): string {
  if (!privacy) return path;
  const parts = path.split(/[\\/]/).filter(Boolean);
  if (parts.length <= 2) return path;
  const separator = path.includes("\\") && !path.includes("/") ? "\\" : "/";
  return ["…", ...parts.slice(-2)].join(separator);
}

type SaveResult =
  | { kind: "saved"; path: string }
  | { kind: "download"; message?: string }
  | { kind: "cancelled" }
  | { kind: "failed"; error: string };

function saveNotice(result: SaveResult, privacy: boolean) {
  switch (result.kind) {
    case "saved":
      return <Notice tone="ok">{t("saved", { path: shownPath(result.path, privacy) })}</Notice>;
    case "download":
      return result.message && <Notice tone="muted">{result.message}</Notice>;
    case "cancelled":
      return <Notice tone="muted">{t("cancelled")}</Notice>;
    case "failed":
      return <Notice tone="danger">{t("notSaved", { error: result.error })}</Notice>;
  }
}

export function useSave() {
  const { host } = useKit();
  const privacy = usePrivacy();
  const [result, setResult] = useState<SaveResult>();
  const exported = result?.kind === "saved" || result?.kind === "download";
  return {
    async save(name: string, text: string, type: string, download?: string) {
      setResult(undefined);
      try {
        const path = await saveFile(host, name, text, type);
        setResult(path === undefined ? { kind: "download", message: download } : { kind: "saved", path });
      } catch (e) {
        if (e instanceof Error && e.name === "AbortError") setResult({ kind: "cancelled" });
        else setResult({ kind: "failed", error: e instanceof Error ? e.message : String(e) });
      }
    },
    clear: () => setResult(undefined),
    notice: result && saveNotice(result, privacy.on),
    namesNotice: exported && privacy.on && <Notice tone="muted">{t("hidden")}</Notice>,
    outcome: result?.kind,
  };
}
