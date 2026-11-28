function hostname(h: string): string {
  return h
    .toLowerCase()
    .replace(/^\[|\]$/g, "")
    .replace(/\.$/, "");
}

function isAddress(h: string): boolean {
  return h.includes(":") || /^\d+(\.\d+){3}$/.test(h);
}

export function related(a: string, b: string): boolean {
  const x = hostname(a);
  const y = hostname(b);
  if (x === y) return true;
  if (isAddress(x) || isAddress(y)) return false;
  const tail = (h: string) => h.split(".").slice(-2).join(".");
  return tail(x) === tail(y);
}

export function pageProblem(
  pageUrl: string,
  pagesOrigin: string | undefined,
  panelHost?: string,
): string | undefined {
  if (!pagesOrigin) return "core has no address for extension pages";
  let page: URL;
  let origin: URL;
  try {
    page = new URL(pageUrl);
    origin = new URL(pagesOrigin);
  } catch {
    return "core gave an address that is not a URL";
  }
  if (origin.protocol !== "http:" && origin.protocol !== "https:")
    return "extension pages must be served over http or https";
  if (page.origin !== origin.origin) return "the page is not on the extension pages site";
  if (panelHost !== undefined && related(origin.hostname, panelHost))
    return `extension pages are on ${origin.host}, the panel's own site: set extension_pages.url to another host name`;
  return undefined;
}
