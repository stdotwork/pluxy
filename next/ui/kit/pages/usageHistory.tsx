import { useEffect, useId, useRef, useState } from "preact/hooks";
import { problem } from "../api";
import { useSave } from "../save";
import { strings } from "../strings";
import { Button, Notice, type Tone, useKit } from "../ui";

const t = strings("usage.history", {
  title: "Your history",
  lead: "Moving to another computer? Save every request pluxy keeps to a file, then add that file to pluxy there. Usage counts the added requests.",
  savedTo: {
    one: "Saved {count} request to {name}.",
    other: "Saved {count} requests to {name}.",
  },
  save: "Save history",
  add: "Add history from a file",
  readFailed: "Could not read the history: {reason}",
  empty: "There is no history to save yet.",
  notHistory: "This file is not a pluxy history file.",
  adding: "Adding {done} of {total}…",
  stopped: "Stopped at record {first}: {reason}. The records before it were added.",
  memoryOnly:
    "pluxy keeps usage in memory only, so it cannot add history. Turn on saving usage to disk in Settings.",
  added: {
    one: "Added {count} request.",
    other: "Added {count} requests.",
  },
  duplicates: {
    one: "{count} was already here.",
    other: "{count} were already here.",
  },
  tooOld: {
    one: "{count} was older than pluxy keeps.",
    other: "{count} were older than pluxy keeps.",
  },
  countsInUsage: "They count in Usage. Requests lists only the requests served on this computer.",
});

const BATCH_SIZE = 500;

interface ImportReply {
  imported: number;
  duplicates: number;
  too_old: number;
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

export function historyFileName(now = new Date()): string {
  const pad = (n: number) => String(n).padStart(2, "0");
  return `pluxy-history-${now.getFullYear()}-${pad(now.getMonth() + 1)}-${pad(now.getDate())}.jsonl`;
}

export function historyRecords(text: string): { records: unknown[] } | { error: "not_history" } {
  const trimmed = text.trim();
  if (trimmed === "") return { error: "not_history" };
  try {
    const whole: unknown = JSON.parse(trimmed);
    if (!isRecord(whole)) return { error: "not_history" };
    if (Object.hasOwn(whole, "events")) {
      const events = whole.events;
      if (!Array.isArray(events) || !events.every(isRecord)) return { error: "not_history" };
      return { records: events };
    }
  } catch {}
  const records: unknown[] = [];
  for (const raw of text.split(/\r?\n/)) {
    const line = raw.trim();
    if (line === "") continue;
    try {
      const parsed: unknown = JSON.parse(line);
      if (!isRecord(parsed)) return { error: "not_history" };
      records.push(parsed);
    } catch {
      return { error: "not_history" };
    }
  }
  return { records };
}

export function UsageHistory(props: { onImported: () => void }) {
  const { host, unauthorized } = useKit();
  const saved = useSave();
  const headingId = useId();
  const input = useRef<HTMLInputElement>(null);
  const live = useRef(true);
  const [busy, setBusy] = useState<"save" | "import">();
  const [notice, setNotice] = useState<{ tone: Tone; text: string }>();
  const [progress, setProgress] = useState<{ done: number; total: number }>();

  useEffect(() => {
    live.current = true;
    return () => {
      live.current = false;
    };
  }, []);

  const save = async () => {
    if (busy) return;
    setBusy("save");
    setNotice(undefined);
    setProgress(undefined);
    saved.clear();
    const r = await host.call<{ events: unknown[] }>("GET", "/usage/export?format=json");
    if (!live.current) return;
    if (r.status === 401) {
      setBusy(undefined);
      return unauthorized();
    }
    const reason = problem(r);
    if (reason !== undefined || !r.body || !Array.isArray(r.body.events)) {
      setNotice({ tone: "danger", text: t("readFailed", { reason: reason ?? "" }) });
      setBusy(undefined);
      return;
    }
    if (r.body.events.length === 0) {
      setNotice({ tone: "muted", text: t("empty") });
      setBusy(undefined);
      return;
    }
    const text = `${r.body.events.map((e) => JSON.stringify(e)).join("\n")}\n`;
    const name = historyFileName();
    await saved.save(name, text, "application/x-ndjson");
    if (!live.current) return;
    if (!host.saveFile) setNotice({ tone: "ok", text: t("savedTo", { count: r.body.events.length, name }) });
    setBusy(undefined);
  };

  const importFile = async (file: File) => {
    if (busy) return;
    setBusy("import");
    setNotice(undefined);
    setProgress(undefined);
    saved.clear();
    let text: string;
    try {
      text = await file.text();
    } catch (e) {
      if (live.current) {
        setNotice({
          tone: "danger",
          text: t("readFailed", { reason: e instanceof Error ? e.message : String(e) }),
        });
        setBusy(undefined);
      }
      return;
    }
    if (!live.current) return;
    const parsed = historyRecords(text);
    if ("error" in parsed) {
      setNotice({ tone: "danger", text: t("notHistory") });
      setBusy(undefined);
      return;
    }
    const { records } = parsed;
    let imported = 0;
    let duplicates = 0;
    let tooOld = 0;
    for (let offset = 0; offset < records.length; offset += BATCH_SIZE) {
      setProgress({ done: offset, total: records.length });
      const batch = records.slice(offset, offset + BATCH_SIZE);
      const r = await host.call<ImportReply>("POST", "/usage/import", { events: batch });
      if (!live.current) return;
      if (r.status === 401) {
        setProgress(undefined);
        setBusy(undefined);
        return unauthorized();
      }
      if (r.status === 409 && (!r.error?.code || r.error.code === "unsupported")) {
        setProgress(undefined);
        setBusy(undefined);
        setNotice({ tone: "danger", text: t("memoryOnly") });
        return;
      }
      const reason = problem(r);
      if (reason !== undefined || !r.body) {
        setProgress(undefined);
        setBusy(undefined);
        setNotice({ tone: "danger", text: t("stopped", { first: offset + 1, reason: reason ?? "" }) });
        return;
      }
      imported += r.body.imported;
      duplicates += r.body.duplicates;
      tooOld += r.body.too_old;
    }
    setProgress(undefined);
    setBusy(undefined);
    const parts = [t("added", { count: imported })];
    if (duplicates > 0) parts.push(t("duplicates", { count: duplicates }));
    if (tooOld > 0) parts.push(t("tooOld", { count: tooOld }));
    parts.push(t("countsInUsage"));
    setNotice({ tone: "ok", text: parts.join(" ") });
    props.onImported();
  };

  return (
    <section class="usage-history" data-part="usage-history" aria-labelledby={headingId}>
      <h2 id={headingId}>{t("title")}</h2>
      <p class="usage-history-note">{t("lead")}</p>
      <div class="usage-history-actions">
        <Button onClick={save} busy={busy === "save"} disabled={busy !== undefined}>
          {t("save")}
        </Button>
        <Button onClick={() => input.current?.click()} busy={busy === "import"} disabled={busy !== undefined}>
          {t("add")}
        </Button>
        <input
          ref={input}
          class="sr-only"
          type="file"
          accept=".jsonl,.json,application/json,application/x-ndjson"
          tabIndex={-1}
          aria-hidden="true"
          onChange={(e) => {
            const file = e.currentTarget.files?.[0];
            e.currentTarget.value = "";
            if (file) void importFile(file);
          }}
        />
      </div>
      {progress && (
        <p class="usage-history-progress" role="status">
          {t("adding", { done: progress.done, total: progress.total })}
        </p>
      )}
      {saved.notice}
      {notice && <Notice tone={notice.tone}>{notice.text}</Notice>}
    </section>
  );
}
