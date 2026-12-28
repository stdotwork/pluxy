import { useCallback, useEffect, useState } from "preact/hooks";
import { splitHash } from "../nav";

export function useAddressQuery(address: string): [URLSearchParams, (query: string) => void] {
  const read = () => {
    const { path, query } = splitHash(location.hash);
    return path === address ? new URLSearchParams(query) : undefined;
  };
  const [query, setQuery] = useState(() => read() ?? new URLSearchParams());
  useEffect(() => {
    const onHash = () => setQuery((shown) => read() ?? shown);
    window.addEventListener("hashchange", onHash);
    return () => window.removeEventListener("hashchange", onHash);
  }, [address]);
  const write = useCallback(
    (next: string) => {
      history.replaceState(null, "", `#/${address}${next ? `?${next}` : ""}`);
      setQuery(new URLSearchParams(next));
    },
    [address],
  );
  return [query, write];
}
