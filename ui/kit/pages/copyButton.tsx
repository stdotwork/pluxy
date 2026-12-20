import { CopyButton as KitCopyButton } from "../base";

export function CopyButton(props: { value: string; label?: string; name?: string }) {
  return <KitCopyButton value={props.value} name={props.name} text={props.label} />;
}
