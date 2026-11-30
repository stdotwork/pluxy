import type { CoreEvent } from "./events";

export type Method = "GET" | "POST" | "PATCH" | "DELETE" | "PUT";

export interface Reply<T> {
  status: number;
  body?: T;
  error?: { code: string; message: string };
}

export type Feature = "signOut" | "rotateManagementKey" | "confirmsKeyReplacement";

export interface Host {
  call<T>(method: Method, path: string, body?: unknown): Promise<Reply<T>>;
  signedIn(): boolean;
  signIn(key: string, remember: boolean): Promise<string | undefined>;
  signOut(): void;
  prefs: {
    get(name: string): string | null;
    set(name: string, value: string | null): void;
  };
  features: ReadonlySet<Feature>;
  address?: string;
  saveFile?(name: string, text: string): Promise<string>;
  events?(
    types: readonly string[],
    on: (event: CoreEvent) => void,
    ended: (why?: string) => void,
  ): () => void;
}
