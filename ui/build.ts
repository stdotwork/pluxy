import { mkdirSync, readdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { join } from "node:path";

const out = join(import.meta.dir, "..", "internal", "panel", "dist");
mkdirSync(out, { recursive: true });
for (const name of readdirSync(out)) {
  if (name !== ".gitkeep") rmSync(join(out, name), { recursive: true });
}

const result = await Bun.build({
  entrypoints: [join(import.meta.dir, "panel", "index.html")],
  outdir: out,
  minify: true,
  define: { "process.env.NODE_ENV": JSON.stringify("production") },
  publicPath: "/panel/",
  naming: { entry: "[name].[ext]", chunk: "[name]-[hash].[ext]", asset: "[name]-[hash].[ext]" },
});
if (!result.success) {
  for (const log of result.logs) console.error(log);
  process.exit(1);
}
const contentHash = (data: string | Uint8Array) => Bun.hash(data).toString(36).padStart(8, "0").slice(-8);
const EMBEDDED_FONT = /url\("?data:font\/woff2;base64,([A-Za-z0-9+/=]+)"?\)/g;
for (const name of readdirSync(out).filter((file) => file.endsWith(".css"))) {
  const path = join(out, name);
  const css = readFileSync(path, "utf8").replace(EMBEDDED_FONT, (_, data: string) => {
    const font = Buffer.from(data, "base64");
    const file = `font-${contentHash(font)}.woff2`;
    writeFileSync(join(out, file), font);
    console.log(`${file}  ${font.length} bytes`);
    return `url("/panel/${file}")`;
  });
  const hashed = `index-${contentHash(css)}.css`;
  writeFileSync(join(out, hashed), css);
  rmSync(path);
  const page = join(out, "index.html");
  writeFileSync(page, readFileSync(page, "utf8").replaceAll(name, hashed));
  console.log(`${hashed}  ${css.length} bytes, ${Bun.gzipSync(css).length} gzipped`);
}
for (const o of result.outputs.filter((output) => !output.path.endsWith(".css"))) {
  const size = o.size;
  const gz = Bun.gzipSync(new Uint8Array(await o.arrayBuffer())).length;
  console.log(`${o.path.slice(out.length + 1)}  ${size} bytes, ${gz} gzipped`);
}

function panelAsset(name: string, ext: string, data: Buffer | string) {
  const file = `${name}-${contentHash(data)}.${ext}`;
  writeFileSync(join(out, file), data);
  return `/panel/${file}`;
}

const icons = [256, 512].map((size) => ({
  src: panelAsset("app", "png", readFileSync(join(import.meta.dir, "brand", `icon-${size}.png`))),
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
const index = join(out, "index.html");
writeFileSync(
  index,
  readFileSync(index, "utf8").replace(
    "</head>",
    `<link rel="manifest" href="${manifest}"><link rel="apple-touch-icon" href="${icons[0]?.src}"></head>`,
  ),
);
writeFileSync(join(out, "offline.js"), readFileSync(join(import.meta.dir, "panel/offline.js")));
