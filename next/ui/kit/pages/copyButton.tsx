import { strings } from "../strings";
import { Button, useCopy } from "../ui";

const t = strings("copyButton", { copy: "Copy", copied: "Copied", failed: "Not copied" });

export function CopyButton(props: { value: string; label?: string; name?: string }) {
  const { state, copy } = useCopy(props.value);
  return (
    <Button label={props.name} onClick={copy}>
      <span aria-live="polite">
        {state === "copied" ? t("copied") : state === "failed" ? t("failed") : (props.label ?? t("copy"))}
      </span>
    </Button>
  );
}
