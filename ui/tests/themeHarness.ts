import type { Feature, Host, Method, Reply } from "../kit/host";
import { ThemeState } from "../kit/theme/state";
import defaultTheme from "../themes/default.json";
import terminal from "../themes/terminal.json";

export class FakeCore {
  current = "";
  files = new Map<string, unknown>();
  packages: { id: string; title?: string }[] = [];
  fromPackage = new Map<string, string>();
  appearance = {
    theme: "",
    mode: "",
    plans: "",
    density: "",
    layout: {} as Record<string, string>,
    saved: false,
  };
  patches: unknown[] = [];
  calls: string[] = [];
  instead: (method: Method, path: string) => Reply<unknown> | undefined = () => undefined;

  call(method: Method, path: string, body?: unknown): Reply<unknown> {
    this.calls.push(`${method} ${path}`);
    const forced = this.instead(method, path);
    if (forced) return forced;
    if (method === "GET" && path === "/themes") {
      const themes = [...this.files].map(([id, file]) => {
        const from = this.fromPackage.get(id);
        return {
          id,
          name: String((file as { name?: unknown }).name ?? ""),
          bytes: JSON.stringify(file).length,
          ...(from ? { source: "package", package: from } : { source: "stored" }),
        };
      });
      return { status: 200, body: { current: this.current, themes } };
    }
    if (method === "GET" && path === "/packages") {
      return { status: 200, body: { packages: this.packages } };
    }
    if (method === "GET" && path === "/appearance") return { status: 200, body: this.appearance };
    if (method === "PATCH" && path === "/appearance") {
      const patch = body as {
        mode?: string;
        plans?: string;
        density?: string;
        layout?: Record<string, string | null>;
      };
      this.patches.push(patch);
      const { layout, ...rest } = patch;
      Object.assign(this.appearance, rest, { saved: true });
      for (const [option, value] of Object.entries(layout ?? {})) {
        if (value) this.appearance.layout[option] = value;
        else delete this.appearance.layout[option];
      }
      return { status: 200, body: this.appearance };
    }
    if (method === "PUT" && path === "/theme") {
      this.current = (body as { id: string }).id;
      return { status: 200, body: { id: this.current } };
    }
    const id = path.replace(/^\/themes\//, "");
    if (method === "GET") {
      return this.files.has(id) ? { status: 200, body: this.files.get(id) } : { status: 404 };
    }
    if (method === "PUT") {
      this.files.set(id, body);
      return { status: 200, body: { id, name: "", bytes: JSON.stringify(body).length } };
    }
    if (method === "DELETE") {
      this.files.delete(id);
      if (this.current === id) this.current = "";
      return { status: 204 };
    }
    return { status: 404 };
  }

  count(call: string) {
    return this.calls.filter((c) => c === call).length;
  }
}

export function setup(prefs: Record<string, string> = {}, features: Feature[] = []) {
  const signedOut = { times: 0 };
  const core = new FakeCore();
  const kept = new Map(Object.entries(prefs));
  const host: Host = {
    call: async <T>(method: Method, path: string, body?: unknown) =>
      core.call(method, path, body) as Reply<T>,
    signedIn: () => true,
    signIn: async () => undefined,
    signOut: () => {
      signedOut.times++;
    },
    prefs: {
      get: (name) => kept.get(name) ?? null,
      set: (name, value) => {
        if (value === null) kept.delete(name);
        else kept.set(name, value);
      },
    },
    features: new Set(features),
  };
  const doc = Object.assign(new EventTarget(), {
    visibilityState: "visible",
    documentElement: { dataset: {}, classList: { toggle() {} }, style: {} },
    adoptedStyleSheets: [],
  });
  const win = Object.assign(new EventTarget(), {
    matchMedia: () => ({ matches: false, addEventListener() {} }),
  });
  const state = (sharedDoc = doc) =>
    new ThemeState(
      host,
      sharedDoc as unknown as Document,
      [defaultTheme, terminal],
      win as unknown as Window,
    );
  return { core, kept, doc, win, host, signedOut, state };
}

export function stubStyleSheets(): () => void {
  const g = globalThis as { CSSStyleSheet?: unknown };
  const had = g.CSSStyleSheet;
  g.CSSStyleSheet = class {
    text = "";
    replaceSync(text: string) {
      this.text = text;
    }
  };
  return () => {
    g.CSSStyleSheet = had;
  };
}
