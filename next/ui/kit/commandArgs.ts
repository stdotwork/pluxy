export type SplitArgs = { args: string[] } | { unfinished: "'" | '"' | "\\" };

const ESCAPED_IN_DOUBLE = new Set(['"', "\\", "$", "`"]);

export function splitArgs(text: string): SplitArgs {
  const args: string[] = [];
  let word = "";
  let inWord = false;
  let quote: "'" | '"' | undefined;
  for (let i = 0; i < text.length; i++) {
    const c = text.charAt(i);
    if (quote === "'") {
      if (c === "'") quote = undefined;
      else word += c;
    } else if (quote === '"') {
      if (c === '"') {
        quote = undefined;
      } else if (c === "\\") {
        const next = text.charAt(i + 1);
        if (ESCAPED_IN_DOUBLE.has(next)) {
          word += next;
          i++;
        } else {
          word += c;
        }
      } else {
        word += c;
      }
    } else if (/\s/.test(c)) {
      if (inWord) args.push(word);
      word = "";
      inWord = false;
    } else if (c === "'" || c === '"') {
      quote = c;
      inWord = true;
    } else if (c === "\\") {
      if (i + 1 >= text.length) return { unfinished: "\\" };
      word += text.charAt(i + 1);
      inWord = true;
      i++;
    } else {
      word += c;
      inWord = true;
    }
  }
  if (quote) return { unfinished: quote };
  if (inWord) args.push(word);
  return { args };
}
