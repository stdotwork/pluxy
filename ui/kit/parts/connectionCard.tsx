import type { ComponentChildren } from "preact";
import { useId, useState } from "preact/hooks";
import type { ClientKey } from "../api/config";
import type { SetupClient } from "../api/setup";
import { Button } from "../base";
import { Icon } from "../icons";
import { usePrivacy } from "../privacy";
import { strings } from "../strings";
import { useCopy } from "../ui";
import { ProviderMark } from "./providerMark";

const t = strings("parts.connectionCard", {
  title: "Point a tool at pluxy",
  tools: "Tools",
  speaks: "The API your tool speaks",
  openai: "OpenAI",
  claude: "Claude",
  gemini: "Gemini",
  baseUrl: "Base URL",
  openaiNote: "OpenAI-compatible",
  claudeNote: "Anthropic Messages",
  geminiNote: "Gemini API",
  copy: "Copy",
  copied: "Copied",
  notCopied: "Not copied",
  key: "Key",
  keyFor: "Key · {name}",
  keys: "Keys",
  keyHelp: "Make a key, or show one you made before, on Tools.",
  noAddress: "This page cannot tell pluxy's address. Tools shows the address pluxy listens on.",
  setUp: "Set up: {name}",
  notSetUp: "Not set up yet: {name}",
  toolsHere: "Coding tools here",
});

export type Speaks = "openai" | "claude" | "gemini";

export function baseUrlFor(origin: string, speaks: Speaks): string {
  const o = origin.replace(/\/+$/, "");
  return speaks === "openai" ? `${o}/v1` : o;
}

const NOTE: Record<Speaks, () => string> = {
  openai: () => t("openaiNote"),
  claude: () => t("claudeNote"),
  gemini: () => t("geminiNote"),
};

export const SPEAKS_MARK: Record<Speaks, string> = {
  openai: "openai",
  claude: "pluxy/claude",
  gemini: "pluxy/gemini",
};

const SPEAKS: readonly Speaks[] = ["openai", "claude", "gemini"];

export function speaksName(speaks: Speaks): string {
  return t(speaks);
}

export function CopyValue(props: { value: string; icon?: "link" | "key"; title?: string }) {
  const copy = useCopy(props.value);
  const word = copy.state === "copied" ? t("copied") : copy.state === "failed" ? t("notCopied") : t("copy");
  return (
    <div class="connection-value" data-copied={copy.state}>
      {props.icon && <Icon name={props.icon} size={14} />}
      <code class="mono" title={props.title ?? props.value}>
        {props.value}
      </code>
      <Button
        size="small"
        variant="ghost"
        icon={copy.state === "copied" ? "check" : "copy"}
        onClick={copy.copy}
      >
        <span aria-live="polite">{word}</span>
      </Button>
    </div>
  );
}

export function ConnectionCard(props: {
  address?: string;
  keys?: ClientKey[];
  clients?: SetupClient[];
  speaks?: Speaks;
  onSpeaks?: (speaks: Speaks) => void;
  heading?: boolean;
  foot?: ComponentChildren;
}) {
  const p = usePrivacy();
  const id = useId();
  const [ownSpeaks, setOwnSpeaks] = useState<Speaks>("openai");
  const speaks = props.speaks ?? ownSpeaks;
  const setSpeaks = props.onSpeaks ?? setOwnSpeaks;
  const url = props.address ? baseUrlFor(props.address, speaks) : undefined;
  const key = props.keys?.[0];
  const known = (props.clients ?? []).filter((c) => c.state !== "unchecked");
  const setUp = known.filter((c) => c.state === "configured");
  const notYet = known.filter((c) => c.installed && c.state !== "configured");
  const heading = props.heading ?? true;
  return (
    <section
      class="connection-card"
      data-part="connection-card"
      data-heading={heading ? undefined : "none"}
      aria-labelledby={heading ? `${id}-t` : undefined}
    >
      {heading && (
        <header class="connection-head">
          <h2 id={`${id}-t`}>{t("title")}</h2>
          <a class="connection-link" href="#/tools">
            {t("tools")}
            <Icon name="chevron" size={12} />
          </a>
        </header>
      )}
      <div class="connection-body">
        <div
          class="b-segmented connection-speaks"
          data-part="segmented"
          role="radiogroup"
          aria-label={t("speaks")}
        >
          {SPEAKS.map((s) => (
            <label key={s} class="b-segment connection-speak" data-part="segment">
              <input
                type="radio"
                class="b-segment-input"
                name={`${id}-speaks`}
                value={s}
                checked={speaks === s}
                onChange={() => setSpeaks(s)}
              />
              <ProviderMark extension={SPEAKS_MARK[s]} size="small" />
              {t(s)}
            </label>
          ))}
        </div>
        {url ? (
          <div class="connection-field">
            <div class="connection-label">
              <span class="connection-label-name">{t("baseUrl")}</span>
              <span class="connection-note">{NOTE[speaks]()}</span>
            </div>
            <CopyValue value={url} icon="link" />
          </div>
        ) : (
          <p class="connection-note">{t("noAddress")}</p>
        )}
        {key && (
          <div class="connection-field">
            <div class="connection-label">
              <span class="connection-label-name">
                {key.label ? t("keyFor", { name: p.id(key.label) }) : t("key")}
              </span>
              <a href="#/tools">
                {t("keys")}
                <Icon name="chevron" size={12} />
              </a>
            </div>
            <div class="connection-value" data-masked="" title={t("keyHelp")}>
              <Icon name="key" size={14} />
              <code class="mono">{key.masked}</code>
            </div>
          </div>
        )}
      </div>
      {(setUp.length > 0 || notYet.length > 0) && (
        <ul class="connection-tools" aria-label={t("toolsHere")}>
          {setUp.map((c) => (
            <li key={c.id}>
              <a
                class="tool-chip"
                data-state="configured"
                href="#/tools"
                aria-label={t("setUp", { name: c.name })}
              >
                <Icon name="check" size={12} />
                {c.name}
              </a>
            </li>
          ))}
          {notYet.map((c) => (
            <li key={c.id}>
              <a
                class="tool-chip"
                data-state="not-configured"
                href="#/tools"
                aria-label={t("notSetUp", { name: c.name })}
              >
                <Icon name="plus" size={12} />
                {c.name}
              </a>
            </li>
          ))}
        </ul>
      )}
      {props.foot !== undefined && <div class="connection-foot">{props.foot}</div>}
    </section>
  );
}
