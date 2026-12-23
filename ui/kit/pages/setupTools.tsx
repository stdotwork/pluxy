import type { ComponentChildren } from "preact";
import type { SetupClient } from "../api";
import { Button, LinkButton } from "../base";
import { Icon } from "../icons";
import { strings } from "../strings";
import { Notice } from "../ui";
import { AgentToolsLine, choiceFor, showsAgentTools, useAgentToolsChoice } from "./agentTools";
import type { SetupOptions } from "./setup";
import { canServe } from "./setup.helpers";
import { type SetupNav, StepScreen, useSetupState } from "./setupStep";
import { ConnectButtons, NoteLine, ToolRowItem, toolHref, useRowNote } from "./tools";
import { isUnchecked } from "./tools.helpers";

const t = strings("setupTools", {
  title: "Connect your coding tools",
  lead: "Connecting changes a tool's settings so it uses pluxy, and Disconnect puts them back.",
  none: "No coding tools found on this computer. Install one, such as Claude Code or Codex, then look again.",
  noneThere:
    "No coding tools found on the computer pluxy runs on. Install one there, such as Claude Code or Codex, then look again.",
  looking: "Looking for coding tools on this computer…",
  lookingThere: "Looking for coding tools on the computer pluxy runs on…",
  lookFailed: "Could not look: {error}.",
  lookAgain: "Look again",
  other: "Using a tool not listed here?",
  openTools: "Point any tool at pluxy",
  byHand: "Set up on Tools",
  noAccount: "pluxy has no working account yet, so a tool you connect gets errors until you add one.",
  toAccounts: "Go to Accounts",
  localPages: "Set up a tool on this computer:",
});

export function ToolsStep(props: { nav: SetupNav; options?: SetupOptions }) {
  const s = useSetupState();
  const { noteOf, setRowNote } = useRowNote();
  const choice = useAgentToolsChoice();
  const clients = [...s.setup.found.clients, ...(props.options?.extraTools ?? [])].filter(
    (c, i, all) => c.installed && all.findIndex((x) => x.id === c.id) === i,
  );
  const working = s.accounts.some((a) => canServe(a, s.running));
  const everyTool = [...s.setup.found.clients, ...(props.options?.extraTools ?? [])].filter(
    (c, i, all) => all.findIndex((x) => x.id === c.id) === i,
  );
  const hostNotes = props.options?.notes?.(everyTool);
  const localPages = props.options?.localPages ?? [];
  const done = s.connected.length > 0;
  const scanning = s.setup.scanning || s.tools.scanBusy;
  const lookAgain = async () => {
    await s.tools.scan();
    props.options?.onRefresh?.();
  };
  const connectable = (c: SetupClient) =>
    props.options?.toolConnectable
      ? props.options.toolConnectable(c)
      : c.can_connect && c.installed && c.state !== "configured";
  const firstConnectId = clients.find(connectable)?.id;
  const changed = () => {
    s.reload();
    void s.tools.scan();
  };
  const action = (client: SetupClient): { node: ComponentChildren; connects: boolean } => {
    const custom = props.options?.toolAction?.(client, client.id === firstConnectId);
    if (custom !== undefined && custom !== null && custom !== false && custom !== "")
      return { node: custom, connects: false };
    if (client.can_connect && client.installed) {
      const node = (
        <ConnectButtons
          client={client}
          primary={client.state !== "configured"}
          agentTools={choiceFor(client, choice)}
          onDone={(note) => setRowNote(client.id, note)}
          onChanged={changed}
        />
      );
      return { node, connects: true };
    }
    if (client.state === "configured") return { node: null, connects: false };
    return {
      node: (
        <LinkButton size="small" href={toolHref(client.id)}>
          {t("byHand")}
        </LinkButton>
      ),
      connects: false,
    };
  };
  return (
    <StepScreen
      step="tools"
      title={t("title")}
      lead={clients.some((c) => connectable(c) || c.connected_by_pluxy) ? t("lead") : undefined}
      nav={props.nav}
      skip={!done}
      primary={done ? undefined : null}
    >
      {!working && (
        <Notice tone="warn">
          {t("noAccount")}{" "}
          <button type="button" class="setup-link" onClick={() => props.nav.go("accounts")}>
            {t("toAccounts")}
          </button>
        </Notice>
      )}
      {hostNotes?.above && <div class="tools-card-note">{hostNotes.above}</div>}
      {!scanning && s.tools.scanError && (
        <Notice tone="danger">{t("lookFailed", { error: s.tools.scanError.replace(/\.$/, "") })}</Notice>
      )}
      {clients.length === 0 && scanning && (
        <div class="setup-looking" role="status">
          <span class="setup-looking-text">{s.remote ? t("lookingThere") : t("looking")}</span>
          <span class="setup-looking-bar" aria-hidden="true">
            <span />
          </span>
        </div>
      )}
      {clients.length === 0 && !scanning && (
        <div class="setup-empty">
          <span class="setup-empty-icon" aria-hidden="true">
            <Icon name="terminal" size={20} />
          </span>
          <p>{s.remote ? t("noneThere") : t("none")}</p>
          <Button size="small" icon="refresh" onClick={lookAgain}>
            {t("lookAgain")}
          </Button>
        </div>
      )}
      {clients.length > 0 && (
        <div class="tool-rows setup-tools">
          {clients.map((client) => {
            const note = noteOf(client.id);
            const row = action(client);
            return (
              <ToolRowItem
                key={client.id}
                client={client}
                unchecked={isUnchecked(client)}
                action={row.node}
                extra={
                  showsAgentTools(client, row.connects) && (
                    <AgentToolsLine
                      client={client}
                      choice={row.connects ? choice : undefined}
                      onDone={(note) => setRowNote(client.id, note)}
                      onChanged={changed}
                    />
                  )
                }
                link={false}
              >
                {note && <NoteLine note={note} />}
              </ToolRowItem>
            );
          })}
        </div>
      )}
      {localPages.length > 0 && (
        <p class="setup-quiet">
          {t("localPages")}{" "}
          {localPages.map((page, i) => (
            <span key={page.page}>
              {i > 0 && ", "}
              <a href={`#/${page.page}`}>{page.name}</a>
            </span>
          ))}
        </p>
      )}
      {hostNotes?.below}
      <p class="setup-quiet setup-promise">
        <Icon name="info" size={14} />
        <span>
          {t("other")} <a href="#/tools/other">{t("openTools")}</a>
        </span>
      </p>
    </StepScreen>
  );
}
