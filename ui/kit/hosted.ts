import { createContext } from "preact";
import { useContext } from "preact/hooks";

export interface Hosted {
  query: string;
}

export const HostedContext = createContext<Hosted>({ query: "" });

export const useHosted = (): Hosted => useContext(HostedContext);
