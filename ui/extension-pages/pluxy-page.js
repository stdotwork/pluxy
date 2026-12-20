const VERSION = 0;
const PAGE_DEFAULTS = `
@layer pluxy-page-defaults {
  :where(html) {
    background: var(--px-color-bg, Canvas);
    color: var(--px-color-text, CanvasText);
    scrollbar-width: thin;
    scrollbar-color: var(--px-color-scrollbar) transparent;
  }

  :where(body) {
    --page-space: calc(var(--px-space-unit, 4px) * var(--px-density, 1));
    box-sizing: border-box;
    margin: 0 auto;
    max-inline-size: var(--px-size-width-wide, 1200px);
    padding: clamp(1rem, 3vi, calc(var(--page-space) * 6));
    font-family: var(--px-font-body, system-ui, sans-serif);
    font-size: var(--px-font-size, 14px);
    line-height: var(--px-font-line-height, 1.43);
    font-feature-settings: var(--px-font-features, normal);
  }

  :where(h1, h2, h3, p, ul, ol, dl) {
    margin-block: 0 calc(var(--page-space) * 3);
  }

  :where(h1, h2, h3) {
    letter-spacing: -0.01em;
    font-weight: var(--px-font-weight-strong, 600);
    line-height: 1.25;
    overflow-wrap: anywhere;
  }

  :where(h1) {
    font-size: var(--px-font-size-display, 28px);
    letter-spacing: -0.02em;
  }

  :where(h2, h3) {
    font-size: var(--px-font-size-heading, 15px);
  }

  :where(a[href]) {
    color: var(--px-color-info-foreground, LinkText);
    text-underline-offset: 0.18em;
  }

  :where([role="status"]) {
    color: var(--px-color-text-muted, CanvasText);
    font-size: var(--px-font-size-small, 12px);
    overflow-wrap: anywhere;
  }

  :where(button + [role="status"]) {
    margin-block-start: calc(var(--page-space) * 2);
  }

  :where(code, kbd, pre, samp) {
    font-family: var(--px-font-mono, ui-monospace, monospace);
    font-size: var(--px-font-size-mono, 13px);
  }

  :where(code, kbd) {
    padding: 0.1em 0.35em;
    border-radius: var(--px-shape-radius-chip, 5px);
    background: var(--px-color-surface-raised, ButtonFace);
  }

  :where(pre) {
    padding: calc(var(--page-space) * 3);
    border: var(--px-shape-border, 1px) solid var(--px-color-border, ButtonBorder);
    border-radius: var(--px-shape-radius-card, 12px);
    background: var(--px-color-surface-raised, ButtonFace);
    overflow-x: auto;
  }

  :where(hr) {
    border: 0;
    border-block-start: var(--px-shape-border, 1px) solid var(--px-color-border, ButtonBorder);
  }

  :where(fieldset) {
    margin-inline: 0;
    padding: calc(var(--page-space) * 3);
    border: var(--px-shape-border, 1px) solid var(--px-color-card-border, ButtonBorder);
    border-radius: var(--px-shape-radius-card, 12px);
    background: var(--px-color-surface, Canvas);
    box-shadow: var(--px-shadow-card, none);
  }

  :where(time, output, table) {
    font-variant-numeric: tabular-nums;
  }

  :where(button, input, select, textarea) {
    box-sizing: border-box;
    max-inline-size: 100%;
    color: inherit;
    font: inherit;
  }

  :where(button, input[type="button"], input[type="submit"], input[type="reset"]) {
    min-height: var(--px-size-control-main, 32px);
    padding: calc(var(--page-space) * 1.25) calc(var(--page-space) * 3);
    border: var(--px-shape-border, 1px) solid var(--px-color-control-border, ButtonBorder);
    border-radius: var(--px-shape-radius, 8px);
    background: var(--px-color-secondary, ButtonFace);
    color: var(--px-color-secondary-foreground, ButtonText);
    box-shadow: var(--px-shadow-control-edge, none);
    font-weight: var(--px-font-weight-medium, 500);
    cursor: pointer;
  }

  :where(button, input[type="button"], input[type="submit"], input[type="reset"]) {
    transition: background-color 120ms ease, border-color 120ms ease;
  }

  :where(button, input[type="button"], input[type="submit"], input[type="reset"]):where(:hover:not(:disabled)) {
    background: var(--px-color-surface-raised, ButtonFace);
  }

  @media (prefers-reduced-motion: reduce) {
    :where(button, input[type="button"], input[type="submit"], input[type="reset"]) {
      transition: none;
    }
  }

  :where(button, input, select, textarea):where(:disabled) {
    opacity: 0.5;
    cursor: not-allowed;
  }

  :where(input:not([type]), input[type="text"], input[type="search"], input[type="number"],
         input[type="email"], input[type="password"], input[type="url"], select, textarea) {
    min-height: var(--px-size-control-main, 32px);
    padding: var(--page-space) calc(var(--page-space) * 2);
    border: var(--px-shape-border, 1px) solid var(--px-color-input-border, ButtonBorder);
    border-radius: var(--px-shape-radius, 8px);
    background: var(--px-color-input-fill, Field);
  }

  :where(input[type="checkbox"], input[type="radio"], input[type="range"]) {
    accent-color: var(--px-color-accent);
  }

  :where(:focus-visible) {
    outline: 2px solid var(--px-color-focus, Highlight);
    outline-offset: 2px;
  }

  :where(table) {
    border-collapse: collapse;
  }

  :where(th, td) {
    padding: calc(var(--page-space) * 2) calc(var(--page-space) * 3);
    border-block-end: var(--px-shape-border, 1px) solid var(--px-color-border, ButtonBorder);
    text-align: start;
  }
}
`;
let defaults;

