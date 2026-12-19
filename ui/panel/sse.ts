export interface SseFrame {
  event: string;
  data: string;
  id?: string;
}

export interface SseParser {
  push(chunk: string): void;
}

export function sseParser(onFrame: (frame: SseFrame) => void): SseParser {
  let buffer = "";
  let data: string[] = [];
  let event = "";
  let id: string | undefined;
  let afterCR = false;

  const line = (text: string) => {
    if (text === "") {
      if (data.length > 0) onFrame({ event: event === "" ? "message" : event, data: data.join("\n"), id });
      data = [];
      event = "";
      id = undefined;
      return;
    }
    if (text.startsWith(":")) return;
    const colon = text.indexOf(":");
    const field = colon < 0 ? text : text.slice(0, colon);
    let value = colon < 0 ? "" : text.slice(colon + 1);
    if (value.startsWith(" ")) value = value.slice(1);
    if (field === "data") data.push(value);
    else if (field === "event") event = value;
    else if (field === "id") id = value;
  };

  return {
    push(chunk) {
      buffer += chunk;
      let start = 0;
      for (let i = 0; i < buffer.length; i++) {
        const c = buffer[i];
        if (c !== "\n" && c !== "\r") {
          afterCR = false;
          continue;
        }
        if (c === "\n" && afterCR) {
          afterCR = false;
          start = i + 1;
          continue;
        }
        line(buffer.slice(start, i));
        start = i + 1;
        afterCR = c === "\r";
      }
      buffer = buffer.slice(start);
    },
  };
}
