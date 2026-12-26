import type { ComponentChildren } from "preact";
import { useState } from "preact/hooks";
import { problem, type SetupClient } from "../api";
import { Button, LinkButton } from "../base";
import { Icon } from "../icons";
import { usePrivacy } from "../privacy";
import { strings } from "../strings";
import { Notice, useKit } from "../ui";
import { choiceFor, useAgentToolsChoice } from "./agentTools";
import type { SetupOptions } from "./setup";
import { workingAccounts } from "./setup.helpers";
import { type SetupNav, StepScreen, useSetupState } from "./setupStep";
import { toolHref } from "./toolMark";
import { ConnectButtons, NoteLine, ToolRowItem, useRowNote } from "./tools";
import { isUnchecked } from "./tools.helpers";

const t = strings("setupTools", {
  title: "Connect your coding tools",
  lead: "Connect changes a tool’s settings so it uses your accounts through pluxy. Disconnect restores its previous settings.",
  connectAll: "Connect all {count}",
  connectedAll: "{count} connected.",
  testCost: "A test message can use your account’s allowance or cost money.",
  connecting: "Connecting {tool}…",
  connectFailed: "Could not connect {tool}. {reason}",
  none: "No coding tools found on this computer. Install one, such as Claude Code or Codex, then look again.",
  noneThere:
    "No coding tools found on the computer pluxy runs on. Install one there, such as Claude Code or Codex, then look again.",
  looking: "Looking for coding tools on this computer…",
  lookingThere: "Looking for coding tools on the computer pluxy runs on…",
  lookFailed: "Could not look: {error}.",
  lookAgain: "Look again",
  other: "Using a tool not listed here?",
  openTools: "Set up another tool by hand",
  byHand: "Set up on Tools",
  agentTools:
    "Let these tools ask pluxy how much usage is left, which AI and account will answer, and why a message failed",
  noAccount: "Coding tools need an AI account first.",
  toAccounts: "Add an account",
  localPages: "Set up a tool on this computer:",
});

const given = (node: ComponentChildren) =>
  node !== undefined && node !== null && node !== false && node !== "";

