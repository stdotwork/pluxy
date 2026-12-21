export const SHARDS: Record<string, readonly string[]> = {
  usage: ["usage", "program", "transactions", "core steps", "tray"],
  tools: ["admission", "routing", "vault", "spawn", "sessions", "launcher", "claude-code", "open", "save"],
  agents: ["codex", "claude-desktop", "opencode", "omp", "grok", "hermes", "pi"],
  app: [
    "managed",
    "startup",
    "window",
    "window-no-tray",
    "privacy",
    "setup",
    "access",
    "early exit",
    "instances",
    "update",
    "bundled core",
    "local",
    "remote",
    "home view",
    "packaged",
  ],
  release: ["release gate"],
};

export const PLATFORM_SHARDS: Record<string, readonly string[]> = {
  platform: ["single instance", "login item", "window and tray"],
  package: ["bundle", "bundle release gate", "bundle core"],
  tools: ["admission", "program", "routing", "launcher", "vault"],
  open: ["open", "tray"],
  update: ["app update", "install"],
};

function sessionsOf(shards: Record<string, readonly string[]>, table: string): Set<string> {
  const all = new Set<string>();
  for (const [shard, names] of Object.entries(shards))
    for (const name of names) {
      if (all.has(name))
        throw new Error(`native/shards.ts: session ${name} is in more than one shard of ${table} (${shard})`);
      all.add(name);
    }
  return all;
}

export const SESSIONS: ReadonlySet<string> = new Set([
  ...sessionsOf(SHARDS, "SHARDS"),
  ...sessionsOf(PLATFORM_SHARDS, "PLATFORM_SHARDS"),
]);

export function selectShard(
  shard?: string,
  index?: string,
  total?: string,
  platform = false,
): ReadonlySet<string> {
  if (platform) {
    if (!shard) return new Set(Object.values(PLATFORM_SHARDS).flat());
    const sessions = PLATFORM_SHARDS[shard];
    if (!sessions)
      throw new Error(
        `no platform test shard ${shard}; native/shards.ts has ${Object.keys(PLATFORM_SHARDS).join(", ")}`,
      );
    return new Set(sessions);
  }
  if (!shard) return new Set(Object.values(SHARDS).flat());
  const names = Object.keys(SHARDS);
  const sessions = SHARDS[shard];
  if (!sessions) throw new Error(`no native test shard ${shard}; native/shards.ts has ${names.join(", ")}`);
  if (index !== undefined || total !== undefined) {
    if (total !== String(names.length) || index !== String(names.indexOf(shard)))
      throw new Error(
        `shard ${shard} is job ${index} of ${total} in CI's matrix, but native/shards.ts lists ${names.length} shards with ${shard} at ${names.indexOf(shard)}: list the shards ${names.join(", ")} in that order in desktop.yml`,
      );
  }
  return new Set(sessions);
}
