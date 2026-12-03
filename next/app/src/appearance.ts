import { useEffect, useState } from "preact/hooks";
import type { ThemeState } from "../../ui/kit/theme/state";
import { appearanceSet } from "./host";

export function useReportAppearance(themes: ThemeState) {
  const [dark, setDark] = useState(() => themes.resolved.appearance === "dark");
  useEffect(() => {
    const sync = () => setDark(themes.resolved.appearance === "dark");
    sync();
    return themes.subscribe(sync);
  }, [themes]);
  useEffect(() => {
    appearanceSet(dark).catch(() => {});
  }, [dark]);
}
