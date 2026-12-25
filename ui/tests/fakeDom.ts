import { type ComponentChildren, render } from "preact";
import { act } from "preact/test-utils";

export class FakeNode {
  nodeType = 1;
  nodeName: string;
  localName: string;
  namespaceURI: string;
  ownerDocument: FakeDocument;
  parentNode: FakeNode | null = null;
  childNodes: FakeNode[] = [];
  attributes: { name: string; value: string }[] = [];
  style: Record<string, string> & { setProperty(name: string, value: string): void } = Object.assign(
    Object.create({
      setProperty(this: Record<string, string>, name: string, value: string) {
        this[name] = value;
      },
    }),
    {},
  );
  checked = false;
  disabled = false;
  value = "";
  private listeners = new Map<string, ((event: Event) => void)[]>();
  private ownText = "";

  constructor(document: FakeDocument, tag: string, namespaceURI = "http://www.w3.org/1999/xhtml") {
    this.ownerDocument = document;
    this.nodeName = tag.toUpperCase();
    this.localName = tag;
    this.namespaceURI = namespaceURI;
  }

  get firstChild(): FakeNode | null {
    return this.childNodes[0] ?? null;
  }

  get nextSibling(): FakeNode | null {
    if (!this.parentNode) return null;
    const at = this.parentNode.childNodes.indexOf(this);
    return this.parentNode.childNodes[at + 1] ?? null;
  }

  get textContent(): string {
    return this.ownText + this.childNodes.map((child) => child.textContent).join("");
  }

  set textContent(value: string) {
    this.ownText = value;
    this.childNodes = [];
  }

  set innerHTML(value: string) {
    this.textContent = value;
  }

  appendChild(node: FakeNode) {
    return this.insertBefore(node, null);
  }

  insertBefore(node: FakeNode, before: FakeNode | null) {
    if (node.parentNode) node.parentNode.removeChild(node);
    const at = before ? this.childNodes.indexOf(before) : -1;
    if (at === -1) this.childNodes.push(node);
    else this.childNodes.splice(at, 0, node);
    node.parentNode = this;
    return node;
  }

  removeChild(node: FakeNode) {
    const at = this.childNodes.indexOf(node);
    if (at === -1) throw new Error("node is not a child");
    this.childNodes.splice(at, 1);
    node.parentNode = null;
    return node;
  }

  remove() {
    this.parentNode?.removeChild(this);
  }

  setAttribute(name: string, value: string) {
    const found = this.attributes.find((attribute) => attribute.name === name);
    if (found) found.value = String(value);
    else this.attributes.push({ name, value: String(value) });
  }

  removeAttribute(name: string) {
    this.attributes = this.attributes.filter((attribute) => attribute.name !== name);
  }

  addEventListener(name: string, listener: (event: Event) => void) {
    const listeners = this.listeners.get(name) ?? [];
    listeners.push(listener);
    this.listeners.set(name, listeners);
  }

  removeEventListener(name: string, listener: (event: Event) => void) {
    this.listeners.set(
      name,
      (this.listeners.get(name) ?? []).filter((current) => current !== listener),
    );
  }

  contains(node: FakeNode | null): boolean {
    for (let at = node; at; at = at.parentNode) if (at === this) return true;
    return false;
  }

  get isConnected(): boolean {
    return this.ownerDocument.body.contains(this);
  }

  getClientRects() {
    return [];
  }

  querySelector() {
    return null;
  }

  querySelectorAll() {
    return [];
  }

  matches() {
    return false;
  }

  closest() {
    return null;
  }

  showModal() {}
  close() {}

  getBoundingClientRect() {
    return { top: 0, left: 0, right: 0, bottom: 0, width: 0, height: 0, x: 0, y: 0 };
  }

  focus() {
    this.ownerDocument.activeElement = this;
  }

  select() {
    this.focus();
  }

  dispatchEvent(event: Event) {
    Object.defineProperty(event, "target", { configurable: true, value: this });
    Object.defineProperty(event, "currentTarget", { configurable: true, value: this });
    for (const listener of this.listeners.get(event.type) ?? []) listener.call(this, event);
    return true;
  }
}

export class FakeText extends FakeNode {
  private data: string;

  constructor(document: FakeDocument, data: string) {
    super(document, "#text", "http://www.w3.org/1999/xhtml");
    this.nodeType = 3;
    this.nodeName = "#text";
    this.data = String(data);
  }

  override get textContent() {
    return this.data;
  }

  override set textContent(value: string) {
    this.data = value;
  }
}

export class FakeDocument {
  nodeType = 9;
  visibilityState: DocumentVisibilityState = "visible";
  title = "";
  documentElement = { dataset: {} as Record<string, string> };
  body = new FakeNode(this, "body");
  activeElement: FakeNode = this.body;
  private listeners = new Map<string, Set<(event: Event) => void>>();

  get hidden() {
    return this.visibilityState !== "visible";
  }

  createElement(tag: string) {
    return new FakeNode(this, tag);
  }

  createElementNS(namespaceURI: string, tag: string) {
    return new FakeNode(this, tag, namespaceURI);
  }

  createTextNode(data: string) {
    return new FakeText(this, data);
  }

  addEventListener(name: string, listener: (event: Event) => void) {
    const set = this.listeners.get(name) ?? new Set();
    set.add(listener);
    this.listeners.set(name, set);
  }

  removeEventListener(name: string, listener: (event: Event) => void) {
    this.listeners.get(name)?.delete(listener);
  }

