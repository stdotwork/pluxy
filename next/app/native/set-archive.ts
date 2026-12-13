import { existsSync, lstatSync, readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { gzipSync } from "node:zlib";

export function setArchive(folder: string, exe: string): Buffer {
  const blocks: Buffer[] = [];
  const splitUstar = (path: string): { name: string; prefix: string } => {
    if (Buffer.byteLength(path) <= 100) return { name: path, prefix: "" };
    const slash = path.lastIndexOf("/");
    if (slash > 0) {
      const prefix = path.slice(0, slash);
      const name = path.slice(slash + 1);
      if (Buffer.byteLength(prefix) <= 155 && Buffer.byteLength(name) <= 100) {
        return { name, prefix };
      }
    }
    throw new Error(`${path} is too long for a ustar name`);
  };
  const header = (path: string, kind: "0" | "5", size: number) => {
    const h = Buffer.alloc(512);
    const { name, prefix } = splitUstar(path);
    h.write(name, 0, "utf8");
    h.write(`${kind === "5" ? "0000755" : "0000644"}\0`, 100, "latin1");
    h.write("0000000\0", 108, "latin1");
    h.write("0000000\0", 116, "latin1");
    h.write(`${size.toString(8).padStart(11, "0")}\0`, 124, "latin1");
    h.write("00000000000\0", 136, "latin1");
    h.write("        ", 148, "latin1");
    h.write(kind, 156, "latin1");
    h.write("ustar\u000000", 257, "latin1");
    if (prefix) h.write(prefix, 345, "utf8");
    let sum = 0;
    for (const b of h) sum += b;
    h.write(`${sum.toString(8).padStart(6, "0")}\0 `, 148, "latin1");
    return h;
  };
  const add = (rel: string) => {
    const path = join(folder, ...rel.split("/"));
    if (lstatSync(path).isDirectory()) {
      blocks.push(header(`${rel}/`, "5", 0));
      for (const name of readdirSync(path).sort()) add(`${rel}/${name}`);
      return;
    }
    if (!lstatSync(path).isFile()) throw new Error(`${path} is neither a folder nor a regular file`);
    const data = readFileSync(path);
    blocks.push(header(rel, "0", data.length), data, Buffer.alloc((512 - (data.length % 512)) % 512));
  };
  const parts = ["bundled", "app-tools", "pluxy.exe", exe];
  if (existsSync(join(folder, "uninstall.exe"))) parts.push("uninstall.exe");
  for (const part of parts) add(part);
  blocks.push(Buffer.alloc(1024));
  return gzipSync(Buffer.concat(blocks));
}
