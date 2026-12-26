import type { CoreEvent } from "./events";

export type Method = "GET" | "POST" | "PATCH" | "DELETE" | "PUT";

export interface ReplyError {
  code: string;
  message: string;
  login?: string;
}

export interface Reply<T> {
  status: number;
  body?: T;
  error?: ReplyError;
  details?: unknown;
  etag?: string;
}

export interface CallOptions {
  ifMatch?: string;
  signal?: AbortSignal;
}

export interface StreamEnd {
  status: number;
  error?: { code: string; message: string };
}

export type Feature =
  "signOut" | "rotateManagementKey" | "confirmsKeyReplacement" | "httpOnly" | "followsCoreAddress";

export interface Host {
  call<T>(method: Method, path: string, body?: unknown, options?: CallOptions): Promise<Reply<T>>;
  signedIn(): boolean;
  onSessionEnded?(ended: () => void): () => void;
  managementRefusal?(): Promise<string | undefined>;
  signIn(key: string, remember: boolean): Promise<string | undefined>;
  signOut(): void;
  prefs: {
    get(name: string): string | null;
    set(name: string, value: string | null): void;
  };
  features: ReadonlySet<Feature>;
  address?: string;
  catchUpAfterMs?: number;
  restartCore?(): Promise<void>;
  saveFile?(name: string, text: string): Promise<string>;
  upload?<T>(path: string, data: Blob): Promise<Reply<T>>;
  stream?(path: string, body: unknown, on: (line: unknown) => void, signal: AbortSignal): Promise<StreamEnd>;
  events?(
    types: readonly string[],
    on: (event: CoreEvent) => void,
    ended: (why?: string) => void,
  ): () => void;
}

export function answerWithin<T>(reply: Promise<Reply<T>>, ms: number, late: string): Promise<Reply<T>> {
  return new Promise((resolve, reject) => {
    const timer = setTimeout(() => resolve({ status: 0, error: { code: "timeout", message: late } }), ms);
    reply.then(
      (r) => {
        clearTimeout(timer);
        resolve(r);
      },
      (e: unknown) => {
        clearTimeout(timer);
        reject(e);
      },
    );
  });
}

export type Tagged<T> = T & { etag?: string };

export async function withEtag<T extends object>(reply: Promise<Reply<T>>): Promise<Reply<Tagged<T>>> {
  const r = await reply;
  return r.body && r.etag !== undefined ? { ...r, body: { ...r.body, etag: r.etag } } : r;
}

let currentHost: Host | undefined;

export function markCurrentHost(host: Host): () => void {
  currentHost = host;
  return () => {
    if (currentHost === host) currentHost = undefined;
  };
}

export const isCurrentHost = (host: Host) => currentHost === host;
