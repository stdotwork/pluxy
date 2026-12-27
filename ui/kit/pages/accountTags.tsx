import { useState } from "preact/hooks";
import type { Account } from "../api";
import { Button } from "../base";
import { strings } from "../strings";
import { Notice } from "../ui";
import { ConfigDialog } from "./configDialog";

const t = strings("accounts.tags", {
  title: { one: "Tag one account", other: "Tag {count} accounts" },
  about: "Tags help you find accounts on this computer. They don’t change routing or access.",
  name: "Tag name",
  example: "Work or Personal",
  tooLong: "Use at most 32 characters.",
  add: "Add tag",
  remove: "Remove tag",
  cancel: "Cancel",
});

export type TagChange = { add_tag: string } | { remove_tag: string };

export function TagDialog(props: {
  accounts: Account[];
  tags: string[];
  close: () => void;
  apply: (change: TagChange) => void;
}) {
  const [value, setValue] = useState("");
  const tag = value.trim();
  const tooLong = [...tag].length > 32;
  const has = (a: Account) => a.tags?.includes(tag);
  const canAdd = tag !== "" && !tooLong && !props.accounts.every(has);
  return (
    <ConfigDialog title={t("title", { count: props.accounts.length })} close={props.close}>
      <form
        class="stack"
        onSubmit={(e) => {
          e.preventDefault();
          if (canAdd) props.apply({ add_tag: tag });
        }}
      >
        <p>{t("about")}</p>
        <label class="field" data-part="field">
          <span class="label">{t("name")}</span>
          <input
            data-slot="input"
            type="text"
            autocomplete="off"
            aria-invalid={tooLong || undefined}
            placeholder={t("example")}
            value={value}
            onInput={(e) => setValue(e.currentTarget.value)}
          />
        </label>
        {tooLong && <Notice tone="danger">{t("tooLong")}</Notice>}
        {props.tags.length > 0 && (
          <div class="account-tag-choices">
            {props.tags.map((name) => (
              <Button key={name} size="small" pressed={tag === name} onClick={() => setValue(name)}>
                {name}
              </Button>
            ))}
          </div>
        )}
        <div class="actions">
          <Button type="submit" variant="primary" disabled={!canAdd}>
            {t("add")}
          </Button>
          {props.accounts.some(has) && (
            <Button onClick={() => props.apply({ remove_tag: tag })}>{t("remove")}</Button>
          )}
          <Button onClick={props.close}>{t("cancel")}</Button>
        </div>
      </form>
    </ConfigDialog>
  );
}
