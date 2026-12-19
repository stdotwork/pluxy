import { listen } from "@tauri-apps/api/event";
import { useEffect } from "preact/hooks";
import { strings } from "../../ui/kit/strings";
import { LAUNCHER } from "./addonItems";

const t = strings("startCli", {
  noLauncher: "The Launcher add-on is not installed on this computer. Install it in Add-ons.",
});

export function launcherProblem(error: string): string {
  return error.includes(`${LAUNCHER} is not installed on this device`) ? t("noLauncher") : error;
}

export function keptTerminal(chosen: string, terminals: readonly { id: string }[] | undefined): string {
  if (!terminals || terminals.some((t) => t.id === chosen)) return chosen;
  return "automatic";
}

export function useDeviceChanged(reload: () => void) {
  useEffect(() => {
    const off = listen("pluxy-device", reload);
    return () => {
      off.then(
        (f) => f(),
        () => {},
      );
    };
  }, [reload]);
}
