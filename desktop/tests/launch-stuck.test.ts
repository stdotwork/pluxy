import { expect, test } from "bun:test";
import { Launch } from "../native/launch";

const win = process.platform === "win32";

test("a silent app is reported alive, with its counters and its process", async () => {
  const l = new Launch(
    win ? process.execPath : "sleep",
    "silent",
    { ...process.env },
    win ? ["-e", "setTimeout(() => {}, 300_000)"] : ["300"],
  );
  try {
    expect(await l.next("bundled", 300)).toBeUndefined();
    const text = await l.stuck();
    expect(text).toContain(`app pid ${l.pid}: still running`);
    expect(text).toContain("printed 0 lines, 0 bytes");
    if (!win) {
      expect(text).toContain("sleep 300");
      expect(text).toContain("children: none");
    }
  } finally {
    l.kill();
    await l.exited;
  }
});

test("a gone app is reported gone, and nothing throws", async () => {
  const l = new Launch(process.execPath, "gone", { ...process.env }, [
    "-e",
    "process.stdout.write('hi\\n'); process.stderr.write('err\\n');",
  ]);
  await l.exited;
  const text = await l.stuck();
  expect(text).toContain("gone (exit 0");
  expect(text).toContain("printed 2 lines, 7 bytes");
});
