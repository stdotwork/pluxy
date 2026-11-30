export function Switch(props: {
  checked: boolean;
  onChange: (checked: boolean) => void;
  labelledBy?: string;
  describedBy?: string;
  label?: string;
  disabled?: boolean;
}) {
  return (
    <button
      type="button"
      role="switch"
      class="b-switch"
      data-part="switch"
      data-slot="switch"
      aria-checked={props.checked ? "true" : "false"}
      aria-labelledby={props.labelledBy}
      aria-describedby={props.describedBy}
      aria-label={props.label}
      disabled={props.disabled}
      onClick={() => props.onChange(!props.checked)}
    >
      <span class="b-switch-thumb" aria-hidden="true" />
    </button>
  );
}
