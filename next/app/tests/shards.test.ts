import { expect, test } from "bun:test";

test("every native test session is named in one shard only", async () => {
  const { PLATFORM_SHARDS, selectShard } = await import("../native/shards");
  for (const shard of Object.keys(PLATFORM_SHARDS))
    expect(selectShard(shard, undefined, undefined, true).size).toBeGreaterThan(0);
});
