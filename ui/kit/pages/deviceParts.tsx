import type { ComponentChildren } from "preact";
import { useState } from "preact/hooks";
import type { Reply } from "../host";
import { useKit } from "../ui";

export function useRun(reload: () => void) {
  const { unauthorized } = useKit();
  const [error, setError] = useState<string>();
  const run = async <T,>(call: () => Promise<Reply<T>>): Promise<T | undefined> => {
    setError(undefined);
    const r = await call();
    if (r.status === 401) {
      unauthorized();
      return undefined;
    }
    const failed = r.status >= 300 || r.status === 0;
    if (failed) setError(r.error?.message ?? `HTTP ${r.status}`);
    reload();
    return failed ? undefined : r.body;
  };
  return { error, run, clearError: () => setError(undefined) };
}

type MetaPart = [key: string, value: ComponentChildren];

export function Meta(props: { parts: MetaPart[] }) {
  const shown = props.parts.filter(([, v]) => v !== undefined && v !== "" && v !== false && v !== null);
  return (
    <span class="devices-meta">
      {shown.map(([key, value]) => (
        <span key={key}>{value}</span>
      ))}
    </span>
  );
}
