import type { ComponentChildren } from "preact";
import { useId, useState } from "preact/hooks";
import { problem, type ServedModel } from "../api";
import { Button, SegmentedControl, Select, Tabs } from "../base";
import { Icon, type IconName } from "../icons";
import { splitHash } from "../nav";
import { baseUrlFor, ConnectionCard, CopyValue, ProviderMark, SPEAKS_MARK, type Speaks } from "../parts";
import { usePrivacy } from "../privacy";
import { rich, strings } from "../strings";
import { Notice, PageHead, useCopy, useKit, useLoad } from "../ui";
import { onThisMachine } from "./setup.helpers";
import { pageTitle } from "./titles";
import { FreshKey, type MadeKey } from "./tools";
import { MODEL_PLACEHOLDER, toolKeyName, toolsAddress } from "./tools.helpers";

const t = strings("anotherTool", {
  lead: "Open your tool’s settings and choose OpenAI, Claude or Gemini. Match that choice below, then paste the address and key into the tool.",
  address: "Address",
  noAddress: "pluxy's address is not known yet.",
  thisComputer: "Only programs on this computer can reach it.",
  network:
    "Check {access} for an address to try from another computer. A firewall or your network settings may block the connection.",
  access: "Access",
  keyHeading: "Key",
  newKey: "New key",
  newKeySub: "Use the program’s name so you can recognize its requests",
  name: "Name",
  namePlaceholder: "e.g. Continue on my laptop",
  makeKey: "Make a key",
  makeFailed: "Could not make the key. {reason}",
  existingKey: "A key you have",
  existingKeySub: "Hidden until you show it",
  showInExamples: "Show it in the examples",
  revealFailed: "Could not read the key. {reason}",
  keysFailed: "Could not read your keys. {reason}",
  modelsFailed: "Could not read the models pluxy serves, so the example has no model name. {reason}",
  tryAgain: "Try again",
  modelHeading: "Model",
  modelHint: "If your tool asks which AI to use, paste this name into its Model field.",
  allModels: "See all models",
  addAccount: "Add an account",
  examplesHeading: "Examples",
  examplesLabel: "Examples",
  geminiCli: "Gemini CLI",
  geminiNote: "Gemini CLI uses these when it starts. Its model names must be ones your accounts serve.",
  openaiApi: "OpenAI API",
  openaiNote: "For terminal tools that read these settings, paste both lines before starting the tool.",
  claudeApi: "Claude API",
  claudeNote: "Programs built on Anthropic's SDK read these.",
  curl: "Test with curl",
  curlNote: "Sends one short message through pluxy.",
  shellLabel: "Shell",
  powershell: "PowerShell",
  cmd: "Command Prompt",
  noModels: "pluxy serves no models yet.",
  copy: "Copy",
  copied: "Copied",
  copyFailed: "Could not copy. Select the text and copy it yourself.",
  inExamples: "The key in the examples",
  noKeyYet: "Make or choose a key above",
  knownTools: "Coding tools pluxy knows, such as Claude Code and Codex, connect in one click on Tools.",
  backToTools: "Back to Tools",
});

const KEY_PLACEHOLDER = "<your pluxy key>";
const ADDRESS_PLACEHOLDER = "<pluxy address>";
const BLANKS = [KEY_PLACEHOLDER, ADDRESS_PLACEHOLDER, MODEL_PLACEHOLDER];

type ExampleId = "gemini" | "openai" | "claude" | "curl";

const EXAMPLES: readonly ExampleId[] = ["openai", "claude", "gemini", "curl"];

function exampleLabel(id: ExampleId): string {
  switch (id) {
    case "gemini":
      return t("geminiCli");
    case "openai":
      return t("openaiApi");
    case "claude":
      return t("claudeApi");
    case "curl":
      return t("curl");
  }
}

function exampleNote(id: ExampleId, noModels: boolean): string {
  switch (id) {
    case "gemini":
      return t("geminiNote");
    case "openai":
      return t("openaiNote");
    case "claude":
      return t("claudeNote");
    case "curl":
      return noModels ? t("noModels") : t("curlNote");
  }
}

