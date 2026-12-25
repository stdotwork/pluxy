import { useEffect, useState } from "preact/hooks";
import { Info } from "../../ui/kit/base";
import { SettingRow } from "../../ui/kit/parts/settingRow";
import { strings } from "../../ui/kit/strings";
import { Notice, PageHead, Switch, useKit } from "../../ui/kit/ui";
import type { AgentPage } from "./addonItems";
import { Backups } from "./backups";
import {
  CLIENT,
  connectInput,
  type Form,
  fresh,
  fromFile,
  isRole,
  PACKAGE,
  pickerRows,
  type ReadBack,
  type Replaced,
  ROLES,
  type Role,
  ready,
  settingsNote,
  WINDOW_1M,
  withCoreModels,
  withRoleModel,
  withRoleOneM,
} from "./claudeCodeForm";
import {
  chatGroups,
  FileChoice,
  FileKeyBackups,
  fileDefault,
  ModelInput,
  NumberInput,
  SaveButton,
  Section,
  StartSection,
  servedNames,
  ToolAgentTools,
  type ToolPreview,
  ToolTop,
  useStart,
  useToolSetup,
} from "./clientPage";
import { inHome } from "./environment";
import { EnvironmentBlock, LinuxBuildOffer, PathText, plainPath, useEnvironment } from "./environmentBlock";
import { useShown } from "./toolWords";

const t = strings("claudeCode", {
  title: "Claude Code",
  fileOne: "A file",
  fileRoot: "In a folder",
  filePath: "File",
  filePathHint: "A full path; a link (as stow makes) is followed and kept.",
  root: "Folder",
  rootHint: "A full path; the folder may be a link (as chezmoi can make).",
  inRoot: "File in the folder",
  models: "Models",
  modelMappings: "Model mappings",
  preselected:
    "Claude Code's own model names that your accounts do not serve start as the nearest model they do serve.",
  replaced: "{what} was {from}, which pluxy does not serve, so it now shows {to}.",
  replacedSave: "Save puts these in Claude Code's settings.",
  replacedConnect: "Connect again puts these in Claude Code's settings.",
  fableOneM: "Follows Sonnet's 1M context switch.",
  sameAsSonnet: "Same as Sonnet",
  oneM: "1M context",
  oneMNoteDefault:
    "Turning on 1M context writes [1m] after that model's name. While the auto-compact window is at its default, turning any switch on sets it to 1,000,000 tokens and turning every switch off returns it to {window}; another number you enter below stays. Leave it off unless that model supports a 1M window.",
  oneMNoteCustom:
    "Turning on 1M context writes [1m] after that model's name. Your auto-compact window stays at {window} tokens until you change it below. Leave it off unless that model supports a 1M window.",
  oneMNoteEntered:
    "Turning on 1M context writes [1m] after that model's name. The auto-compact window you enter below stays as typed. Leave it off unless that model supports a 1M window.",
  startup: "Starts with",
  startupNote: "The model Claude Code starts with: a model, or one of opus, sonnet, haiku and fable.",
  claudeDefault: "Claude Code's default",
  subagent: "Subagents",
  subagentNote: "The model subagents use. Empty: the same as the main model.",
  sameAsMain: "Same as the main model",
  context: "Context and auto-compaction",
  window: "Auto-compact window",
  windowNote:
    "Tokens. Starts at the shortest window among the models above, from 200000 to 1000000; another number you enter is kept.",
  pct: "Compacts at (%)",
  pctNote: "90 unless you change it. A lower number compacts earlier.",
  disable: "Turn off auto-compaction",
  disableNote: "Only /compact, typed by you, is left.",
  ranges:
    "Opus, Sonnet and Haiku each need a model, the auto-compact window a whole number from 100000 to 1000000, and the percentage a whole number from 1 to 100.",
  folderWsl: "A folder in the distribution, such as {example}.",
  firstRun: "Claude Code has not run here yet. Connect makes its folder.",
  firstRunAbout: "Before you start it",
  firstRunNote:
    "When Claude Code first starts, it asks you to pick a text style and whether you trust your project folder, but not to sign in.",
});

const LABELS: Record<Role, string> = { opus: "Opus", sonnet: "Sonnet", haiku: "Haiku", fable: "Fable" };

interface Preview extends ToolPreview {
  settings: ReadBack;
  create_folder?: string;
}

