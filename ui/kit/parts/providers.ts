export interface ProviderInfo {
  name: string;
  account?: string;
  phrase?: string;
  pools?: false;
  keyOnly?: true;
}

const PROVIDERS: Readonly<Record<string, ProviderInfo>> = {
  claude: { name: "Claude" },
  codex: { name: "ChatGPT (Codex)" },
  gemini: { name: "Gemini" },
  "openai-compatible": {
    name: "Other service",
    account: "account for another service",
    phrase: "another service",
    pools: false,
    keyOnly: true,
  },
  xai: { name: "Grok (xAI)" },
  antigravity: { name: "Antigravity" },
  devin: { name: "Devin" },
  kimi: { name: "Kimi Code" },
  meta: { name: "Meta Muse" },
  vertex: { name: "Vertex AI" },
  "ai-studio": { name: "AI Studio" },
  aistudio: { name: "AI Studio" },
  "ollama-quota": { name: "Ollama Cloud" },
  "zai-quota": { name: "Z.ai" },
};

export const providerId = (extension: string | undefined) =>
  (extension ?? "").slice((extension ?? "").lastIndexOf("/") + 1);

export function knownProvider(extension: string | undefined): ProviderInfo | undefined {
  const id = providerId(extension);
  return Object.hasOwn(PROVIDERS, id) ? PROVIDERS[id] : undefined;
}

export function humanizedId(extension: string): string {
  const words = providerId(extension).replace(/[-_]+/g, " ").trim();
  return words.charAt(0).toUpperCase() + words.slice(1);
}

export function providerTitle(extension: string, title?: string): string {
  return knownProvider(extension)?.name ?? (title?.trim() || humanizedId(extension));
}

export function providerPhrase(extension: string, title?: string): string {
  const known = knownProvider(extension);
  return known?.phrase ?? known?.name ?? providerTitle(extension, title);
}

export function providerAccount(extension: string, title?: string): string {
  const known = knownProvider(extension);
  return known?.account ?? `${providerTitle(extension, title)} account`;
}

export const providerPools = (extension: string | undefined) => knownProvider(extension)?.pools !== false;