function exampleMark(id: ExampleId) {
  if (id === "curl") return "terminal" as const;
  return <ProviderMark extension={SPEAKS_MARK[id]} size="small" />;
}

const exampleChoices = () =>
  EXAMPLES.map((id) => ({ value: id, label: exampleLabel(id), mark: exampleMark(id) }));

function firstModelId(models: readonly ServedModel[] | undefined): string | undefined {
  if (!models || models.length === 0) return undefined;
  const ids = models.map((m) => m.id).filter(Boolean);
  ids.sort((a, b) => a.localeCompare(b));
  return ids[0];
}

type Shell = "posix" | "powershell" | "cmd";

function exportLines(shell: Shell, pairs: readonly [string, string][]): string {
  switch (shell) {
    case "posix":
      return pairs.map(([name, value]) => `export ${name}=${value}`).join("\n");
    case "powershell":
      return pairs.map(([name, value]) => `$env:${name} = "${value}"`).join("\n");
    case "cmd":
      return pairs.map(([name, value]) => `set "${name}=${value}"`).join("\n");
  }
}

function curlLines(shell: Shell, openaiBase: string, key: string, model: string): string {
  const body = `{"model": "${model}", "messages": [{"role": "user", "content": "Hi"}]}`;
  switch (shell) {
    case "posix":
      return [
        `curl ${openaiBase}/chat/completions \\`,
        `  -H "Authorization: Bearer ${key}" \\`,
        `  -H "Content-Type: application/json" \\`,
        `  -d '${body}'`,
      ].join("\n");
    case "powershell":
      return [
        `Invoke-RestMethod -Method Post -Uri "${openaiBase}/chat/completions" \``,
        `  -Headers @{ Authorization = "Bearer ${key}" } \``,
        `  -ContentType "application/json" \``,
        `  -Body '${body}'`,
      ].join("\n");
    case "cmd":
      return [
        `curl.exe ${openaiBase}/chat/completions ^`,
        `  -H "Authorization: Bearer ${key}" ^`,
        `  -H "Content-Type: application/json" ^`,
        `  -d "${body.replaceAll('"', '\\"')}"`,
      ].join("\n");
  }
}

function snippetFor(
  kind: ExampleId,
  address: string | undefined,
  key: string,
  model: string,
  shell: Shell = "posix",
): string {
  const origin = address ? baseUrlFor(address, "claude") : ADDRESS_PLACEHOLDER;
  const openaiBase = address ? baseUrlFor(address, "openai") : `${ADDRESS_PLACEHOLDER}/v1`;
  switch (kind) {
    case "gemini":
      return exportLines(shell, [
        ["GOOGLE_GEMINI_BASE_URL", origin],
        ["GEMINI_API_KEY", key],
      ]);
    case "openai":
      return exportLines(shell, [
        ["OPENAI_BASE_URL", openaiBase],
        ["OPENAI_API_KEY", key],
      ]);
    case "claude":
      return exportLines(shell, [
        ["ANTHROPIC_BASE_URL", origin],
        ["ANTHROPIC_AUTH_TOKEN", key],
      ]);
    case "curl":
      return curlLines(shell, openaiBase, key, model);
  }
}

const TINTS =
  /(\bexport\b|^set\b|\$env:|\bcurl(?:\.exe)?\b|Invoke-RestMethod)|([A-Z][A-Z0-9_]{3,})(?=\s?=)|(?<=\s)(-{1,2}[A-Za-z][\w-]*)/gm;

function tinted(text: string): ComponentChildren[] {
  const parts: ComponentChildren[] = [];
  let from = 0;
  for (const m of text.matchAll(TINTS)) {
    const at = m.index ?? 0;
    if (at > from) parts.push(text.slice(from, at));
    const kind = m[1] ? "word" : m[2] ? "var" : "flag";
    parts.push(<span class={`another-tool-${kind}`}>{m[0]}</span>);
    from = at + m[0].length;
  }
  if (from < text.length) parts.push(text.slice(from));
  return parts;
}

