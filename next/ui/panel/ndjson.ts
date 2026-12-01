export const MAX_NDJSON_LINE = 1 << 20;

export interface NdjsonParser {
  push(chunk: string): boolean;
  end(): void;
}

export function utf8Length(text: string): number {
  let n = 0;
  for (let i = 0; i < text.length; i++) {
    const c = text.charCodeAt(i);
    if (c < 0x80) n += 1;
    else if (c < 0x800) n += 2;
    else if (c >= 0xd800 && c <= 0xdbff && i + 1 < text.length) {
      n += 4;
      i++;
    } else n += 3;
  }
  return n;
}

export function ndjsonParser(onLine: (value: unknown) => void, maxLine = MAX_NDJSON_LINE): NdjsonParser {
  let buffer = "";

  const line = (text: string) => {
    if (text.trim() === "") return;
    let value: unknown;
    try {
      value = JSON.parse(text);
    } catch {
      return;
    }
    onLine(value);
  };

  return {
    push(chunk) {
      buffer += chunk;
      let start = 0;
      for (let at = buffer.indexOf("\n"); at >= 0; at = buffer.indexOf("\n", start)) {
        const text = buffer.slice(start, at);
        start = at + 1;
        if (utf8Length(text) > maxLine) {
          buffer = "";
          return false;
        }
        line(text);
      }
      buffer = buffer.slice(start);
      return utf8Length(buffer) <= maxLine;
    },
    end() {
      const rest = buffer;
      buffer = "";
      line(rest);
    },
  };
}
