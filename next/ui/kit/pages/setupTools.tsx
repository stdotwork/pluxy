import { useState } from "preact/hooks";
import type { SetupClient } from "../api";
import { strings } from "../strings";
import { Notice } from "../ui";
import type { SetupOptions } from "./setup";
import { canServe } from "./setup.helpers";
import { type SetupNav, StepScreen, useSetupState } from "./setupStep";
import { ConnectButtons, NoteLine, type RowNote, ToolRowItem, toolHref } from "./tools";
import { isUnchecked, toolName } from "./tools.helpers";

const t = strings("setupTools", {
  title: "Connect your coding tools",
  lead: "A connected tool sends its requests through pluxy, so it uses your accounts. pluxy keeps a copy of every file it changes, so you can undo it.",
  leadThere:
    "These tools are on the computer pluxy runs on. A connected tool sends its requests through pluxy, so it uses your accounts.",
  none: "No coding tools found on this computer.",
  noneThere: "No coding tools found on the computer pluxy runs on.",
  other: "Using a tool not listed here? Another tool shows how to point any tool at pluxy.",
  openTools: "Open Another tool",
  byHand: "Set up on Tools",
  noAccount: "pluxy has no working account yet, so a tool you connect gets errors until you add one.",
  toAccounts: "Go to Accounts",
  localPages: "Set up a tool on this computer:",
});

export function ToolsStep(props: { nav: SetupNav; options?: SetupOptions }) {
  const s = useSetupState();
  const [notes, setNotes] = useState<Record<string, RowNote | undefined>>({});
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
  const action = (client: SetupClient) => {
    const custom = props.options?.toolAction?.(client, client.id === firstConnectId);
    if (custom !== undefined && custom !== null && custom !== false && custom !== "") return custom;
    if (client.can_connect && client.installed) {
      return (
        <ConnectButtons
          client={client}
          primary={client.state !== "configured"}
          onDone={(note) => setNotes((n) => ({ ...n, [client.id]: note }))}
          onChanged={() => {
            s.reload();
            void s.tools.scan();
          }}
        />
      );
    }
    if (client.state === "configured") return null;
    return (
      <a class="btn" data-part="button" data-variant="quiet" href={toolHref(client.id)}>
        {t("byHand")}
      </a>
    );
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
        <p class="setup-empty">{s.remote ? t("noneThere") : t("none")}</p>
      ) : (
        <div class="tool-rows setup-tools">
          {clients.map((client) => {
            const note = notes[client.id];
            return (
              <ToolRowItem
                key={client.id}
                client={{ ...client, name: toolName(client) }}
                unchecked={isUnchecked(client)}
                action={action(client)}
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
      <p class="setup-quiet">
        {t("other")} <a href="#/tools/other">{t("openTools")}</a>
      </p>
    </StepScreen>
  );
}