function withBlanks(text: string): ComponentChildren[] {
  const parts: ComponentChildren[] = [];
  let rest = text;
  while (rest) {
    const next = BLANKS.map((b) => ({ b, at: rest.indexOf(b) }))
      .filter((x) => x.at >= 0)
      .sort((a, b) => a.at - b.at)[0];
    if (!next) {
      parts.push(...tinted(rest));
      break;
    }
    if (next.at > 0) parts.push(...tinted(rest.slice(0, next.at)));
    parts.push(<mark class="another-tool-blank">{next.b}</mark>);
    rest = rest.slice(next.at + next.b.length);
  }
  return parts;
}

function CopyButton(props: { value: string }) {
  const { state, copy } = useCopy(props.value);
  return (
    <>
      <Button size="small" variant="ghost" icon={state === "copied" ? "check" : "copy"} onClick={copy}>
        <span aria-live="polite">{state === "copied" ? t("copied") : t("copy")}</span>
      </Button>
      {state === "failed" && <Notice tone="danger">{t("copyFailed")}</Notice>}
    </>
  );
}

function StepHead(props: { n: number; id: string; title: string; end?: ComponentChildren }) {
  return (
    <div class="another-tool-step-head">
      <h2 id={props.id}>
        <span class="another-tool-step-n" aria-hidden="true">
          {props.n}
        </span>
        {props.title}
      </h2>
      {props.end}
    </div>
  );
}

function RowIcon(props: { name: IconName }) {
  return (
    <span class="another-tool-row-icon" aria-hidden="true">
      <Icon name={props.name} size={16} />
    </span>
  );
}