function applyPageDefaults() {
  if (defaults || !("adoptedStyleSheets" in document)) return;
  defaults = new CSSStyleSheet();
  defaults.replaceSync(PAGE_DEFAULTS);
  document.adoptedStyleSheets = [defaults, ...document.adoptedStyleSheets];
}

/**
 * Says hello to the panel and resolves once it answers with the channel. Rejects when the page
 * is not inside the panel, the panel refuses, or no answer comes within timeoutMs.
 * @param {{ timeoutMs?: number, applyTheme?: boolean }} [options]
 * @returns {Promise<PluxyPage>}
 */
export function connect(options = {}) {
  const timeoutMs = options.timeoutMs ?? 10000;
  const apply = options.applyTheme ?? true;
  return new Promise((resolve, reject) => {
    if (window.parent === window) {
      reject(new Error("this page is not inside the pluxy panel"));
      return;
    }
    const done = () => {
      clearTimeout(timer);
      window.removeEventListener("message", onMessage);
    };
    const timer = setTimeout(() => {
      done();
      reject(new Error("the pluxy panel did not answer"));
    }, timeoutMs);
    function onMessage(e) {
      if (e.source !== window.parent) return;
      const m = e.data;
      if (!m || typeof m !== "object" || m.pluxy !== "host") return;
      if (m.type === "refused") {
        done();
        reject(new Error(`the pluxy panel refused the page: ${m.reason}`));
        return;
      }
      if (m.type !== "welcome" || m.v !== VERSION || e.ports.length !== 1) return;
      done();
      resolve(new PluxyPage(e.ports[0], m, apply));
    }
    window.addEventListener("message", onMessage);
    window.parent.postMessage({ pluxy: "page", v: VERSION, type: "hello", versions: [VERSION] }, "*");
  });
}

/** Sets a theme snapshot's tokens, layout and privacy mode on root, as the panel does on its own. */
export function applyTheme(theme, root = document.documentElement) {
  if (!theme || typeof theme !== "object") return;
  for (const [name, value] of Object.entries(theme.tokens ?? {})) {
    root.style.setProperty(`--px-${name.replaceAll(".", "-")}`, String(value));
  }
  if (theme.appearance === "light" || theme.appearance === "dark") {
    root.dataset.appearance = theme.appearance;
    root.style.colorScheme = theme.appearance;
  }
  for (const [option, value] of Object.entries(theme.layout ?? {})) root.dataset[option] = String(value);
  if (typeof theme.privacy === "boolean") root.dataset.privacy = theme.privacy ? "on" : "off";
}

export class PluxyPage {
  constructor(port, welcome, apply) {
    this.extension = welcome.extension;
    this.page = welcome.page;
    this.theme = welcome.theme;
    this._port = port;
    this._next = 0;
    this._pending = new Map();
    this._listeners = new Map();
    if (apply) {
      applyTheme(this.theme);
      applyPageDefaults();
      this.on("theme", (t) => applyTheme(t));
    }
    port.onmessage = (e) => this._receive(e.data);
  }

  /**
   * Calls a method of the panel. Resolves with its result; rejects with an Error whose code is
   * the panel's error code.
   */
  call(method, params = null) {
    const id = String(++this._next);
    return new Promise((resolve, reject) => {
      this._pending.set(id, { resolve, reject });
      this._port.postMessage({ v: VERSION, id, method, params });
    });
  }

  /** Listens for an event from the panel ("theme"). Returns a function that stops listening. */
  on(event, fn) {
    if (!this._listeners.has(event)) this._listeners.set(event, new Set());
    this._listeners.get(event).add(fn);
    return () => this._listeners.get(event)?.delete(fn);
  }

  _receive(m) {
    if (!m || typeof m !== "object" || m.v !== VERSION) return;
    if (typeof m.event === "string") {
      if (m.event === "theme") this.theme = m.data;
      for (const fn of this._listeners.get(m.event) ?? []) fn(m.data);
      return;
    }
    const call = this._pending.get(m.id);
    if (!call) return;
    this._pending.delete(m.id);
    if (m.error) {
      const err = new Error(m.error.message);
      err.code = m.error.code;
      call.reject(err);
    } else call.resolve(m.result);
  }
}
