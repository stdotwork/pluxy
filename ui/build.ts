import { mkdirSync, readdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { version as oxcVersion } from "oxc-minify/package.json";
import { dist as out, report, shouldPack } from "./perf/budget";
import { groupText } from "./perf/groupText";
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

const minify = process.argv.includes("--dev") ? undefined : (await import("oxc-minify")).minify;
const options = { module: true, compress: { target: "es2015" }, mangle: true };
const textRevision = contentHash(readFileSync(join(ui, "perf", "groupText.ts")));
const revision = minify ? `${contentHash(JSON.stringify([oxcVersion, options, textRevision]))}-` : "";

const built = await Bun.build({
  entrypoints: [join(ui, "panel", "index.html")],
  minify: true,
  splitting: true,
  minChunkSize: 10 * 1024,
  define: { "process.env.NODE_ENV": JSON.stringify("production") },
  publicPath: PREFIX,
  naming: { entry: "[name].[ext]", chunk: `[name]-${revision}[hash].[ext]`, asset: "[name]-[hash].[ext]" },
});
if (!built.success) failed(built.logs);

function writeText(path: string, text: string | Buffer) {
  const bytes = Buffer.from(text);
  if (minify && shouldPack(path, bytes.length)) {
    writeFileSync(`${path}.gz`, Bun.gzipSync(bytes, { library: "libdeflate", level: 12 }));
  } else {
    writeFileSync(path, bytes);
  }
}

async function writeOutput(file: Bun.BuildArtifact) {
  const path = join(out, file.path);
  if (path.endsWith(".css")) return writeText(path, await file.text());
  if (!minify || !path.endsWith(".js")) return Bun.write(path, file);
  const { code, errors } = await minify(file.path, groupText(await file.text()), options);
  if (errors.length) failed(errors);
  writeText(path, code);
}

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
  writeText(join(out, file), css);
  return file;
}

function panelAsset(name: string, ext: string, data: Buffer | string) {
  const file = `${name}-${contentHash(data)}.${ext}`;
  writeFileSync(join(out, file), data);
  return `${PREFIX}${file}`;
}

function appIcon(size: number, format: "png" | "webp") {
  const data = readFileSync(join(ui, "brand", `icon-${size}.${format}`));
  return { src: panelAsset("app", format, data), sizes: `${size}x${size}`, type: `image/${format}` };
}

const touchIcon = appIcon(256, "png");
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
    icons: [touchIcon, appIcon(512, "webp")],
    shortcuts: [
      { name: "Accounts", url: "/panel/#/accounts" },
      { name: "Usage", url: "/panel/#/usage" },
      { name: "Requests", url: "/panel/#/requests" },
    ],
  }),
);
writeText(join(out, "offline.js"), readFileSync(join(ui, "panel", "offline.js")));

const [first, pages, last] = await Promise.all([
  stylesheet("first"),
  stylesheet("pages"),
  stylesheet("last"),
  ...built.outputs.map(writeOutput),
]);

const early = await Bun.build({ entrypoints: [join(ui, "panel", "early.ts")], minify: true, format: "iife" });
const earlyScript = await early.outputs[0]?.text();
if (!early.success || !earlyScript) failed(early.logs);
const earlyName = `early-${contentHash(earlyScript)}.js`;
writeText(join(out, earlyName), earlyScript);

const page = join(out, "index.html");
const html = readFileSync(page, "utf8");
if (!/src="[^"]*\/[^"/]+\.js"/.test(html)) failed(["index.html names no script"]);

const links = [
  `<script async src="${PREFIX}${earlyName}"></script>`,
  `<link rel="stylesheet" href="${PREFIX}${first}">`,
  `<link rel="stylesheet" data-later="${PREFIX}${pages}">`,
  `<link rel="stylesheet" href="${PREFIX}${last}">`,
  `<link rel="manifest" href="${manifest}">`,
  `<link rel="apple-touch-icon" href="${touchIcon.src}">`,
];
writeFileSync(page, html.replace("</title>", `</title>${links.join("")}`));

report(out);
