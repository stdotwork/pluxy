import { useRef, useState } from "preact/hooks";
import { problem } from "../api";
import { Icon } from "../icons";
import { providerName } from "../parts";
import { usePrivacy } from "../privacy";
import { strings } from "../strings";
import { Button, type Tone, useKit } from "../ui";

const t = strings("authImport", {
  title: "Or bring accounts from CLIProxyAPI",
  ask: "Used CLIProxyAPI? Choose the sign-in files (.json) in its auth folder, and pluxy adds those accounts.",
  choose: "Choose files…",
  added: "Added {name} ({provider})",
  leftOut: "Left out, not supported yet: {settings}",
  notAdded: "Not added: {reason}",
  json: "Choose .json files.",
  tooLarge: "{file} is larger than 1 MB.",
  results: "What was imported",
});

export const MAX_AUTH_FILE = 1 << 20;

export function fileProblem(file: { name: string; size: number }): string | undefined {
  if (!file.name.toLowerCase().endsWith(".json")) return t("json");
  if (file.size > MAX_AUTH_FILE) return t("tooLarge", { file: file.name });
  return undefined;
}

interface Line {
  tone: Tone;
  text: string;
  ids: string[];
}

export function AuthImport() {
  const { api, unauthorized } = useKit();
  const p = usePrivacy();
  const input = useRef<HTMLInputElement>(null);
  const [busy, setBusy] = useState(false);
  const [lines, setLines] = useState<Line[]>([]);
  const run = async (files: File[]) => {
    setBusy(true);
    const out: Line[] = [];
    for (const file of files) {
      const stem = file.name.replace(/\.json$/i, "");
      const refused = fileProblem(file);
      if (refused) {
        out.push({ tone: "danger", text: refused, ids: [stem] });
        continue;
      }
      try {
        const r = await api.importAuthFile(file.name, await file.text());
        if (r.status === 401) return unauthorized();
        const why = problem(r);
        if (why !== undefined || !r.body) {
          out.push({ tone: "danger", text: t("notAdded", { reason: why ?? file.name }), ids: [stem] });
          continue;
        }
        for (const a of r.body.imported) {
          out.push({
            tone: "ok",
            text: t("added", { name: a.id, provider: providerName(a.extension) }),
            ids: [a.id, stem],
          });
          if (a.ignored?.length)
            out.push({ tone: "muted", text: t("leftOut", { settings: a.ignored.join(", ") }), ids: [] });
        }
        for (const reason of r.body.skipped)
          out.push({ tone: "danger", text: t("notAdded", { reason }), ids: [stem] });
      } catch (error) {
        out.push({ tone: "danger", text: t("notAdded", { reason: String(error) }), ids: [stem] });
      }
    }
    setLines((old) => [...old, ...out]);
    setBusy(false);
  };
  return (
    <section class="auth-import" data-part="auth-import">
      <h2>{t("title")}</h2>
      <div class="auth-import-row">
        <span class="way-icon" aria-hidden="true">
          <Icon name="upload" size={16} />
        </span>
        <p>{t("ask")}</p>
        <Button disabled={busy} busy={busy} onClick={() => input.current?.click()}>
          {t("choose")}
        </Button>
      </div>
      <input
        ref={input}
        type="file"
        accept=".json"
        multiple
        hidden
        onChange={(e) => {
          const files = [...(e.currentTarget.files ?? [])];
          e.currentTarget.value = "";
          if (files.length) void run(files);
        }}
      />
      {lines.length > 0 && (
        <ul class="auth-import-lines" data-part="upload-results" aria-label={t("results")}>
          {lines.map((l, i) => (
            <li key={i} data-tone={l.tone}>
              {p.text(l.text, l.ids)}
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}
