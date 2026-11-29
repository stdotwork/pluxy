export interface PageMessage {
  label: string;
  generation: string;
  type: "hello" | "call" | "closed";
  data?: unknown;
}

type Listener = (m: PageMessage) => void;

export const MAX_LABELS = 16;
export const MAX_WAITING = 16;

export class PageRouter {
  private listeners = new Map<string, Listener>();
  private waiting = new Map<string, PageMessage[]>();

  deliver(m: PageMessage) {
    const fn = this.listeners.get(m.label);
    if (fn) {
      fn(m);
      return;
    }
    const list = this.waiting.get(m.label);
    if (list) {
      if (list.length < MAX_WAITING) list.push(m);
    } else if (this.waiting.size < MAX_LABELS) {
      this.waiting.set(m.label, [m]);
    }
  }

  claim(label: string, fn: Listener): () => void {
    this.listeners.set(label, fn);
    const early = this.waiting.get(label) ?? [];
    this.waiting.delete(label);
    for (const m of early) fn(m);
    return () => this.drop(label);
  }

  drop(label: string) {
    this.listeners.delete(label);
    this.waiting.delete(label);
  }
}
