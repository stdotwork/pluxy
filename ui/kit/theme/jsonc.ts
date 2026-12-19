const STRING = String.raw`"(?:\\[\s\S]|[^"\\])*"?`;
const COMMENT = new RegExp(String.raw`(${STRING})|//[^\n\r]*|/\*[\s\S]*?\*/`, "g");
const TRAILING_COMMA = new RegExp(String.raw`(${STRING})|(?<![[{,:]\s*),(?=\s*[\]}])`, "g");

export function stripJsonc(text: string): string {
  return text
    .replace(/^\uFEFF/, "")
    .replace(COMMENT, (_match, string: string | undefined) => string ?? " ")
    .replace(TRAILING_COMMA, (_match, string: string | undefined) => string ?? "");
}