export function ClaudeCodePage() {
  const [where, setWhere] = useState<"default" | "file" | "root">("default");
  const [file, setFile] = useState("");
  const [root, setRoot] = useState("");
  const [inRoot, setInRoot] = useState("settings.json");
  const [form, setForm] = useState<Form>(fresh);
  const [read, setRead] = useState<Form>(fresh);
  const env = useEnvironment(PACKAGE, () => setForm(fresh()));
  const distro = env.selection?.wsl.distro;
  const typed = where === "file" ? file : where === "root" ? root : "";
  const selection =
    where === "file"
      ? { targets: [{ file: file.trim() }] }
      : where === "root"
        ? { targets: [{ root: root.trim(), path: inRoot.trim() }] }
        : {};
  const s = useToolSetup<Preview>({
    pkg: PACKAGE,
    name: t("title"),
    scan: "claude-code",
    env,
    selection,
    isDefault: where === "default",
    canRead: (where === "default" || typed.trim() !== "") && plainPath(typed, distro),
    settings: (p) => p.settings,
    onRead: (p) => {
      const f = fromFile(p.settings);
      setForm(f);
      setRead(f);
    },
  });
  const start = useStart({ s, client: CLIENT, folder: true });
  const shown = useShown();
  const served = servedNames(s);
  const [preselected, setPreselected] = useState<string>();
  const [replaced, setReplaced] = useState<Replaced[]>([]);
  const { api } = useKit();
  const servedKey = served ? [...served].join("\n") : "";
  const [answered, setAnswered] = useState<typeof s.settings>();
  const asking = !!served && !!s.settings && s.settings.state !== "refused" && answered !== s.settings;
  useEffect(() => {
    const settings = s.settings;
    if (!served || !settings || settings.state === "refused" || form !== read) return;
    let live = true;
    api.claudeCodeModels(settings).then(
      (r) => {
        if (!live) return;
        setAnswered(settings);
        if (!r.body) return;
        const core = r.body;
        const next = withCoreModels(
          form,
          core,
          "max_context_tokens" in settings && !!settings.max_context_tokens,
        );
        if (next === form) return;
        setForm((now) => (now === form ? next : now));
        setReplaced(core.replaced ?? []);
        if (settings.state === "configured") {
          setRead((now) => (now === form ? { ...now, windowDefault: next.windowDefault } : now));
          return;
        }
        setRead((now) => (now === form ? next : now));
        if (core.preselected !== undefined) setPreselected(core.preselected);
      },
      () => {
        if (live) setAnswered(settings);
      },
    );
    return () => {
      live = false;
    };
  }, [servedKey, s.settings]);
  const shownAs = (r: Replaced) =>
    r.what === "startup"
      ? form.startup
      : r.what === "subagent"
        ? form.subagent
        : isRole(r.what)
          ? form.models[r.what]
          : "";
  const stillReplaced = replaced.filter((r) => shownAs(r) === r.to);
  const whatLabel = (r: Replaced) =>
    r.what === "startup"
      ? t("startup")
      : r.what === "subagent"
        ? t("subagent")
        : isRole(r.what)
          ? LABELS[r.what]
          : r.what;
  const edit = (patch: Partial<Form>) => {
    s.setDone(false);
    setForm((f) => ({ ...f, ...patch }));
  };
  const setRoleModel = (role: Role, value: string) => {
    s.setDone(false);
    setForm((f) => withRoleModel(f, role, value));
  };
  const setOneM = (role: Role, on: boolean) => {
    s.setDone(false);
    setForm((f) => withRoleOneM(f, role, on));
  };
  const oneMNote =
    form.window === form.windowDefault || form.window === WINDOW_1M
      ? t("oneMNoteDefault", { window: form.windowDefault.toLocaleString("en-US") })
      : Number.isInteger(form.window) && form.window >= 100000 && form.window <= 1000000
        ? t("oneMNoteCustom", { window: form.window.toLocaleString("en-US") })
        : t("oneMNoteEntered");
  const unmade = s.preview?.create_folder;
  const pool = s.served.data?.models;
  const input = () => connectInput(form, unmade, pool ? pickerRows(pool) : undefined);
  const held = ready(form) ? [] : [t("ranges")];
  const dirty = JSON.stringify(form) !== JSON.stringify(read);
  const home = env.record?.home;
  const target = s.preview?.targets[0]?.target;
  const path =
    where === "default" ? (s.found?.config ?? target ?? settingsNote(home)) : (target ?? typed.trim());
  const refused = s.settings?.state === "refused";

  return (
    <div class="tool-page" data-tool="claude-code">
      <PageHead title={t("title")} />
      <ToolTop
        s={s}
        start={start}
        facts={[s.found?.version]}
        paths={[path]}
        held={held}
        choosing={asking}
        form={input}
        lines={
          <>
            {unmade && !s.stale && (
              <p>
                {t("firstRun")} <Info label={t("firstRunAbout")}>{t("firstRunNote")}</Info>
              </p>
            )}
            <LinuxBuildOffer error={s.failed} pkg={PACKAGE} record={env.record} onInstalled={s.load} />
          </>
        }
      />
      <EnvironmentBlock env={env} tool={t("title")} disabled={s.locked} />
      {s.addon === "on" && s.settings && !refused && (
        <Section title={t("models")} aside={<SaveButton s={s} dirty={dirty} form={input} held={held} />}>
          {stillReplaced.length > 0 && (
            <Notice tone="warn">
              {[
                ...stillReplaced.map((r) => t("replaced", { what: whatLabel(r), from: r.from, to: r.to })),
                t(s.settings.state === "configured" ? "replacedSave" : "replacedConnect"),
              ].join(" ")}
            </Notice>
          )}
          <SettingRow name={t("startup")} description={t("startupNote")}>
            <ModelInput
              label={t("startup")}
              value={form.startup}
              groups={chatGroups(s)}
              served={served}
              known={ROLES}
              empty={t("claudeDefault")}
              onInput={(v) => edit({ startup: v })}
            />
          </SettingRow>
          <SettingRow name={t("subagent")} description={t("subagentNote")}>
            <ModelInput
              label={t("subagent")}
              value={form.subagent}
              groups={chatGroups(s)}
              served={served}
              known={ROLES}
              empty={t("sameAsMain")}
              onInput={(v) => edit({ subagent: v })}
            />
          </SettingRow>
          <div class="tool-subgroup">
            {t("modelMappings")}
            <Info label={t("modelMappings")}>
              {preselected !== undefined && form.models.opus === preselected && <p>{t("preselected")}</p>}
              <p>{oneMNote}</p>
            </Info>
          </div>
          {(["opus", "sonnet", "haiku", "fable"] as const).map((role) => {
            const fableEmpty = role === "fable" && form.models.fable.trim() === "";
            return (
              <SettingRow key={role} name={LABELS[role]}>
                <span class="tool-inline">
                  <ModelInput
                    label={LABELS[role]}
                    value={form.models[role]}
                    groups={chatGroups(s)}
                    served={served}
                    empty={role === "fable" ? t("sameAsSonnet") : undefined}
                    onInput={(v) => setRoleModel(role, v)}
                  />
                  {fableEmpty ? (
                    <small class="tool-held">{t("fableOneM")}</small>
                  ) : (
                    <Switch
                      label={t("oneM")}
                      checked={form.oneM[role]}
                      onChange={(on) => setOneM(role, on)}
                    />
                  )}
                </span>
              </SettingRow>
            );
          })}
          <details class="tool-more tool-more-inner">
            <summary>{t("context")}</summary>
            <SettingRow name={t("window")} description={t("windowNote")}>
              <NumberInput
                label={t("window")}
                min={100000}
                max={1000000}
                step={1000}
                value={form.window}
                onInput={(v) => edit({ window: v ?? 0 })}
              />
            </SettingRow>
            <SettingRow name={t("pct")} description={t("pctNote")}>
              <NumberInput
                label={t("pct")}
                min={1}
                max={100}
                disabled={form.disable}
                value={form.pct}
                onInput={(v) => edit({ pct: v ?? 0 })}
              />
            </SettingRow>
            <SettingRow name={t("disable")} description={t("disableNote")}>
              <Switch label={t("disable")} checked={form.disable} onChange={(on) => edit({ disable: on })} />
            </SettingRow>
          </details>
        </Section>
      )}
      {s.addon === "on" && <ToolAgentTools s={s} />}
      {s.addon === "on" && (
        <StartSection
          key={JSON.stringify(env.selection)}
          s={s}
          start={start}
          folderNote={
            env.selection
              ? t("folderWsl", { example: shown.path(inHome(home ?? "~", "project")) })
              : undefined
          }
          extra={<LinuxBuildOffer error={start.error} pkg={PACKAGE} record={env.record} />}
        />
      )}
      {s.addon === "on" && (
        <FileKeyBackups
          s={s}
          start={start}
          program="claude"
          files={
            <FileChoice
              s={s}
              value={where}
              onChange={setWhere}
              options={[
                { value: "default", label: fileDefault(), note: settingsNote(home) },
                { value: "file", label: t("fileOne") },
                { value: "root", label: t("fileRoot") },
              ]}
            >
              {where === "file" && (
                <PathText
                  label={t("filePath")}
                  hint={t("filePathHint")}
                  value={file}
                  onInput={setFile}
                  distro={distro}
                  disabled={s.locked}
                />
              )}
              {where === "root" && (
                <>
                  <PathText
                    label={t("root")}
                    hint={t("rootHint")}
                    value={root}
                    onInput={setRoot}
                    distro={distro}
                    disabled={s.locked}
                  />
                  <PathText label={t("inRoot")} value={inRoot} onInput={setInRoot} disabled={s.locked} />
                </>
              )}
            </FileChoice>
          }
          backups={
            s.preview && (
              <Backups
                pkg={PACKAGE}
                pins={async () => s.preview?.targets}
                disabled={!s.writable}
                onBusy={s.setOutside}
                onChange={s.load}
                environment={env.selection}
              />
            )
          }
        />
      )}
    </div>
  );
}

export const claudeCodePage = (): AgentPage => ({
  id: "claude-code",
  package: PACKAGE,
  under: "tools",
  title: t("title"),
  render: () => <ClaudeCodePage />,
});
