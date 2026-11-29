import { useState } from "preact/hooks";
import type { Host } from "./host";
import { usePrivacy } from "./privacy";
import { strings } from "./strings";
import { Notice, useKit } from "./ui";

const t = strings("save", {
  saved: "Saved to {path}",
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
  // Allow the browser to start consuming the Blob before releasing it.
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

export function useSave() {
  const { host } = useKit();
  const privacy = usePrivacy();
  const [result, setResult] = useState<{ path: string } | { error: string }>();
  return {
    async save(name: string, text: string, type: string) {
      setResult(undefined);
      try {
        const path = await saveFile(host, name, text, type);
        if (path !== undefined) setResult({ path });
      } catch (e) {
        setResult({ error: e instanceof Error ? e.message : String(e) });
      }
    },
    clear: () => setResult(undefined),
    notice:
      result &&
      ("path" in result ? (
        <Notice tone="ok">{t("saved", { path: shownPath(result.path, privacy.on) })}</Notice>
      ) : (
        <Notice tone="danger">{t("notSaved", { error: result.error })}</Notice>
      )),
  };
}