  count(name: string) {
    return this.listeners.get(name)?.size ?? 0;
  }

  dispatch(name: string, event: Event = new Event(name)) {
    for (const listener of [...(this.listeners.get(name) ?? [])]) listener(event);
  }
}

export class FakeWindow {
  innerWidth = 1280;
  innerHeight = 800;
  setTimeout = (run: () => void, ms?: number) => globalThis.setTimeout(run, ms);
  clearTimeout = (id?: ReturnType<typeof globalThis.setTimeout>) => globalThis.clearTimeout(id);
  private listeners = new Map<string, Set<() => void>>();

  addEventListener(name: string, listener: () => void) {
    const set = this.listeners.get(name) ?? new Set();
    set.add(listener);
    this.listeners.set(name, set);
  }

  removeEventListener(name: string, listener: () => void) {
    this.listeners.get(name)?.delete(listener);
  }

  count(name: string) {
    return this.listeners.get(name)?.size ?? 0;
  }

  dispatch(name: string) {
    for (const listener of [...(this.listeners.get(name) ?? [])]) listener();
  }
}

export class FakeHistory {
  private entries: unknown[] = [null];
  private at = 0;

  get state() {
    return this.entries[this.at];
  }

  get length() {
    return this.entries.length;
  }

  pushState(state: unknown) {
    this.entries = [...this.entries.slice(0, this.at + 1), state];
    this.at++;
  }

  replaceState(state: unknown) {
    this.entries[this.at] = state;
  }

  go(by: number) {
    const next = this.at + by;
    if (next < 0 || next >= this.entries.length) return;
    this.at = next;
    fakeWindow().dispatch("popstate");
  }
}

const originalDocument = Object.getOwnPropertyDescriptor(globalThis, "document");
const originalHTMLElement = Object.getOwnPropertyDescriptor(globalThis, "HTMLElement");

const mounted: FakeNode[] = [];
const originalWindow = Object.getOwnPropertyDescriptor(globalThis, "window");
const originalHistory = Object.getOwnPropertyDescriptor(globalThis, "history");
let installedHistory = false;
const originalNavigator = Object.getOwnPropertyDescriptor(globalThis, "navigator");

export function restoreDom() {
  for (const root of mounted.splice(0))
    act(() => {
      render(null, root as unknown as Element);
    });
  if (installedHistory && !originalHistory) Reflect.deleteProperty(globalThis, "history");
  installedHistory = false;
  if (originalHTMLElement) Object.defineProperty(globalThis, "HTMLElement", originalHTMLElement);
  else Reflect.deleteProperty(globalThis, "HTMLElement");
  if (originalWindow) Object.defineProperty(globalThis, "window", originalWindow);
  else Reflect.deleteProperty(globalThis, "window");
  if (originalNavigator) Object.defineProperty(globalThis, "navigator", originalNavigator);
  else Reflect.deleteProperty(globalThis, "navigator");
  if (originalDocument) Object.defineProperty(globalThis, "document", originalDocument);
  else Reflect.deleteProperty(globalThis, "document");
}

export function installDocument() {
  const document = new FakeDocument();
  Object.defineProperty(globalThis, "document", { configurable: true, value: document });
  Object.defineProperty(globalThis, "window", { configurable: true, value: new FakeWindow() });
  if (!Object.getOwnPropertyDescriptor(globalThis, "history")) {
    installedHistory = true;
    Object.defineProperty(globalThis, "history", { configurable: true, value: new FakeHistory() });
  }
  if (!originalHTMLElement)
    Object.defineProperty(globalThis, "HTMLElement", { configurable: true, value: FakeNode });
  return document;
}

export const fakeHistory = () => (globalThis as unknown as { history: FakeHistory }).history;

export const fakeWindow = () => (globalThis as unknown as { window: FakeWindow }).window;

export async function settle() {
  await act(async () => {
    for (let i = 0; i < 20; i++) await Promise.resolve();
  });
}

export async function untilTheNextAct() {
  for (let i = 0; i < 10; i++) await Promise.resolve();
}

export function all(root: FakeNode, tag: string): FakeNode[] {
  return [...(root.localName === tag ? [root] : []), ...root.childNodes.flatMap((child) => all(child, tag))];
}

export function button(root: FakeNode, label: string) {
  const found = all(root, "button").find((node) => node.textContent === label);
  if (!found) throw new Error(`no button labelled ${label}`);
  return found;
}

export const infoButtons = (root: FakeNode) =>
  all(root, "button").filter((node) =>
    node.attributes.some((a) => a.name === "data-part" && a.value === "info"),
  );

export async function openInfo(root: FakeNode, label?: string) {
  const found = infoButtons(root).filter(
    (node) =>
      label === undefined || node.attributes.some((a) => a.name === "aria-label" && a.value === label),
  );
  if (found.length === 0) throw new Error(label ? `no info button labelled ${label}` : "no info button");
  for (const node of found)
    await act(async () => {
      node.dispatchEvent(new Event("click"));
    });
  await settle();
  return found;
}

export async function mountIn(tree: ComponentChildren) {
  const document = installDocument();
  const root = document.createElement("main");
  document.body.appendChild(root);
  mounted.push(root);
  await act(async () => {
    render(tree, root as unknown as Element);
  });
  await settle();
  return {
    document,
    root,
    text: () => root.textContent,
    unmount: async () => {
      await act(async () => render(null, root as unknown as Element));
      const at = mounted.indexOf(root);
      if (at >= 0) mounted.splice(at, 1);
    },
  };
}
