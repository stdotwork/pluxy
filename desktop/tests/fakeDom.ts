import { type ComponentChildren, render } from "preact";
import { act } from "preact/test-utils";

export class DomNode<Doc> {
  nodeType = 1;
  nodeName: string;
  localName: string;
  namespaceURI: string;
  ownerDocument: Doc;
  parentNode: this | null = null;
  childNodes: this[] = [];
  attributes: { name: string; value: string }[] = [];
  style: Record<string, string> = {};
  checked = false;
  disabled = false;
  value = "";
  private listeners = new Map<string, ((event: Event) => void)[]>();
  private ownText = "";
  // Preact edits text nodes through .data. Elements must not expose that property.
  declare private data: string;

  constructor(document: Doc, tag: string, namespaceURI = "http://www.w3.org/1999/xhtml") {
    this.ownerDocument = document;
    this.nodeName = tag.toUpperCase();
    this.localName = tag;
    this.namespaceURI = namespaceURI;
  }

  get firstChild(): this | null {
    return this.childNodes[0] ?? null;
  }

  get nextSibling(): this | null {
    if (!this.parentNode) return null;
    const at = this.parentNode.childNodes.indexOf(this);
    return this.parentNode.childNodes[at + 1] ?? null;
  }

  protected initText(data: string) {
    this.nodeType = 3;
    this.nodeName = "#text";
    this.data = String(data);
  }

  get textContent(): string {
    if (this.nodeType === 3) return this.data;
    return this.ownText + this.childNodes.map((child) => child.textContent).join("");
  }

  set textContent(value: string) {
    if (this.nodeType === 3) {
      this.data = value;
      return;
    }
    this.ownText = value;
    this.childNodes = [];
  }

  set innerHTML(value: string) {
    this.textContent = value;
  }

  appendChild(node: this) {
    return this.insertBefore(node, null);
  }

  insertBefore(node: this, before: this | null) {
    if (node.parentNode) node.parentNode.removeChild(node);
    const at = before ? this.childNodes.indexOf(before) : -1;
    if (at === -1) this.childNodes.push(node);
    else this.childNodes.splice(at, 0, node);
    node.parentNode = this;
    return node;
  }

  removeChild(node: this) {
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

  contains(node: this | null): boolean {
    for (let at = node; at; at = at.parentNode) if (at === this) return true;
    return false;
  }

  getBoundingClientRect() {
    return { top: 0, left: 0, right: 0, bottom: 0, width: 0, height: 0, x: 0, y: 0 };
  }

  dispatchEvent(event: Event) {
    Object.defineProperty(event, "target", { configurable: true, value: this });
    Object.defineProperty(event, "currentTarget", { configurable: true, value: this });
    for (const listener of this.listeners.get(event.type) ?? []) listener.call(this, event);
    return true;
  }
}

export class FakeNode extends DomNode<FakeDocument> {
  focus() {
    this.ownerDocument.activeElement = this;
  }
}

export class FakeText extends FakeNode {
  constructor(document: FakeDocument, data: string) {
    super(document, "#text");
    this.initText(data);
  }
}

class FakeEventTarget {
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

export class FakeDocument extends FakeEventTarget {
  nodeType = 9;
  visibilityState: DocumentVisibilityState = "visible";
  body = new FakeNode(this, "body");
  activeElement: FakeNode = this.body;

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
}

export class FakeWindow extends FakeEventTarget {}

const originalDocument = Object.getOwnPropertyDescriptor(globalThis, "document");
const originalWindow = Object.getOwnPropertyDescriptor(globalThis, "window");
const originalNavigator = Object.getOwnPropertyDescriptor(globalThis, "navigator");

export function restoreDom() {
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
  return document;
}

export const fakeWindow = () => (globalThis as unknown as { window: FakeWindow }).window;

export async function settle(rounds = 1) {
  for (let round = 0; round < rounds; round++) {
    await act(async () => {
      for (let i = 0; i < 20; i++) await Promise.resolve();
    });
  }
}

export function all<N extends DomNode<unknown>>(root: N, tag?: string): N[] {
  const match = tag === undefined || root.localName === tag;
  return [...(match ? [root] : []), ...root.childNodes.flatMap((child) => all(child, tag))];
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
    },
  };
}
