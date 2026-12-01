export const MAX_NDJSON_LINE = 2 << 20;

export interface NdjsonParser {
  push(chunk: string): boolean;
  end(): void;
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
        line(buffer.slice(start, at));
        start = at + 1;
      }
      buffer = buffer.slice(start);
      return buffer.length <= maxLine;
    },
    end() {
      const rest = buffer;
      buffer = "";
      line(rest);
    },
  };
}
