import { strings } from "../strings";
import { CopyButton } from "./copyButton";

const t = strings("commandLine", { copy: "Copy the command" });

export function CommandLine(props: { command: string }) {
  return (
    <div class="devices-command-line">
      <code class="mono">{props.command}</code>
      <CopyButton value={props.command} name={t("copy")} />
    </div>
  );
}
