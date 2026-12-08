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
}

export interface StreamEnd {
  status: number;
  error?: { code: string; message: string };
}

export type Feature =
  | "signOut"
  | "rotateManagementKey"
  | "confirmsKeyReplacement"
  | "httpOnly"
  | "followsCoreAddress";

export interface Host {
  call<T>(method: Method, path: string, body?: unknown): Promise<Reply<T>>;
  signedIn(): boolean;
  managementRefusal?(): Promise<string | undefined>;
  signIn(key: string, remember: boolean): Promise<string | undefined>;
  signOut(): void;
  prefs: {
    get(name: string): string | null;
    set(name: string, value: string | null): void;
  };
  features: ReadonlySet<Feature>;
  address?: string;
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

let currentHost: Host | undefined;

export function markCurrentHost(host: Host): () => void {
  currentHost = host;
  return () => {
    if (currentHost === host) currentHost = undefined;
  };
}

export const isCurrentHost = (host: Host) => currentHost === host;
