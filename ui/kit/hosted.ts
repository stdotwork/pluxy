import { createContext } from "preact";
import { useContext } from "preact/hooks";

export interface Hosted {
  query: string;
  settingsHost?: string;
  corePage?: boolean;
}

export const HostedContext = createContext<Hosted>({ query: "" });

export const useHosted = (): Hosted => useContext(HostedContext);

export function useCoreLabel() {
  const { settingsHost } = useHosted();
  return (label: string) => (settingsHost ? `${label} · ${settingsHost}` : label);
}
