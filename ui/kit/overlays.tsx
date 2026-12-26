import type { ComponentProps } from "preact";
import { useMemo } from "preact/hooks";
import { CommandMenu } from "./command";
import { pageCommands, shortcutRows } from "./commands";
import type { Nav } from "./nav";
import { SettingsModal } from "./settingsModal";
import { ShortcutsDialog } from "./shortcuts";

export { CommandRun } from "./commandRun";

const useCommands = (nav: Nav) => useMemo(() => pageCommands(nav), [nav]);

export function Search(props: Omit<ComponentProps<typeof CommandMenu>, "commands">) {
  return <CommandMenu {...props} commands={useCommands(props.nav)} />;
}

export function Settings(props: Omit<ComponentProps<typeof SettingsModal>, "commands">) {
  const commands = useCommands(props.nav);
  const settings = useMemo(() => commands.filter((c) => c.kind === "setting"), [commands]);
  return <SettingsModal {...props} commands={settings} />;
}

export function Shortcuts(props: { nav: Nav; onClose: () => void }) {
  const commands = useCommands(props.nav);
  return <ShortcutsDialog rows={shortcutRows(commands)} onClose={props.onClose} />;
}
