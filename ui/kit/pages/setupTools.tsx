import type { ComponentChildren } from "preact";
import type { SetupClient } from "../api";
import { LinkButton } from "../base";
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
  lead: "A connected tool sends its requests through pluxy, so it uses your accounts. pluxy keeps a copy of every file it changes, so you can undo it.",
  leadThere:
    "These tools are on the computer pluxy runs on. A connected tool sends its requests through pluxy, so it uses your accounts.",
  none: "No coding tools found on this computer.",
  noneThere: "No coding tools found on the computer pluxy runs on.",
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
  const firstConnectId = clients.find((c) =>
    props.options?.toolConnectable
      ? props.options.toolConnectable(c)
      : c.can_connect && c.installed && c.state !== "configured",
  )?.id;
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
      lead={s.remote ? t("leadThere") : t("lead")}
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
      {clients.length === 0 ? (
        <div class="setup-empty">
          <span class="setup-empty-icon" aria-hidden="true">
            <Icon name="terminal" size={20} />
          </span>
          <p>{s.remote ? t("noneThere") : t("none")}</p>
        </div>
      ) : (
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
