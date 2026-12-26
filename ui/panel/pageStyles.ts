const STYLES_WAIT_MS = 8_000;

export function pageStyles(doc: Document): Promise<void> {
  const link = doc.querySelector<HTMLLinkElement>("link[data-later]");
  if (!link?.dataset.later) return Promise.resolve();
  return new Promise((resolve) => {
    const ready = () => {
      clearTimeout(late);
      resolve();
    };
    const late = setTimeout(ready, STYLES_WAIT_MS);
    link.addEventListener("load", ready, { once: true });
    link.addEventListener("error", ready, { once: true });
    link.href = link.dataset.later ?? "";
  });
}
