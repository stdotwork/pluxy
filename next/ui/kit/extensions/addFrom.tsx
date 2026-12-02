import { useState } from "preact/hooks";
import type { Source } from "../api/packages";
import { Button, Dialog, SegmentedControl } from "../base";
import { strings } from "../strings";
import { useKit } from "../ui";
import { type Mode, useInstaller } from "./consent";

const t = strings("extensions.addFrom", {
  title: "Add an extension",
  lead: "Extensions from a link, a folder or a file are unverified: pluxy shows what each one can do before it installs it.",
  from: "Add from",
  link: "Link",
  folder: "Folder",
  file: "File",
  linkLabel: "Link to the extension",
  linkHint: "A git repository (https://…, add #tag for one version) or a GitHub release (github:owner/repo).",
  linkPlaceholder: "https://github.com/owner/extension",
  folderLabel: "Folder",
  folderHint: "The full path of a folder with a pluxy-extension.json in it, on the computer pluxy runs on.",
  folderPlaceholder: "/home/you/my-extension",
  fileLabel: "Package file",
  fileHint: "A .tar.gz package file, as pluxy-pack makes it.",
  noUpload: "This window can't send files to pluxy. Use the web panel, or a folder.",
  badLink: "Paste a link that starts with https:// or github:owner/repo.",
  badFolder: "Give the folder's full path, starting with / (or a drive letter on Windows).",
  noFile: "Choose a package file first.",
  tryIt: "Try it",
  install: "Install",
  cancel: "Cancel",
  failed: "Could not add it: {reason}",
});

type From = "link" | "folder" | "file";

const GITHUB_SHORT = /^github:([\w.-]+\/[\w.-]+?)(?:@(.+))?$/;
const GITHUB_RELEASE = /^https:\/\/github\.com\/([\w.-]+\/[\w.-]+)\/releases\/(?:tag\/(.+)|latest)\/?$/;

export function sourceOfLink(text: string): Source | undefined {
  const s = text.trim();
  const short = GITHUB_SHORT.exec(s);
  if (short) return { kind: "github", repo: short[1], ...(short[2] ? { tag: short[2] } : {}) };
  const release = GITHUB_RELEASE.exec(s);
  if (release) return { kind: "github", repo: release[1], ...(release[2] ? { tag: release[2] } : {}) };
  if (!/^https:\/\/[^\s]+$/.test(s)) return undefined;
  const hash = s.indexOf("#");
  const url = hash < 0 ? s : s.slice(0, hash);
  const ref = hash < 0 ? "" : s.slice(hash + 1);
  return { kind: "git", url, ...(ref ? { ref } : {}) };
}

export const isAbsolutePath = (p: string): boolean => /^(\/|[A-Za-z]:[\\/]|\\\\)/.test(p.trim());

export function AddFromDialog(props: { onClose: () => void; onAdded: (id: string, mode: Mode) => void }) {
  const { api } = useKit();
  const [from, setFrom] = useState<From>("link");
  const [link, setLink] = useState("");
  const [folder, setFolder] = useState("");
  const [file, setFile] = useState<File>();
  const [problem, setProblem] = useState<string>();
  const installer = useInstaller((p, mode) => props.onAdded(p.id, mode));
  const canUpload = api.canUpload();

  const go = (mode: Mode) => {
    setProblem(undefined);
    installer.clear();
    const trial = mode === "try";
    if (from === "file") {
      if (!file) return setProblem(t("noFile"));
      return installer.start({
        mode,
        name: file.name,
        run: (consent) => api.uploadPackage(file, { trial, ...(consent ? { consent } : {}) }),
      });
    }
    const source: Source | undefined =
      from === "link"
        ? sourceOfLink(link)
        : isAbsolutePath(folder)
          ? { kind: "folder", path: folder.trim() }
          : undefined;
    if (!source) return setProblem(from === "link" ? t("badLink") : t("badFolder"));
    return installer.start({
      mode,
      run: (consent) =>
        api.installFrom(source, { trial, ...(consent ? { consent: { sha256: consent.sha256 } } : {}) }),
    });
  };

  const error = problem ?? (installer.error ? t("failed", { reason: installer.error }) : undefined);
  const busy = installer.busy;
  return (
    <>
      <Dialog
        open={installer.dialog === null}
        onClose={props.onClose}
        title={t("title")}
        description={t("lead")}
        actions={
          <>
            <Button variant="ghost" onClick={props.onClose} disabled={busy}>
              {t("cancel")}
            </Button>
            <Button
              variant="secondary"
              busy={installer.busyMode === "try"}
              disabled={busy || (from === "file" && !canUpload)}
              onClick={() => go("try")}
            >
              {t("tryIt")}
            </Button>
            <Button
              variant="primary"
              busy={installer.busyMode === "install"}
              disabled={busy || (from === "file" && !canUpload)}
              onClick={() => go("install")}
            >
              {t("install")}
            </Button>
          </>
        }
      >
        <form
          class="ext-add"
          data-part="ext-add"
          onSubmit={(e) => {
            e.preventDefault();
            go("install");
          }}
        >
          <SegmentedControl
            label={t("from")}
            choices={[
              { value: "link", label: t("link") },
              { value: "folder", label: t("folder") },
              { value: "file", label: t("file") },
            ]}
            value={from}
            onChange={(v) => {
              setFrom(v);
              setProblem(undefined);
              installer.clear();
            }}
          />
          {from === "link" && (
            <label class="field" data-part="field">
              <span class="label">{t("linkLabel")}</span>
              <input
                data-slot="input"
                type="url"
                inputMode="url"
                autocomplete="off"
                spellcheck={false}
                placeholder={t("linkPlaceholder")}
                value={link}
                onInput={(e) => setLink(e.currentTarget.value)}
              />
              <small class="hint">{t("linkHint")}</small>
            </label>
          )}
          {from === "folder" && (
            <label class="field" data-part="field">
              <span class="label">{t("folderLabel")}</span>
              <input
                data-slot="input"
                type="text"
                autocomplete="off"
                spellcheck={false}
                placeholder={t("folderPlaceholder")}
                value={folder}
                onInput={(e) => setFolder(e.currentTarget.value)}
              />
              <small class="hint">{t("folderHint")}</small>
            </label>
          )}
          {from === "file" &&
            (canUpload ? (
              <label class="field" data-part="field">
                <span class="label">{t("fileLabel")}</span>
                <input
                  data-slot="input"
                  type="file"
                  accept=".tar.gz,.tgz,application/gzip"
                  onChange={(e) => setFile(e.currentTarget.files?.[0])}
                />
                <small class="hint">{t("fileHint")}</small>
              </label>
            ) : (
              <p class="muted">{t("noUpload")}</p>
            ))}
          {error && (
            <p class="ext-add-error" role="alert">
              {error}
            </p>
          )}
        </form>
      </Dialog>
      {installer.dialog}
    </>
  );
}
