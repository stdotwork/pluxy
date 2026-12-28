import { useLayoutEffect, useRef } from "preact/hooks";
import type { ServedModel } from "../../ui/kit/api";
import { SettingRow } from "../../ui/kit/parts/settingRow";
import { strings } from "../../ui/kit/strings";
import { Button, Notice, useAction, useKit } from "../../ui/kit/ui";
import type { ToolSetup } from "./clientPage";
import { plainReply, useShown } from "./toolWords";

const t = strings("modelImport", {
  load: "Import models from pluxy",
  cancel: "Cancel import",
});

type Merge = (models: ServedModel[]) => void;

export function useModelImport() {
  const { api } = useKit();
  const action = useAction(() => {});
  const cancel = useRef<(() => void) | undefined>(undefined);
  useLayoutEffect(() => () => cancel.current?.(), []);
  const run = (s: ToolSetup, merge: Merge) =>
    action.run(async () => {
      const cancelled = new Promise<void>((resolve) => {
        cancel.current = resolve;
      });
      const reply = await Promise.race([api.servedModels(), cancelled]);
      cancel.current = undefined;
      if (!reply || !s.current()) return { status: 200 };
      if (reply.body) {
        s.setDone(false);
        merge(reply.body.models);
      }
      return plainReply(reply);
    });
  return { busy: action.busy, error: action.error, run, cancel: () => cancel.current?.() };
}

export function ModelImport(props: {
  s: ToolSetup;
  imports: ReturnType<typeof useModelImport>;
  name: string;
  description: string;
  merge: Merge;
}) {
  const { s, imports } = props;
  const shown = useShown();
  return (
    <>
      <SettingRow name={props.name} description={props.description}>
        <span class="tool-inline">
          <Button
            busy={imports.busy}
            onClick={() => imports.run(s, props.merge)}
            disabled={s.busy || !s.core}
          >
            {t("load")}
          </Button>
          {imports.busy && <Button onClick={imports.cancel}>{t("cancel")}</Button>}
        </span>
      </SettingRow>
      {imports.error && <Notice tone="danger">{shown.text(imports.error)}</Notice>}
    </>
  );
}
