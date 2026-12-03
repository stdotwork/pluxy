import { useEffect, useId, useRef, useState } from "preact/hooks";
import { problem } from "../api";
import type { UsageSummary } from "../api/usage";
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
  notAHistoryReply: "pluxy's reply was not a history.",
  reading: "Reading day {done} of {total}…",
  empty: "There is no history to save yet.",
  notHistory: "This file is not a pluxy history file.",
  adding: "Adding {done} of {total}…",
  stopped:
    "Stopped at records {first} to {last}: {reason}. Nothing from record {first} on was added; fix that record and add the file again.",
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
const DAY = 86_400_000;

interface ImportReply {
  imported: number;
  duplicates: number;
  too_old: number;
}

export interface ExportWindow {
  since?: string;
  until?: string;
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

export function historyFileName(now = new Date()): string {
  const pad = (n: number) => String(n).padStart(2, "0");
  return `pluxy-history-${now.getFullYear()}-${pad(now.getMonth() + 1)}-${pad(now.getDate())}.jsonl`;
}

export function exportWindows(oldest: number, now: number): ExportWindow[] {
  const bounds: string[] = [];
  for (let day = Math.floor(oldest / DAY) * DAY + DAY; day <= now; day += DAY) {
    bounds.push(new Date(day).toISOString());
  }
  const windows: ExportWindow[] = [{ until: bounds[0] }];
  bounds.forEach((since, i) => {
    windows.push({ since, until: bounds[i + 1] });
  });
  return windows;
}

export function exportPath(w: ExportWindow): string {
  const q = new URLSearchParams({ format: "json" });
  if (w.since) q.set("since", w.since);
  if (w.until) q.set("until", w.until);
  return `/usage/export?${q.toString()}`;
}

export function batchReason(reason: string, offset: number): string {
  return reason.replace(/\brecord (\d+)\b/, (_, n: string) => `record ${offset + Number(n)}`);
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
  const [progress, setProgress] = useState<string>();

  useEffect(() => {
    live.current = true;
    return () => {
      live.current = false;
    };
  }, []);

  const finish = (next?: { tone: Tone; text: string }) => {
    if (!live.current) return;
    setProgress(undefined);
    setBusy(undefined);
    if (next) setNotice(next);
  };

  const save = async () => {
    if (busy) return;
    setBusy("save");
    setNotice(undefined);
    setProgress(undefined);
    saved.clear();
    const summary = await host.call<UsageSummary>("GET", "/usage");
    if (!live.current) return;
    if (summary.status === 401) {
      finish();
      return unauthorized();
    }
    const summaryProblem = problem(summary);
    if (summaryProblem !== undefined) {
      return finish({ tone: "danger", text: t("readFailed", { reason: summaryProblem }) });
    }
    const oldest = summary.body?.oldest ? Date.parse(summary.body.oldest) : Number.NaN;
    const windows = Number.isNaN(oldest) ? [{}] : exportWindows(oldest, Date.now());
    const events: unknown[] = [];
    for (const [i, w] of windows.entries()) {
      if (windows.length > 1) setProgress(t("reading", { done: i + 1, total: windows.length }));
      const r = await host.call<{ events: unknown[] }>("GET", exportPath(w));
      if (!live.current) return;
      if (r.status === 401) {
        finish();
        return unauthorized();
      }
      const reason = problem(r);
      if (reason !== undefined || !r.body || !Array.isArray(r.body.events)) {
        return finish({ tone: "danger", text: t("readFailed", { reason: reason ?? t("notAHistoryReply") }) });
      }
      events.push(...r.body.events);
    }
    if (events.length === 0) return finish({ tone: "muted", text: t("empty") });
    const text = `${events.map((e) => JSON.stringify(e)).join("\n")}\n`;
    const name = historyFileName();
    setProgress(undefined);
    await saved.save(name, text, "application/x-ndjson");
    finish(host.saveFile ? undefined : { tone: "ok", text: t("savedTo", { count: events.length, name }) });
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
      return finish({
        tone: "danger",
        text: t("readFailed", { reason: e instanceof Error ? e.message : String(e) }),
      });
    }
    const parsed = historyRecords(text);
    if ("error" in parsed) return finish({ tone: "danger", text: t("notHistory") });
    const { records } = parsed;
    let imported = 0;
    let duplicates = 0;
    let tooOld = 0;
    const totals = () => {
      const parts = [t("added", { count: imported })];
      if (duplicates > 0) parts.push(t("duplicates", { count: duplicates }));
      if (tooOld > 0) parts.push(t("tooOld", { count: tooOld }));
      return parts;
    };
    const refresh = () => {
      if (imported > 0 && live.current) props.onImported();
    };
    for (let offset = 0; offset < records.length; offset += BATCH_SIZE) {
      if (live.current) setProgress(t("adding", { done: offset, total: records.length }));
      const batch = records.slice(offset, offset + BATCH_SIZE);
      const r = await host.call<ImportReply>("POST", "/usage/import", { events: batch });
      if (r.status === 401) {
        finish();
        refresh();
        if (live.current) unauthorized();
        return;
      }
      if (r.status === 409 && (!r.error?.code || r.error.code === "unsupported")) {
        return finish({ tone: "danger", text: t("memoryOnly") });
      }
      const reason = problem(r);
      if (reason !== undefined || !r.body) {
        const stopped = t("stopped", {
          first: offset + 1,
          last: offset + batch.length,
          reason: batchReason(reason ?? "", offset),
        });
        finish({ tone: "danger", text: offset > 0 ? [stopped, ...totals()].join(" ") : stopped });
        return refresh();
      }
      imported += r.body.imported;
      duplicates += r.body.duplicates;
      tooOld += r.body.too_old;
    }
    finish({ tone: "ok", text: [...totals(), t("countsInUsage")].join(" ") });
    refresh();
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
          {progress}
        </p>
      )}
      {saved.notice}
      {notice && <Notice tone={notice.tone}>{notice.text}</Notice>}
    </section>
  );
}
