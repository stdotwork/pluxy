import { useState } from "preact/hooks";
import { type Account, problem } from "../api";
import { accountIdentities, usePrivacy } from "../privacy";
import { strings } from "../strings";
import { Button, Notice, useKit } from "../ui";
import { nameProblem } from "./accounts.helpers";
import { ConfigDialog } from "./configDialog";

const t = strings("account.rename", {
  title: "Rename {name}",
  name: "Name",
  save: "Save",
  cancel: "Cancel",
});

export function RenameDialog(props: {
  account: Account;
  name: string;
  close: () => void;
  saved: (label: string) => void;
}) {
  const { api, unauthorized } = useKit();
  const p = usePrivacy();
  const [value, setValue] = useState(props.account.label ?? "");
  const [error, setError] = useState<string>();
  const [busy, setBusy] = useState(false);
  const save = async () => {
    const why = nameProblem(value);
    if (why) return setError(why);
    setBusy(true);
    setError(undefined);
    const r = await api.setAccount(props.account.id, { label: value.trim() });
    setBusy(false);
    if (r.status === 401) return unauthorized();
    const failed = problem(r);
    if (failed !== undefined) return setError(p.text(failed, accountIdentities(props.account)));
    props.close();
    props.saved(value.trim());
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
            value={value}
            aria-invalid={error ? "true" : undefined}
            onInput={(e) => {
              setValue(e.currentTarget.value);
              setError(undefined);
            }}
          />
        </label>
        {error && <Notice tone="danger">{error}</Notice>}
        <div class="actions">
          <Button type="submit" variant="primary" disabled={busy}>
            {t("save")}
          </Button>
          <Button onClick={props.close}>{t("cancel")}</Button>
        </div>
      </form>
    </ConfigDialog>
  );
}