export function ToolsStep(props: { nav: SetupNav; options?: SetupOptions }) {
  const s = useSetupState();
  const { api, unauthorized } = useKit();
  const p = usePrivacy();
  const { noteOf, setRowNote } = useRowNote();
  const [connectingNow, setConnectingNow] = useState<string>();
  const [pressedAll, setPressedAll] = useState(false);
  const [failures, setFailures] = useState<Record<string, { text: string; later: boolean }>>({});
  const choice = useAgentToolsChoice();
  const clients = [...s.setup.found.clients, ...(props.options?.extraTools ?? [])].filter(
    (c, i, all) => c.installed && all.findIndex((x) => x.id === c.id) === i,
  );
  const working = workingAccounts(s.accounts, s.running, s.used).length > 0;
  const everyTool = [...s.setup.found.clients, ...(props.options?.extraTools ?? [])].filter(
    (c, i, all) => all.findIndex((x) => x.id === c.id) === i,
  );
  const hostNotes = props.options?.notes?.(everyTool);
  const localPages = props.options?.localPages ?? [];
  const done = s.connected.length > 0;
  const looking = s.tools.checking;
  const lookAgain = async () => {
    await s.tools.rescan();
    props.options?.onRefresh?.();
  };
  const connectable = (c: SetupClient) =>
    props.options?.toolConnectable
      ? props.options.toolConnectable(c)
      : c.can_connect && c.installed && c.state !== "configured";
  const firstConnectId = clients.find(connectable)?.id;
  const coreConnects = (c: SetupClient) =>
    c.can_connect === true &&
    c.installed &&
    c.state !== "configured" &&
    !given(props.options?.toolAction?.(c));
  const choosing = clients.filter(
    (c) => coreConnects(c) && !c.connected_by_pluxy && choiceFor(c, choice) !== undefined,
  );
  const together = clients.filter(coreConnects);
  const showAll = working && together.length > 1;
  const connectAll = async () => {
    setPressedAll(true);
    setFailures({});
    setRowNote("");
    for (const client of together) {
      setConnectingNow(client.id);
      const r = await api.connectClient(client.id, {
        label: client.name,
        agentTools: choiceFor(client, choice),
      });
      if (r.status === 401) return unauthorized();
      const why = problem(r);
      if (why !== undefined)
        setFailures((now) => ({
          ...now,
          [client.id]: { text: p.text(why), later: r.error?.code === "no_claude_model" },
        }));
      s.reload();
    }
    setConnectingNow(undefined);
    changed();
  };
  const changed = () => {
    s.reload();
    void s.tools.scan();
  };
  const action = (client: SetupClient): ComponentChildren => {
    const custom = props.options?.toolAction?.(client, working && client.id === firstConnectId);
    if (given(custom)) return custom;
    if (client.can_connect && client.installed) {
      return connectingNow ? null : (
        <ConnectButtons
          client={client}
          primary={
            working && !showAll && !connectingNow && !failures[client.id] && client.state !== "configured"
          }
          agentTools={choiceFor(client, choice)}
          onDone={(note) => {
            setFailures({});
            setRowNote(client.id, note.tone === "ok" && note.verb === "connect" ? undefined : note);
          }}
          onChanged={changed}
        />
      );
    }
    if (client.state === "configured") return null;
    return (
      <LinkButton size="small" href={toolHref(client.id)}>
        {t("byHand")}
      </LinkButton>
    );
  };
  return (
    <StepScreen
      step="tools"
      title={t("title")}
      lead={
        clients.some((c) => connectable(c) || coreConnects(c) || c.connected_by_pluxy) ? t("lead") : undefined
      }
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
      {!s.tools.scanBusy && s.tools.scanError && (
        <Notice tone="danger">{t("lookFailed", { error: s.tools.scanError.replace(/\.$/, "") })}</Notice>
      )}
      {clients.length === 0 && looking && (
        <div class="setup-looking" role="status">
          <span class="setup-looking-text">{s.remote ? t("lookingThere") : t("looking")}</span>
          <span class="setup-looking-bar" aria-hidden="true">
            <span />
          </span>
        </div>
      )}
      {clients.length === 0 && !looking && (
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
      {(showAll || connectingNow || pressedAll) && (
        <div class="setup-all" data-part="setup-connect-all" role="status">
          {showAll || connectingNow ? (
            <Button size="small" variant="primary" busy={!!connectingNow} onClick={connectAll}>
              {connectingNow
                ? t("connecting", { tool: clients.find((c) => c.id === connectingNow)?.name ?? "" })
                : t("connectAll", { count: together.length })}
            </Button>
          ) : (
            done && t("connectedAll", { count: s.connected.length })
          )}
        </div>
      )}
      {clients.length > 0 && (
        <div class="tool-rows setup-tools">
          {clients.map((client) => {
            const note = noteOf(client.id);
            const failure = failures[client.id];
            return (
              <ToolRowItem
                key={client.id}
                client={client}
                unchecked={isUnchecked(client)}
                action={action(client)}
                link={false}
              >
                {note && <NoteLine note={note} />}
                {failure && (
                  <Notice tone={failure.later ? "muted" : "danger"}>
                    {failure.later
                      ? failure.text
                      : t("connectFailed", { tool: client.name, reason: failure.text })}
                  </Notice>
                )}
              </ToolRowItem>
            );
          })}
        </div>
      )}
      {choosing.length > 0 && (
        <label class="check setup-agent-tools" data-part="tool-agent">
          <input
            type="checkbox"
            checked={choosing.every((c) => choice.wanted(c.id))}
            onChange={(e) => {
              for (const c of choosing) choice.set(c.id, e.currentTarget.checked);
            }}
          />
          <span>{t("agentTools")}</span>
        </label>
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
      {done && <p class="setup-quiet">{t("testCost")}</p>}
      <p class="setup-quiet setup-promise">
        <Icon name="info" size={14} />
        <span>
          {t("other")} <a href="#/tools/other">{t("openTools")}</a>
        </span>
      </p>
    </StepScreen>
  );
}
