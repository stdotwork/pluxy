import { useEffect, useRef, useState } from "preact/hooks";
import { problem } from "../../ui/kit/api";
import { Info } from "../../ui/kit/base";
import type { Reply } from "../../ui/kit/host";
import { strings } from "../../ui/kit/strings";
import { Button, Choices, Facts, Notice, useAction, useLoad, whenText } from "../../ui/kit/ui";
import type { Selection } from "./environment";
import { reply } from "./host";
import { cancelled, nativeReply, useShown } from "./toolWords";

const t = strings("backups", {
  about: "Backups",
  intro: "A backup is a copy of the file as it is on disk now. The app keeps the newest {keep}.",
  create: "Create backup",
  versions: "Saved copies",
  empty: "No backups yet.",
  loading: "Loading…",
  files: { one: "{count} file", other: "{count} files" },
  present: "Present in backup · {size} B",
  absent: "Absent in backup; removed on restore",
  same: "The files are already the same as this copy.",
  unreadable: "Cannot compare settings; restoring replaces the whole file.",
  adds: "Restore adds",
  changes: "Restore changes",
  removes: "Restore removes",
  more: "{count} more settings",
  created: "Created on restore",
  restore: "Restore",
  different: "This copy is for different files. Select the files shown above and read them before restoring.",
  restoreHint:
    "Puts back the files as this copy has them and removes the ones it does not have. It makes no backup first.",
  delete: "Delete",
  deleteHint: "Deletes only this copy.",
  id: "Copy",
});

interface Version {
  id: string;
  created: number;
  files: { selected: string; path: string | null; target: string; exists: boolean; size: number }[];
}

interface Diff {
  same: boolean;
  files: {
    target: string;
    exists: boolean;
    now_exists: boolean;
    same: boolean;
    readable: boolean;
    changes: { path: string[]; restore: "adds" | "changes" | "removes" }[];
    more: number;
  }[];
}

let tickets = 0;
const newTicket = () => `backups-${Date.now().toString(36)}-${++tickets}`;

const fill = (s: string, v: Record<string, string | number>) =>
  s.replace(/\{(\w+)\}/g, (_, k) => String(v[k] ?? ""));

