const string = String.raw`"(?:[^"\\]|\\.)*"`;
const value = String.raw`(?:${string}|\{one:${string},other:${string}\})`;
const entry = String.raw`(?:[\w$]+|"[\w.<>-]+"):${value}`;
const dictionary = new RegExp(String.raw`\bvar [\w$]+=[\w$]+\("[\w.-]+",(\{${entry}(?:,${entry})*\})\)`, "g");
const parser = new Bun.Transpiler({ loader: "js" });

export function groupText(code: string) {
  if (code.includes("__texts")) return code;
  const tables: string[] = [];
  const marked = code.replace(dictionary, (call: string, data: string) => {
    const i = tables.push(data) - 1;
    return `export var __texts${i};${call.replace(data, `__texts[${i}]`)}`;
  });
  if (tables.length < 2) return code;

  try {
    const names = new Set(parser.scan(marked).exports);
    if (!tables.every((_, i) => names.has(`__texts${i}`))) return code;
  } catch {
    return code;
  }
  return `const __texts=[${tables.join(",")}];${marked.replace(/export var __texts\d+;/g, "")}`;
}
