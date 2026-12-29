import type { Host } from "../host";

export const KEPT_VIEWS = 8;
let made = 0;
export const newView = (): string => `${performance.timeOrigin}-${++made}`;

export function viewCache<T>(empty: () => T) {
  const kept = new WeakMap<Host, Map<string, T>>();
  return (host: Host, view: string): T => {
    const views = kept.get(host) ?? new Map<string, T>();
    kept.set(host, views);
    const found = views.get(view) ?? empty();
    views.delete(view);
    views.set(view, found);
    for (const oldest of views.keys()) {
      if (views.size <= KEPT_VIEWS) break;
      views.delete(oldest);
    }
    return found;
  };
}