export function Backups(props: {
  pkg: string;
  targets: { target: string }[];
  disabled?: boolean;
  onChange?: () => void;
  environment?: Selection;
  onBusy?: (busy: boolean) => void;
}) {
  const shown = useShown();
  const tickets = useRef(new Set<string>());
  useEffect(() => {
    const open = tickets.current;
    return () => {
      for (const ticket of open) reply("program_cancel", { ticket });
      open.clear();
    };
  }, []);
  const tool = async <T,>(op: string, input: Record<string, unknown>, ticket?: string) => {
    if (ticket) tickets.current.add(ticket);
    try {
      return await nativeReply<T>("program_call", {
        package: props.pkg,
        op,
        input,
        ...(ticket ? { ticket } : {}),
        ...(props.environment !== undefined ? { environment: props.environment } : {}),
      });
    } finally {
      if (ticket) tickets.current.delete(ticket);
    }
  };
  const list = useLoad("backups", () => tool<{ backups: Version[]; keep: number }>("backup-list", {}));
  const [selected, setSelected] = useState<{ id: string; ticket: string; result?: Reply<Diff> }>();
  const versions = list.data?.backups ?? [];
  const version = versions.find((v) => v.id === selected?.id);
  const diff = selected?.result?.body;
  const error = selected?.result && problem(selected.result);
  const matches =
    version &&
    version.files.length === props.targets.length &&
    version.files.every((f, i) => f.target === props.targets[i]?.target);
  const [action, setAction] = useState<"restore" | "delete">();
  const show = (id?: string) => {
    setAction(undefined);
    if (selected && tickets.current.has(selected.ticket))
      reply("program_cancel", { ticket: selected.ticket });
    if (!id) return setSelected(undefined);
    const ticket = newTicket();
    setSelected({ id, ticket });
    tool<Diff>("backup-diff", { backup: id }, ticket).then((result) => {
      setSelected((current) => (current?.ticket === ticket ? { ...current, result } : current));
    });
  };
  const made = useRef<string | undefined>(undefined);
  const create = useAction(() => {
    list.reload();
    if (made.current) show(made.current);
  });
  const write = useAction(() => {
    list.reload();
    show(selected?.id);
    props.onChange?.();
  });
  const remove = useAction(() => {
    show();
    list.reload();
  });
  const writing = create.busy || write.busy || remove.busy;
  const busy = writing || props.disabled;
  const onBusy = useRef(props.onBusy);
  onBusy.current = props.onBusy;
  useEffect(() => onBusy.current?.(writing), [writing]);
  useEffect(() => () => onBusy.current?.(false), []);
  const when = (v: Version) =>
    (Number.isFinite(v.created) && whenText(new Date(v.created).toISOString(), "exact")) || String(v.created);

  const said = (e: string | undefined) => (e && !cancelled(e) ? e : undefined);
  const actionError = action === "restore" ? write.error : action === "delete" ? remove.error : undefined;
  const errors = [list.error, said(create.error), version && said(actionError)]
    .filter((e): e is string => !!e)
    .map((e) => shown.text(e));

  return (
    <div class="backups">
      {list.phase === "loading" && <p class="muted">{t("loading")}</p>}
      {errors.map((e) => (
        <Notice key={e} tone="danger">
          {e}
        </Notice>
      ))}
      <div class="backups-actions">
        <Button
          onClick={() =>
            create.run(async () => {
              const r = await tool<{ backup: string }>(
                "backup-create",
                { targets: props.targets },
                newTicket(),
              );
              made.current = r.body?.backup;
              return r;
            })
          }
          disabled={busy}
        >
          {t("create")}
        </Button>
        <Info label={t("about")}>{fill(t("intro"), { keep: list.data?.keep ?? 10 })}</Info>
      </div>
      {versions.length === 0 ? (
        list.data && !list.loading && <p class="muted">{t("empty")}</p>
      ) : (
        <Choices
          label={t("versions")}
          value={version?.id}
          disabled={busy || list.loading}
          choices={versions.map((v) => ({
            value: v.id,
            label: when(v),
            note: t("files", { count: v.files.length }),
          }))}
          onChange={show}
        />
      )}
      {version && (
        <div key={version.id} class="backups-version">
          <Facts rows={[[t("id"), when(version)]]} />
          {!selected?.result && <p class="muted">{t("loading")}</p>}
          {error && <Notice tone="danger">{shown.text(error)}</Notice>}
          {version.files.map((f, i) => {
            const d = diff?.files[i];
            return (
              <div key={f.target} class="backups-file">
                <Facts
                  rows={[
                    [shown.path(f.target), f.exists ? fill(t("present"), { size: f.size }) : t("absent")],
                  ]}
                />
                {d && !d.same && !d.now_exists && <p class="muted">{t("created")}</p>}
                {d && !d.same && !d.readable && <p class="muted">{t("unreadable")}</p>}
                {d && d.changes.length > 0 && (
                  <ul>
                    {d.changes.map((c) => (
                      <li key={JSON.stringify([c.restore, c.path])}>
                        {t(c.restore)} <code>{shown.text(c.path.join("."))}</code>
                      </li>
                    ))}
                    {d.more > 0 && <li>{fill(t("more"), { count: d.more })}</li>}
                  </ul>
                )}
              </div>
            );
          })}
          {diff?.same && <p class="muted">{t("same")}</p>}
          <div class="backups-actions">
            <Button
              busy={write.busy}
              disabled={busy || !matches || !diff || diff.same}
              onClick={() => {
                setAction("restore");
                write.run(() =>
                  tool("backup-restore", { backup: version.id, targets: props.targets }, newTicket()),
                );
              }}
            >
              {t("restore")}
            </Button>
            <small class="hint">{matches ? t("restoreHint") : t("different")}</small>
          </div>
          <div class="backups-actions">
            <Button
              busy={remove.busy}
              disabled={busy}
              onClick={() => {
                setAction("delete");
                remove.run(() => tool("backup-delete", { backup: version.id }, newTicket()));
              }}
            >
              {t("delete")}
            </Button>
            <small class="hint">{t("deleteHint")}</small>
          </div>
        </div>
      )}
    </div>
  );
}
