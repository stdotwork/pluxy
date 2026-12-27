import { mkdirSync, readdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { basename, join } from "node:path";
import { dist as out, report } from "./perf/budget";
import { dedupeSelectors } from "./perf/selectors";

const PREFIX = "/panel/";
const ui = import.meta.dir;
mkdirSync(out, { recursive: true });
for (const name of readdirSync(out)) {
  if (name !== ".gitkeep") rmSync(join(out, name), { recursive: true });
}

function failed(logs: unknown[]): never {
  for (const log of logs) console.error(log);
  process.exit(1);
}

const contentHash = (data: string | Uint8Array) => Bun.hash(data).toString(36).padStart(8, "0").slice(-8);

const built = await Bun.build({
  entrypoints: [join(ui, "panel", "index.html")],
  outdir: out,
  minify: true,
  splitting: true,
  metafile: true,
  define: { "process.env.NODE_ENV": JSON.stringify("production") },
  publicPath: PREFIX,
  naming: { entry: "[name].[ext]", chunk: "[name]-[hash].[ext]", asset: "[name]-[hash].[ext]" },
});
if (!built.success) failed(built.logs);

const EMBEDDED_FONT = /url\("?data:font\/woff2;base64,([A-Za-z0-9+/=]+)"?\)/g;

async function stylesheet(name: string): Promise<string> {
  const styles = await Bun.build({ entrypoints: [join(ui, "kit", `${name}.css`)], minify: true });
  const sheet = styles.outputs[0];
  if (!styles.success || !sheet) return failed(styles.logs);
  const extracted = (await sheet.text()).replace(EMBEDDED_FONT, (_, data: string) => {
    const font = Buffer.from(data, "base64");
    const file = `font-${contentHash(font)}.woff2`;
    writeFileSync(join(out, file), font);
    return `url("${PREFIX}${file}")`;
  });
  const css = dedupeSelectors(extracted);
  const file = `${name}-${contentHash(css)}.css`;
  writeFileSync(join(out, file), css);
  return file;
}

function panelAsset(name: string, ext: string, data: Buffer | string) {
  const file = `${name}-${contentHash(data)}.${ext}`;
  writeFileSync(join(out, file), data);
  return `${PREFIX}${file}`;
}

const icons = [256, 512].map((size) => ({
  src: panelAsset("app", "png", readFileSync(join(ui, "brand", `icon-${size}.png`))),
  sizes: `${size}x${size}`,
  type: "image/png",
}));
const manifest = panelAsset(
  "manifest",
  "json",
  JSON.stringify({
    id: "/panel/",
    name: "pluxy",
    short_name: "pluxy",
    start_url: "/panel/",
    scope: "/panel/",
    display: "standalone",
    theme_color: "#111010",
    background_color: "#111010",
    icons,
    shortcuts: [
      { name: "Accounts", url: "/panel/#/accounts" },
      { name: "Usage", url: "/panel/#/usage" },
      { name: "Requests", url: "/panel/#/requests" },
    ],
  }),
);
writeFileSync(join(out, "offline.js"), readFileSync(join(ui, "panel", "offline.js")));

const [first, pages, last] = await Promise.all(["first", "pages", "last"].map(stylesheet));

const early = await Bun.build({ entrypoints: [join(ui, "panel", "early.ts")], minify: true, format: "iife" });
const earlyScript = await early.outputs[0]?.text();
if (!early.success || !earlyScript) failed(early.logs);
const earlyName = `early-${contentHash(earlyScript)}.js`;
writeFileSync(join(out, earlyName), earlyScript);

const chunks = built.metafile?.outputs ?? {};
const chunkOf = (path: string) => Object.keys(chunks).find((name) => basename(name) === basename(path));
const page = join(out, "index.html");
const html = readFileSync(page, "utf8");
const entry = /src="[^"]*\/([^"/]+\.js)"/.exec(html)?.[1];
if (!entry) failed(["index.html names no script"]);
const eager = new Set<string>();
const follow = (path: string) => {
  const name = chunkOf(path);
  if (!name || eager.has(basename(name))) return;
  eager.add(basename(name));
  for (const used of chunks[name]?.imports ?? []) if (used.kind === "import-statement") follow(used.path);
};
follow(entry);

const links = [
  `<script async src="${PREFIX}${earlyName}"></script>`,
  `<link rel="stylesheet" href="${PREFIX}${first}">`,
  `<link rel="stylesheet" data-later="${PREFIX}${pages}">`,
  `<link rel="stylesheet" href="${PREFIX}${last}">`,
  ...[...eager]
    .filter((name) => name !== entry)
    .map((name) => `<link rel="modulepreload" href="${PREFIX}${name}">`),
  `<link rel="manifest" href="${manifest}">`,
  `<link rel="apple-touch-icon" href="${icons[0]?.src}">`,
];
writeFileSync(page, html.replace("</title>", `</title>${links.join("")}`));

report(out);
