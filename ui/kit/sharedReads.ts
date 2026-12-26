import type { CallOptions, Host, Method, Reply } from "./host";

export function withSharedReads(host: Host): Host {
  const thisTurn = new Map<string, Promise<Reply<unknown>>>();
  const forget = () => thisTurn.clear();
  const { upload, stream } = host;
  return {
    ...host,
    call<T>(method: Method, path: string, body?: unknown, options?: CallOptions): Promise<Reply<T>> {
      if (method !== "GET") forget();
      if (method !== "GET" || body !== undefined || options !== undefined)
        return host.call<T>(method, path, body, options);
      const same = thisTurn.get(path);
      if (same) return same as Promise<Reply<T>>;
      const reply = host.call<T>(method, path);
      if (thisTurn.size === 0) queueMicrotask(forget);
      thisTurn.set(path, reply);
      return reply;
    },
    upload:
      upload &&
      ((path, data) => {
        forget();
        return upload(path, data);
      }),
    stream:
      stream &&
      ((path, body, on, signal) => {
        forget();
        return stream(path, body, on, signal);
      }),
    signOut() {
      forget();
      host.signOut();
    },
  };
}
