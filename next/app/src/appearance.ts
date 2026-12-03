import { useEffect, useState } from "preact/hooks";
import type { ThemeState } from "../../ui/kit/theme/state";
import { appearanceSet } from "./host";

function shown(themes: ThemeState) {
  return {
    dark: themes.resolved.appearance === "dark",
    followsSystem: themes.choices.appearance === "system" && themes.current.theme.appearance === "both",
  };
}

export function useReportAppearance(themes: ThemeState) {
  const [{ dark, followsSystem }, setShown] = useState(() => shown(themes));
  useEffect(() => {
    const sync = () =>
      setShown((prev) => {
        const next = shown(themes);
        return prev.dark === next.dark && prev.followsSystem === next.followsSystem ? prev : next;
      });
    sync();
    return themes.subscribe(sync);
  }, [themes]);
  useEffect(() => {
    appearanceSet(dark, followsSystem).catch(() => {});
  }, [dark, followsSystem]);
}