export function AnotherToolPage() {
  const { api, host, unauthorized } = useKit();
  const p = usePrivacy();
  const id = useId();
  const setup = useLoad("setup", api.setup);
  const keys = useLoad("keys", api.clientKeys);
  const models = useLoad("models", api.servedModels);

  const [label, setLabel] = useState("");
  const [making, setMaking] = useState(false);
  const [makeError, setMakeError] = useState<string>();
  const [fresh, setFresh] = useState<MadeKey>();

  const [pickedId, setPickedId] = useState<string>();
  const [revealing, setRevealing] = useState(false);
  const [revealError, setRevealError] = useState<string>();

  const [activeKey, setActiveKey] = useState<{ value: string; name: string }>();
  const [speaks, setSpeaks] = useState<Speaks>(() => {
    const selected = new URLSearchParams(splitHash(globalThis.location?.hash ?? "").query).get("api");
    return selected === "claude" || selected === "gemini" ? selected : "openai";
  });
  const [example, setExample] = useState<ExampleId>(speaks);
  const [windowsShell, setWindowsShell] = useState<Exclude<Shell, "posix">>("powershell");

  const found = setup.data;
  const address = toolsAddress(host.address, found);
  const network = found?.found.core.reachable_from_network;
  const remote = !onThisMachine(host.address);
  const shell: Shell = found?.found.core.os === "windows" ? windowsShell : "posix";

  const existingKeys = (keys.data?.keys ?? []).filter((k) => k.source !== "home");
  const selectedId =
    pickedId && existingKeys.some((k) => k.id === pickedId) ? pickedId : (existingKeys[0]?.id ?? "");
  const keyOptions = existingKeys.map((k) => {
    const name = toolKeyName(k, undefined, p.id);
    return { value: k.id, label: name.text, hint: name.named ? k.masked : undefined };
  });

  const served = firstModelId(models.data?.models);
  const model = served ?? MODEL_PLACEHOLDER;
  const noModels = !served && models.phase === "ready";

  const copyKey = activeKey?.value ?? KEY_PLACEHOLDER;
  const shownKey = activeKey ? (p.on ? p.id(activeKey.value) : activeKey.value) : KEY_PLACEHOLDER;
  const copyText = snippetFor(example, address, copyKey, model, shell);
  const shownText = snippetFor(example, address, shownKey, model, shell);
  const note = exampleNote(example, noModels);
  const panelId = `${id}-example`;

  const makeKey = async (e: Event) => {
    e.preventDefault();
    if (making) return;
    setMaking(true);
    setMakeError(undefined);
    const reply = await api.addClientKey(label.trim());
    setMaking(false);
    if (reply.status === 401) return unauthorized();
    const why = problem(reply);
    if (why) return setMakeError(t("makeFailed", { reason: p.text(why) }));
    if (!reply.body) return;
    setLabel("");
    const made = reply.body.key;
    setFresh({ id: made.id, value: reply.body.value, label: made.label });
    setActiveKey({ value: reply.body.value, name: toolKeyName(made, undefined, p.id).text });
    keys.reload();
  };

  const revealKey = async () => {
    if (revealing || !selectedId) return;
    setRevealing(true);
    setRevealError(undefined);
    const reply = await api.revealClientKey(selectedId);
    setRevealing(false);
    if (reply.status === 401) return unauthorized();
    const why = problem(reply);
    if (why) return setRevealError(t("revealFailed", { reason: p.text(why) }));
    if (!reply.body) return;
    setFresh(undefined);
    setActiveKey({ value: reply.body.value, name: toolKeyName(reply.body.key, undefined, p.id).text });
  };

  const reach =
    !remote && network !== undefined ? (
      <p class="another-tool-reach" data-network={network ? "yes" : "no"}>
        <Icon name={network ? "wifi" : "computer"} size={14} />
        <span>
          {network
            ? rich(t("network"), { access: <a href="#/settings/access">{t("access")}</a> })
            : t("thisComputer")}
        </span>
      </p>
    ) : null;
  return (
    <article class="another-tool-page" data-part="another-tool-page">
      <PageHead title={pageTitle("anotherTool")} />
      <header class="another-tool-intro">
        <span class="another-tool-marks" aria-hidden="true">
          {(["openai", "claude", "gemini"] as const).map((s) => (
            <ProviderMark key={s} extension={SPEAKS_MARK[s]} />
          ))}
        </span>
        <p class="another-tool-lead">{t("lead")}</p>
      </header>

      <section class="another-tool-step" aria-labelledby={`${id}-address`}>
        <StepHead n={1} id={`${id}-address`} title={t("address")} />
        {address ? (
          <ConnectionCard
            heading={false}
            address={address}
            speaks={speaks}
            onSpeaks={(s) => {
              setSpeaks(s);
              setExample(s);
            }}
            foot={reach ?? undefined}
          />
        ) : (
          <div class="connection-card" data-part="connection-card">
            <div class="another-tool-missing">
              <RowIcon name="globe" />
              <p class="connection-note">{t("noAddress")}</p>
            </div>
            {reach && <div class="connection-foot">{reach}</div>}
          </div>
        )}
      </section>

      <section class="another-tool-step" aria-labelledby={`${id}-key`}>
        <StepHead n={2} id={`${id}-key`} title={t("keyHeading")} />
        <div class="b-group another-tool-keys" data-part="group">
          <form class="b-group-row another-tool-key-row" onSubmit={makeKey}>
            <RowIcon name="plus" />
            <span class="b-group-main">
              <span class="b-group-title">{t("newKey")}</span>
              <span class="b-group-sub">{t("newKeySub")}</span>
            </span>
            <span class="another-tool-key-controls">
              <input
                type="text"
                class="another-tool-name"
                aria-label={t("name")}
                maxLength={64}
                value={label}
                placeholder={t("namePlaceholder")}
                onInput={(e) => setLabel(e.currentTarget.value)}
              />
              <Button variant="primary" type="submit" busy={making}>
                {t("makeKey")}
              </Button>
            </span>
          </form>
          {existingKeys.length > 0 && (
            <div class="b-group-row another-tool-key-row">
              <RowIcon name="key" />
              <span class="b-group-main">
                <span class="b-group-title">{t("existingKey")}</span>
                <span class="b-group-sub">{t("existingKeySub")}</span>
              </span>
              <span class="another-tool-key-controls">
                <span class="another-tool-select">
                  <Select
                    label={t("existingKey")}
                    value={selectedId}
                    options={keyOptions}
                    onChange={(value) => {
                      setPickedId(value);
                      setRevealError(undefined);
                    }}
                  />
                </span>
                <Button icon="eye" busy={revealing} disabled={!selectedId || revealing} onClick={revealKey}>
                  {t("showInExamples")}
                </Button>
              </span>
            </div>
          )}
        </div>
        {makeError && <Notice tone="danger">{makeError}</Notice>}
        {fresh && (
          <FreshKey
            value={fresh.value}
            name={fresh.label ? p.id(fresh.label) : undefined}
            onClose={() => setFresh(undefined)}
          />
        )}
        {revealError && <Notice tone="danger">{revealError}</Notice>}
        {keys.phase === "failed" && (
          <Notice tone="danger">
            {t("keysFailed", { reason: p.text(keys.error) })}{" "}
            <Button size="small" onClick={keys.reload}>
              {t("tryAgain")}
            </Button>
          </Notice>
        )}
      </section>

      <section class="another-tool-step" aria-labelledby={`${id}-model`}>
        <StepHead n={3} id={`${id}-model`} title={t("modelHeading")} />
        {served && (
          <>
            <p class="another-tool-lead">
              {t("modelHint")} <a href="#/models">{t("allModels")}</a>
            </p>
            <CopyValue value={served} />
          </>
        )}
        {noModels && (
          <p class="another-tool-lead">
            {t("noModels")} <a href="#/accounts">{t("addAccount")}</a>
          </p>
        )}
        {models.phase === "failed" && !models.data && (
          <Notice tone="danger">
            {t("modelsFailed", { reason: p.text(models.error) })}{" "}
            <Button size="small" onClick={models.reload}>
              {t("tryAgain")}
            </Button>
          </Notice>
        )}
      </section>

      <section class="another-tool-step" aria-labelledby={`${id}-examples`}>
        <StepHead n={4} id={`${id}-examples`} title={t("examplesHeading")} />
        <div class="another-tool-code" data-part="another-tool-example" data-example={example}>
          <div class="another-tool-code-head">
            <span class="another-tool-tabs">
              <Tabs
                label={t("examplesLabel")}
                choices={exampleChoices()}
                value={example}
                onChange={setExample}
                panelId={panelId}
              />
            </span>
            {shell !== "posix" && (
              <span class="another-tool-shell">
                <SegmentedControl
                  label={t("shellLabel")}
                  value={windowsShell}
                  onChange={setWindowsShell}
                  choices={[
                    { value: "powershell", label: t("powershell") },
                    { value: "cmd", label: t("cmd") },
                  ]}
                />
              </span>
            )}
            <span class="another-tool-code-tools">
              {activeKey && address && (example !== "curl" || served) && <CopyButton value={copyText} />}
            </span>
          </div>
          <pre
            id={panelId}
            class="another-tool-code-text"
            role="tabpanel"
            aria-label={exampleLabel(example)}
            // biome-ignore lint/a11y/noNoninteractiveTabindex: a tab panel with no focusable content takes focus, per the ARIA tabs pattern
            tabIndex={0}
          >
            {shownText.split("\n").map((line, at, lines) => (
              <span key={`${at}:${line}`} class="another-tool-line">
                {withBlanks(line)}
                {at < lines.length - 1 ? "\n" : ""}
              </span>
            ))}
          </pre>
          <div class="another-tool-code-foot">
            <p class="another-tool-note">
              <Icon name="info" size={14} />
              <span>{note}</span>
            </p>
            <span
              class="another-tool-keychip"
              data-state={activeKey ? "set" : "none"}
              title={t("inExamples")}
            >
              <Icon name="key" size={12} />
              <span class="sr-only">{t("inExamples")}: </span>
              {activeKey ? activeKey.name : t("noKeyYet")}
            </span>
          </div>
        </div>
      </section>

      <footer class="another-tool-back">
        <RowIcon name="tools" />
        <p>{t("knownTools")}</p>
        <a class="another-tool-back-link" href="#/tools">
          {t("backToTools")}
          <Icon name="chevron" size={12} />
        </a>
      </footer>
    </article>
  );
}
