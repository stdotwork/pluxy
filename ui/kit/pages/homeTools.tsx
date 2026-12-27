import { useState } from "preact/hooks";
import { problem } from "../api";
import type { SetupClient } from "../api/setup";
import { Button } from "../base";
import { usePrivacy } from "../privacy";
import { shownPath } from "../save";
import { strings } from "../strings";
import { useKit } from "../ui";
import { NeedLine } from "./homeNeedLine";
import { ToolMark, toolHref } from "./toolMark";

const t = strings("home.tools", {
  unreadable:
    "pluxy can't read its settings file {path}, and {tool} may not start. Look for a missing comma or quote in it.",
  away: "Its settings in {path} were changed, so {tool} no longer uses pluxy.",
  checkAgain: "Check again",
  checkAgainOf: "Check {tool}'s settings again",
  still: "Still not readable.",
  checkFailed: "Could not check the settings.",
  reconnect: "Connect again",
  reconnectOf: "Connect {tool} to pluxy again",
  reconnected: "{tool} uses pluxy again",
  reconnectedWhy: "Restart {tool} if it is open.",
  failed: "Could not connect it: {reason}",
});

export function brokenTools(clients: readonly SetupClient[], told: ReadonlySet<string>): SetupClient[] {
  return clients.filter(
    (c) =>
      c.installed &&
      c.connected_by_pluxy === true &&
      !told.has(c.id) &&
      (c.state === "refused" || c.state === "needs-update" || c.state === "not-configured"),
  );
}

export function BrokenToolLine(props: { client: SetupClient; reload: () => Promise<boolean> }) {
  const { api, toasts } = useKit();
  const p = usePrivacy();
  const [busy, setBusy] = useState(false);
  const [note, setNote] = useState<{ state: SetupClient["state"]; text: string }>();
  const { client } = props;
  const tool = client.name;
  const path = shownPath(client.config, p.on);
  const unreadable = client.state === "refused";
  const act = async () => {
    setBusy(true);
    setNote(undefined);
    let said: string | undefined;
    if (!unreadable) {
      const failed = problem(await api.connectClient(client.id));
      if (failed !== undefined) said = t("failed", { reason: p.text(failed) });
      else
        toasts?.show({
          kind: "note",
          tone: "good",
          title: t("reconnected", { tool }),
          body: t("reconnectedWhy", { tool }),
        });
    }
    const checked = await props.reload();
    setBusy(false);
    if (unreadable) said = t(checked ? "still" : "checkFailed");
    if (said) setNote({ state: client.state, text: said });
  };
  return (
    <NeedLine
      part="home-broken-tool"
      mark={<ToolMark id={client.id} name={tool} />}
      name={
        <a class="home-need-name" href={toolHref(client.id)}>
          {tool}
        </a>
      }
      why={
        <>
          {t(unreadable ? "unreadable" : "away", { path, tool })}
          {note?.state === client.state && (
            <span class="al-fix-error" role="status">
              {" "}
              {note.text}
            </span>
          )}
        </>
      }
      fix={
        <Button
          size="small"
          disabled={busy}
          label={t(unreadable ? "checkAgainOf" : "reconnectOf", { tool })}
          onClick={() => void act()}
        >
          {t(unreadable ? "checkAgain" : "reconnect")}
        </Button>
      }
    />
  );
}
