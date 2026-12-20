import { useId, useState } from "preact/hooks";
import { problem, type ServedModel } from "../api";
import { Icon } from "../icons";
import { baseUrlFor, ConnectionCard, type Speaks } from "../parts/connectionCard";
import { usePrivacy } from "../privacy";
import type { PageDef } from "../shell";
import { rich, strings } from "../strings";
import { Button, Notice, PageHead, useCopy, useKit, useLoad } from "../ui";
import { onThisMachine } from "./setup.helpers";
import { FreshKey, type MadeKey } from "./tools";
import { MODEL_PLACEHOLDER, toolKeyName, toolsAddress } from "./tools.helpers";

const t = strings("anotherTool", {
  title: "Another tool",
  lead: "Any program that can use the OpenAI, Claude or Gemini API can send its requests through pluxy. Give it pluxy's address and a key.",
  address: "Address",
  connectTitle: "Point a tool at pluxy",
  noAddress: "pluxy's address is not known yet.",
  thisComputer: "Only programs on this computer can reach it.",
  network:
    "Check {remoteAccess} for an address to try from another computer. A firewall or your network settings may block the connection.",
  remoteAccess: "Remote access",
  otherProgramsLink: "Addresses for other programs",
  keyHeading: "A key for it",
  name: "Name",
  namePlaceholder: "e.g. Gemini CLI on my laptop",
  makeKey: "Make a key",
  makeFailed: "Could not make the key. {reason}",
  existingKey: "Or use a key you have",
  showInExamples: "Show it in the examples",
  revealFailed: "Could not read the key. {reason}",
  keysFailed: "Could not read your keys. {reason}",
  modelsFailed: "Could not read the models pluxy serves, so the example has no model name. {reason}",
  tryAgain: "Try again",
  examplesHeading: "Examples",
  examplesLabel: "Examples",
  geminiCli: "Gemini CLI",
  geminiNote: "Gemini CLI uses these when it starts. Its model names must be ones your accounts serve.",
  openaiApi: "OpenAI API",
  openaiNote: "Most programs that speak the OpenAI API read these two.",
  claudeApi: "Claude API",
  claudeNote: "Programs built on Anthropic's SDK read these.",
  curl: "Test with curl",
  shellLabel: "Shell",
  powershell: "PowerShell",
  cmd: "Command Prompt",
  noModels: "pluxy serves no models yet.",
  copy: "Copy",
  copied: "Copied",
  copyFailed: "Could not copy. Select the text and copy it yourself.",
  knownTools: "Coding tools pluxy knows, such as Claude Code and Codex, connect in one click on Tools.",
  backToTools: "Back to Tools",
});

const KEY_PLACEHOLDER = "<your pluxy key>";
const ADDRESS_PLACEHOLDER = "<pluxy address>";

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

function exampleNote(id: ExampleId, noModels: boolean): string | undefined {
  switch (id) {
    case "gemini":
      return t("geminiNote");
    case "openai":
      return t("openaiNote");
    case "claude":
      return t("claudeNote");
    case "curl":
      return noModels ? t("noModels") : undefined;
  }
}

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

function CopyButton(props: { value: string }) {
  const { state, copy } = useCopy(props.value);
  return (
    <>
      <Button onClick={copy}>{state === "copied" ? t("copied") : t("copy")}</Button>
      {state === "failed" && <Notice tone="danger">{t("copyFailed")}</Notice>}
    </>
  );
}

