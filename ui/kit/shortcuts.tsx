import { Dialog } from "./base";
import type { ShortcutRow } from "./commands";
import { strings } from "./strings";

const t = strings("shortcuts", {
  title: "Keyboard shortcuts",
  description: "Shortcuts work anywhere except while you type in a field.",
  sequence: "then",
});

export function ShortcutsDialog(props: { rows: ShortcutRow[]; onClose: () => void }) {
  return (
    <Dialog open onClose={props.onClose} title={t("title")} description={t("description")}>
      <dl class="shortcuts" data-part="shortcuts">
        {props.rows.map((row) => (
          <div key={row.id} class="shortcuts-row" data-shortcut={row.id}>
            <dt>{row.label}</dt>
            <dd>
              {row.keys.map((key, i) => (
                <span key={key}>
                  {i > 0 && row.sequence && <span class="shortcuts-then">{t("sequence")}</span>}
                  <kbd>{key}</kbd>
                </span>
              ))}
            </dd>
          </div>
        ))}
      </dl>
    </Dialog>
  );
}
