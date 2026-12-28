import { useState } from "preact/hooks";
import type { Account } from "../api";
import { usePrivacy } from "../privacy";
import { strings } from "../strings";
import { Button, Notice } from "../ui";
import { useAccountSave } from "./accountSave";
import { nameProblem } from "./accounts.helpers";
import { ConfigDialog } from "./configDialog";

const t = strings("account.rename", {
  title: "Rename {name}",
  name: "Name",
  save: "Save",
  changed: "This account changed elsewhere. The saved name is {name}. Your name was not saved.",
  confirm: "Save my name",
  retry: "Try again",
  cancel: "Cancel",
});

export function RenameDialog(props: {
  account: Account;
  name: string;
  close: () => void;
  saved: (label: string, before: Account, saved: Account) => void;
}) {
  const edit = useAccountSave();
  const [opened] = useState(props.account);
  const base = edit.conflict ?? opened;
  const p = usePrivacy();
  const [value, setValue] = useState(props.account.label ?? "");
  const [error, setError] = useState<string>();
  const save = () => {
    const why = nameProblem(value);
    if (why) return setError(why);
    const label = value.trim();
    void edit.save(base, { label }, (saved) => {
      props.close();
      props.saved(label, base, saved);
    });
  };
  return (
    <ConfigDialog title={t("title", { name: props.name })} close={props.close}>
      <form
        class="stack"
        onSubmit={(e) => {
          e.preventDefault();
          void save();
        }}
      >
        <label class="field" data-part="field">
          <span class="label">{t("name")}</span>
          <input
            data-slot="input"
            type="text"
            autocomplete="off"
            disabled={edit.busy}
            value={value}
            aria-invalid={error ? "true" : undefined}
            onInput={(e) => {
              setValue(e.currentTarget.value);
              setError(undefined);
            }}
          />
        </label>
        {edit.conflict && (
          <Notice tone="warn">{t("changed", { name: p.id(base.label || base.name || base.id) })}</Notice>
        )}
        {(error || edit.error) && <Notice tone="danger">{error || edit.error}</Notice>}
        <div class="actions">
          <Button type="submit" variant="primary" disabled={edit.busy}>
            {t(edit.retry ? "retry" : edit.conflict ? "confirm" : "save")}
          </Button>
          <Button onClick={props.close}>{t("cancel")}</Button>
        </div>
      </form>
    </ConfigDialog>
  );
}