export function AnotherToolPage() {
  const { api, host, unauthorized } = useKit();
  const p = usePrivacy();
  const id = useId();
  const setup = useLoad(api.setup);
  const keys = useLoad(api.clientKeys);
  const models = useLoad(api.servedModels);

  const [label, setLabel] = useState("");
  const [making, setMaking] = useState(false);
  const [makeError, setMakeError] = useState<string>();
  const [fresh, setFresh] = useState<MadeKey>();

  const [pickedId, setPickedId] = useState<string>();
  const [revealing, setRevealing] = useState(false);
  const [revealError, setRevealError] = useState<string>();

  const [activeKey, setActiveKey] = useState<string>();
  const [speaks, setSpeaks] = useState<Speaks>("openai");
  const [example, setExample] = useState<ExampleId>("openai");
  const [windowsShell, setWindowsShell] = useState<Exclude<Shell, "posix">>("powershell");

  const found = setup.data;
  const address = toolsAddress(host.address, found);
  const network = found?.found.core.reachable_from_network;
  const remote = !onThisMachine(host.address);
  const shell: Shell = found?.found.core.os === "windows" ? windowsShell : "posix";

  const existingKeys = (keys.data?.keys ?? []).filter((k) => k.source !== "home");
  const selectedId =
    pickedId && existingKeys.some((k) => k.id === pickedId) ? pickedId : (existingKeys[0]?.id ?? "");

  const served = firstModelId(models.data?.models);
  const model = served ?? MODEL_PLACEHOLDER;
  const noModels = !served && models.phase === "ready";

  const copyKey = activeKey ?? KEY_PLACEHOLDER;
  const shownKey = activeKey ? (p.on ? p.id(activeKey) : activeKey) : KEY_PLACEHOLDER;
  const copyText = snippetFor(example, address, copyKey, model, shell);
  const shownText = snippetFor(example, address, shownKey, model, shell);
  const note = exampleNote(example, noModels);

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
    setFresh({
      id: reply.body.key.id,
      value: reply.body.value,
      label: reply.body.key.label,
    });
    setActiveKey(reply.body.value);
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
    setActiveKey(reply.body.value);
  };

  return (
    <article class="another-tool-page" data-part="another-tool-page">
      <PageHead title={t("title")} />
      <p class="another-tool-lead">{t("lead")}</p>

      <section class="another-tool-connection" aria-label={t("address")}>
        {address ? (
          <ConnectionCard
            address={address}
            speaks={speaks}
            onSpeaks={(s) => {
              setSpeaks(s);
              setExample(s);
            }}
          />
        ) : (
          <section class="connection-card card" data-part="connection-card" aria-labelledby={`${id}-conn`}>
            <header class="side-card-head">
              <h2 id={`${id}-conn`}>{t("connectTitle")}</h2>
            </header>
            <p class="connection-note">{t("noAddress")}</p>
          </section>
        )}
        <div class="another-tool-connection-foot">
          {!remote && network !== undefined && (
            <p class="another-tool-reach">
              <span class="another-tool-reach-dot" data-network={network ? "yes" : "no"} aria-hidden="true" />
              <span>
                {network
                  ? rich(t("network"), { remoteAccess: <a href="#/settings/remote">{t("remoteAccess")}</a> })
                  : t("thisComputer")}
              </span>
            </p>
          )}
          <a class="another-tool-foot-link" href="#/settings/network">
            {t("otherProgramsLink")}
            <Icon name="chevron" size={12} />
          </a>
        </div>
      </section>

      <section class="another-tool-section card" aria-labelledby={`${id}-key`}>
        <h2 id={`${id}-key`}>{t("keyHeading")}</h2>
        <form class="another-tool-make" onSubmit={makeKey}>
          <label class="field another-tool-name" data-part="field">
            <span class="label">{t("name")}</span>
            <input
              type="text"
              maxLength={64}
              value={label}
              placeholder={t("namePlaceholder")}
              onInput={(e) => setLabel(e.currentTarget.value)}
            />
          </label>
          <Button variant="primary" type="submit" busy={making}>
            {t("makeKey")}
          </Button>
        </form>
        {makeError && <Notice tone="danger">{makeError}</Notice>}
        {fresh && (
          <FreshKey
            value={fresh.value}
            name={fresh.label ? p.id(fresh.label) : undefined}
            onClose={() => setFresh(undefined)}
          />
        )}
        {existingKeys.length > 0 && (
          <div class="another-tool-existing">
            <label class="field another-tool-select" data-part="field">
              <span class="label">{t("existingKey")}</span>
              <select
                data-slot="select-trigger"
                value={selectedId}
                onChange={(e) => {
                  setPickedId(e.currentTarget.value);
                  setRevealError(undefined);
                }}
              >
                {existingKeys.map((k) => (
                  <option key={k.id} value={k.id}>
                    {toolKeyName(k, undefined, p.id).text}
                  </option>
                ))}
              </select>
            </label>
            <Button busy={revealing} disabled={!selectedId || revealing} onClick={revealKey}>
              {t("showInExamples")}
            </Button>
          </div>
        )}
        {revealError && <Notice tone="danger">{revealError}</Notice>}
        {keys.phase === "failed" && (
          <Notice tone="danger">
            {t("keysFailed", { reason: p.text(keys.error) })}{" "}
            <Button onClick={keys.reload}>{t("tryAgain")}</Button>
          </Notice>
        )}
      </section>

      <section class="another-tool-section card" aria-labelledby={`${id}-examples`}>
        <h2 id={`${id}-examples`}>{t("examplesHeading")}</h2>
        <div class="another-tool-tabs segments" role="radiogroup" aria-label={t("examplesLabel")}>
          {EXAMPLES.map((item) => (
            <label key={item} class="segment">
              <input
                type="radio"
                name={`${id}-example`}
                value={item}
                checked={example === item}
                onChange={() => setExample(item)}
              />
              <span>{exampleLabel(item)}</span>
            </label>
          ))}
        </div>
        {shell !== "posix" && (
          <div class="another-tool-tabs segments" role="radiogroup" aria-label={t("shellLabel")}>
            {(["powershell", "cmd"] as const).map((item) => (
              <label key={item} class="segment">
                <input
                  type="radio"
                  name={`${id}-shell`}
                  value={item}
                  checked={windowsShell === item}
                  onChange={() => setWindowsShell(item)}
                />
                <span>{t(item)}</span>
              </label>
            ))}
          </div>
        )}
        <div class="tool-file" data-part="another-tool-example" data-example={example}>
          <div class="tool-file-head">
            <span>{exampleLabel(example)}</span>
            <CopyButton value={copyText} />
          </div>
          {/* biome-ignore lint/a11y/noNoninteractiveTabindex: a long line scrolls sideways, and keys must reach it */}
          <pre class="tool-text" tabIndex={0}>
            {shownText}
          </pre>
        </div>
        {note && <p class="muted">{note}</p>}
        {example === "curl" && models.phase === "failed" && !models.data && (
          <Notice tone="danger">
            {t("modelsFailed", { reason: p.text(models.error) })}{" "}
            <Button onClick={models.reload}>{t("tryAgain")}</Button>
          </Notice>
        )}
      </section>

      <p class="another-tool-back muted">
        {t("knownTools")} <a href="#/tools">{t("backToTools")}</a>
      </p>
    </article>
  );
}

export const anotherToolPage = (): PageDef => ({
  id: "another-tool",
  under: "tools",
  title: t("title"),
  addresses: ["tools/other"],
  render: () => <AnotherToolPage />,
});
