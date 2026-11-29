import { strings } from "../../ui/kit/strings";

const t = strings("clientHelp", {
  needFolder: "Start stays off until you choose a folder.",
});

export const folderWait = (cwd: string): string | undefined => (cwd.trim() ? undefined : t("needFolder"));
