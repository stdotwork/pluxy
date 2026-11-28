// The app's Claude Code page, on the shared tool-page parts (clientPage.tsx): how Claude Code
// stands and Connect in the head, its models, Start, and the settings file, key and backups,
// through the optional add-on pluxy/claude-code (next/app-tools/claude-code) and the launcher. The
// page is the window's own, not an extension page, because Connect gives the tool a key: the
// window names a vault secret's ID and the add-on's confirmation names its label; the key's value
// never reaches this webview. On Windows with WSL, the section under the head picks where Claude
// Code is set up and started: every call to the add-on and the launch then go to that environment
// (environmentBlock.tsx).

import { useEffect, useState } from "preact/hooks";
import { SettingRow } from "../../ui/kit/parts/settingRow";
import { strings } from "../../ui/kit/strings";
import { PageHead, Switch } from "../../ui/kit/ui";
import type { AgentPage } from "./addonItems";
import { Backups } from "./backups";
import {
  CLIENT,
  type Form,
  fresh,
  fromFile,
  PACKAGE,
  type ReadBack,
  ROLES,
  type Role,
  ready,
  settingsNote,
  WINDOW_1M,
  WINDOW_DEFAULT,
  withRoleModel,
  withRoleOneM,
  withServedModels,
} from "./claudeCodeForm";
import {
  FileChoice,
  FileKeyBackups,
  fileDefault,
  ModelInput,
  NumberInput,
  SaveButton,
  Section,
  StartSection,
  servedNames,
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
  tip: "Connect Claude Code to pluxy and start it",
  fileOne: "A file",
  fileRoot: "In a folder",
  filePath: "File",
  filePathHint: "A full path; a link (as stow makes) is followed and kept.",
  root: "Folder",
  rootHint: "A full path; the folder may be a link (as chezmoi can make).",
  inRoot: "File in the folder",
  models: "Models",
  modelsNote: "Choose which model each Claude Code tier uses.",
  modelMappings: "Model mappings",
  preselected:
    "Claude Code's own model names are not served by your accounts, so these start with {model}, one your accounts serve.",
  roleNote: "The model Claude Code uses for {role}.",
  fableNote: "Empty: the same as Sonnet.",
  fableOneM: "Follows Sonnet's 1M context switch.",
  sameAsSonnet: "Same as Sonnet",
  oneM: "1M context",
  oneMNoteDefault:
    "Turning on 1M context writes [1m] after that model's name. While the auto-compact window is at its default, turning any switch on sets it to 1,000,000 tokens and turning every switch off returns it to 200,000; another number you enter below stays. Leave it off unless that model supports a 1M window.",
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
  windowNote: "Tokens. 200000, or 1000000 with 1M context on; another number you enter is kept.",
  pct: "Compacts at (%)",
  pctNote: "90 unless you change it. A lower number compacts earlier.",
  disable: "Turn off auto-compaction",
  disableNote: "Only /compact, typed by you, is left.",
  ranges:
    "Opus, Sonnet and Haiku each need a model, the auto-compact window a whole number from 100000 to 1000000, and the percentage a whole number from 1 to 100.",
  folderWsl: "A folder in the distribution, such as {example}.",
  firstRun:
    "Claude Code has not run here yet. You can connect it now: Connect makes Claude Code's folder and puts pluxy's settings in it. When Claude Code first starts, it asks you to pick a text style and whether you trust your project folder, but not to sign in.",
});

const LABELS: Record<Role, string> = { opus: "Opus", sonnet: "Sonnet", haiku: "Haiku", fable: "Fable" };

interface Preview extends ToolPreview {
  settings: ReadBack;
  /** The folder Connect makes, `~/.claude`: Claude Code has not run here yet, so there is none. */
  create_folder?: string;
}

export function ClaudeCodePage() {
  const [where, setWhere] = useState<"default" | "file" | "root">("default");
  const [file, setFile] = useState("");
  const [root, setRoot] = useState("");
  const [inRoot, setInRoot] = useState("settings.json");
  const [form, setForm] = useState<Form>(fresh);
  const [read, setRead] = useState<Form>(fresh);
  // Another environment is another file: its form starts over.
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
  // A file pluxy has not set up starts with models pluxy serves when Claude Code's own are not.
  const [preselected, setPreselected] = useState<string>();
  const servedKey = served ? [...served].join("\n") : "";
  useEffect(() => {
    if (!served || s.settings?.state !== "not-configured") return;
    const next = withServedModels(form, [...served]);
    // Only a form the person has not edited: what they typed is theirs.
    if (next === form || JSON.stringify(form) !== JSON.stringify(read)) return;
    setForm(next);
    setRead(next);
    setPreselected(next.models.opus);
  }, [servedKey, s.settings?.state, read]);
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
    form.window === WINDOW_DEFAULT || form.window === WINDOW_1M
      ? t("oneMNoteDefault")
      : Number.isInteger(form.window) && form.window >= 100000 && form.window <= 1000000
        ? t("oneMNoteCustom", { window: form.window.toLocaleString("en-US") })
        : t("oneMNoteEntered");
  const unmade = s.preview?.create_folder;
  const input = () => ({
    ...(unmade ? { create_folder: unmade } : {}),
    ...Object.fromEntries(
      ROLES.flatMap((r) => [
        [r, form.models[r].trim()],
        [`${r}_1m`, (r !== "fable" || form.models[r].trim() !== "") && form.oneM[r]],
      ]),
    ),
    startup_model: form.startup.trim(),
    subagent_model: form.subagent.trim(),
    max_context_tokens: form.window,
    auto_compact_pct: form.pct,
    disable_auto_compact: form.disable,
  });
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
        form={input}
        lines={
          <>
            {unmade && !s.stale && <p>{t("firstRun")}</p>}
            <LinuxBuildOffer error={s.failed} pkg={PACKAGE} record={env.record} onInstalled={s.load} />
          </>
        }
      />
      <EnvironmentBlock env={env} tool={t("title")} disabled={s.locked} />
      {s.addon === "on" && s.settings && !refused && (
        <Section
          title={t("models")}
          subtitle={t("modelsNote")}
          aside={<SaveButton s={s} dirty={dirty} form={input} held={held} />}
        >
          <SettingRow name={t("startup")} description={t("startupNote")}>
            <ModelInput
              label={t("startup")}
              value={form.startup}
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
              served={served}
              known={ROLES}
              empty={t("sameAsMain")}
              onInput={(v) => edit({ subagent: v })}
            />
          </SettingRow>
          <div class="tool-subgroup">{t("modelMappings")}</div>
          <div class="tool-say">
            {preselected !== undefined && form.models.opus === preselected && (
              <p class="muted">{t("preselected", { model: preselected })}</p>
            )}
            <p class="muted">{oneMNote}</p>
          </div>
          {(["opus", "sonnet", "haiku", "fable"] as const).map((role) => {
            const fableEmpty = role === "fable" && form.models.fable.trim() === "";
            return (
              <SettingRow
                key={role}
                name={LABELS[role]}
                description={role === "fable" ? t("fableNote") : t("roleNote", { role: LABELS[role] })}
              >
                <span class="tool-inline">
                  <ModelInput
                    label={LABELS[role]}
                    value={form.models[role]}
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
  dest: "tools",
  under: "tools",
  title: t("title"),
  tip: t("tip"),
  render: () => <ClaudeCodePage />,
});
