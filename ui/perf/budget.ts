import { readdirSync, readFileSync, statSync } from "node:fs";
import { join } from "node:path";

export const FIRST_LOAD_LIMIT_KB = 200;
export const TOTAL_LIMIT_KB = 650;

export const dist = join(import.meta.dir, "..", "..", "internal", "panel", "dist");

export function shouldPack(name: string, bytes: number) {
  return bytes >= 1024 && /\.(js|css)$/.test(name);
}

export function measured(folder: string) {
  const html = readFileSync(join(folder, "index.html"), "utf8");
  const linked = new Set(
    [...html.matchAll(/ (?:src|href)="\/panel\/([^"]+\.(?:js|css))"/g)].map((m) => m[1]),
  );
  const files = readdirSync(folder)
    .filter((name) => name !== ".gitkeep")
    .map((stored) => {
      const path = join(folder, stored);
      const name = stored.replace(/\.gz$/, "");
      const bytes = statSync(path).size;
      const kb = (shouldPack(stored, bytes) ? Bun.gzipSync(readFileSync(path)).length : bytes) / 1024;
      return { name, bytes, kb, first: name === "index.html" || linked.has(name) };
    })
    .sort((a, b) => Number(b.first) - Number(a.first) || b.kb - a.kb);
  const sum = (list: typeof files) => list.reduce((all, file) => all + file.kb, 0);
  return { files, firstKB: sum(files.filter((file) => file.first)), totalKB: sum(files) };
}

export function report(folder: string): boolean {
  const { files, firstKB, totalKB } = measured(folder);
  for (const { name, bytes, kb, first } of files)
    console.log(`${first ? "first" : "later"}  ${kb.toFixed(1).padStart(6)} KB  ${name} (${bytes} bytes)`);
  console.log(
    `first load ${firstKB.toFixed(1)} of ${FIRST_LOAD_LIMIT_KB} KB, everything ${totalKB.toFixed(1)} of ${TOTAL_LIMIT_KB} KB`,
  );
  return firstKB <= FIRST_LOAD_LIMIT_KB && totalKB <= TOTAL_LIMIT_KB;
}

if (import.meta.main && !report(dist)) {
  console.error(
    "The panel is over its size budget. A page's own code belongs behind later() in kit/pages/core.tsx, and its styles in kit/pages.css: see “Keeping it fast” in ui/README.md.",
  );
  process.exit(1);
}
