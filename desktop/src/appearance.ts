import { useEffect, useState } from "preact/hooks";
import type { ThemeState } from "../../ui/kit/theme/state";
import { appearanceSet, type Rgb } from "./host";

function pageColour(): Rgb {
  const canvas = document.createElement("canvas");
  canvas.width = canvas.height = 1;
  const paint = canvas.getContext("2d");
  if (!paint) return [0, 0, 0];
  paint.fillStyle = getComputedStyle(document.body).backgroundColor;
  paint.fillRect(0, 0, 1, 1);
  const [red = 0, green = 0, blue = 0] = paint.getImageData(0, 0, 1, 1).data;
  return [red, green, blue];
}

function shown(themes: ThemeState) {
  return {
    dark: themes.resolved.appearance === "dark",
    theme: themes.current.theme,
    followsSystem: themes.choices.appearance === "system" && themes.current.theme.appearance === "both",
  };
}

export function useReportAppearance(themes: ThemeState, colour: () => Rgb = pageColour) {
  const [{ dark, theme, followsSystem }, setShown] = useState(() => shown(themes));
  useEffect(() => {
    const sync = () =>
      setShown((prev) => {
        const next = shown(themes);
        return prev.dark === next.dark &&
          prev.theme === next.theme &&
          prev.followsSystem === next.followsSystem
          ? prev
          : next;
      });
    sync();
    return themes.subscribe(sync);
  }, [themes]);
  useEffect(() => {
    appearanceSet(dark, followsSystem, colour()).catch(() => {});
  }, [dark, theme, followsSystem, colour]);
}
