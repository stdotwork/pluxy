import type { ComponentChildren } from "preact";
import { useEffect, useId, useState } from "preact/hooks";
import { problem, type SetupClient } from "../api";
import { Icon } from "../icons";
import { usePrivacy } from "../privacy";
import { strings } from "../strings";
import { useKit } from "../ui";
import type { RowNote } from "./tools";
import { agentToolsOf } from "./tools.helpers";

const t = strings("agentTools", {
  label: "Agent tools",
  hint: "{tool}'s agent can ask pluxy about quota, models, routes and failed requests. No key goes in its files.",
  aboutAll:
    "Agent tools let a tool's agent ask pluxy about quota, models, routes and failed requests. No key goes in its files.",
  heading: "Agent tools",
  about:
    "pluxy adds itself to {tool} as an MCP server, so {tool}'s agent can look up quota, models, routes and failed requests without leaving the chat.",
  asks: "Those lookups run without asking. Changing a tool's model asks you first.",
  secret: "Only the command that starts pluxy goes in {tool}'s files, never a key.",
  on: "Agent tools are on. Start {tool} again so it reads the change.",
  off: "Agent tools are off. Start {tool} again so it reads the change.",
  failedOn: "Could not turn on agent tools for {tool}. {reason}",
  failedOff: "Could not turn off agent tools for {tool}. {reason}",
  problem: "Its agent tools could not be added: {reason}",
});

export const agentToolsProblemText = (reason: string) => t("problem", { reason });

export interface AgentToolsChoice {
  wanted(id: string): boolean;
  set(id: string, on: boolean): void;
}

export function useAgentToolsChoice(): AgentToolsChoice {
  const [off, setOff] = useState<ReadonlySet<string>>(new Set());
  return {
    wanted: (id) => !off.has(id),
    set: (id, on) =>
      setOff((now) => {
        const next = new Set(now);
        if (on) next.delete(id);
        else next.add(id);
        return next;
      }),
  };
}

export function showsAgentTools(client: SetupClient, offersChoice: boolean, connected = false): boolean {
  const kind = agentToolsOf(client, connected).kind;
  return kind === "set" || (kind === "choice" && offersChoice);
}

export function choiceFor(
  client: SetupClient,
  choice: AgentToolsChoice,
  connected = false,
): boolean | undefined {
  return agentToolsOf(client, connected).kind === "choice" ? choice.wanted(client.id) : undefined;
}

function ControlText(props: { tool: string; labelId?: string; hintId?: string }) {
  return (
    <span class="tool-agent-text">
      <span id={props.labelId} class="tool-agent-label">
        {t("label")}
      </span>
      {props.hintId && (
        <span id={props.hintId} class="tool-agent-hint">
          {t("hint", { tool: props.tool })}
        </span>
      )}
    </span>
  );
}

function AgentToolsCheck(props: {
  client: SetupClient;
  choice: AgentToolsChoice;
  hint: boolean;
  describedBy?: string;
}) {
  const labelId = useId();
  const hintId = useId();
  return (
    <label class="check tool-agent-control">
      <input
        type="checkbox"
        aria-labelledby={labelId}
        aria-describedby={props.hint ? hintId : props.describedBy}
        checked={props.choice.wanted(props.client.id)}
        onChange={(e) => props.choice.set(props.client.id, e.currentTarget.checked)}
      />
      <ControlText tool={props.client.name} labelId={labelId} hintId={props.hint ? hintId : undefined} />
    </label>
  );
}

function AgentToolsSwitch(props: {
  client: SetupClient;
  on: boolean;
  hint: boolean;
  describedBy?: string;
  onDone: (note: RowNote) => void;
  onChanged: () => void;
}) {
  const { api, unauthorized } = useKit();
  const p = usePrivacy();
  const labelId = useId();
  const hintId = useId();
  const tool = props.client.name;
  const [asked, setAsked] = useState<boolean>();
  const [told, setTold] = useState<boolean>();
  useEffect(() => setTold(undefined), [props.client]);
  const turn = async (on: boolean) => {
    if (asked !== undefined) return;
    setAsked(on);
    const reply = await api.setAgentTools(props.client.id, on);
    setAsked(undefined);
    if (reply.status === 401) return unauthorized();
    const why = problem(reply);
    if (why !== undefined) {
      const reason = p.text(why);
      props.onDone({ tone: "danger", text: t(on ? "failedOn" : "failedOff", { tool, reason }), reason });
      props.onChanged();
      return;
    }
    const now = reply.body?.client.agent_tools;
    setTold(now === "on" || now === "off" ? now === "on" : on);
    props.onDone({ tone: "ok", text: t(on ? "on" : "off", { tool }) });
    props.onChanged();
  };
  const shown = asked ?? told ?? props.on;
  return (
    <label class="field switch tool-agent-control" data-part="field">
      <input
        type="checkbox"
        role="switch"
        aria-labelledby={labelId}
        aria-describedby={props.hint ? hintId : props.describedBy}
        aria-checked={shown}
        aria-busy={asked !== undefined ? "true" : undefined}
        checked={shown}
        disabled={asked !== undefined}
        onChange={(e) => void turn(e.currentTarget.checked)}
      />
      <span class="track" data-slot="switch" aria-hidden="true" />
      <ControlText tool={tool} labelId={labelId} hintId={props.hint ? hintId : undefined} />
    </label>
  );
}

interface AgentToolsProps {
  client: SetupClient;
  connected?: boolean;
  choice?: AgentToolsChoice;
  onDone: (note: RowNote) => void;
  onChanged: () => void;
}

export function AgentToolsAbout(props: { id: string }) {
  return (
    <p id={props.id} class="tool-agent-about" data-part="tool-agent-about">
      <span class="tool-agent-about-tile" aria-hidden="true">
        <Icon name="sparkles" size={14} />
      </span>
      <span>{t("aboutAll")}</span>
    </p>
  );
}

export function AgentToolsLine(props: AgentToolsProps & { hint?: boolean; describedBy?: string }) {
  const hint = props.hint !== false;
  const view = agentToolsOf(props.client, props.connected);
  if (!showsAgentTools(props.client, props.choice !== undefined, props.connected)) return null;
  return (
    <div
      class="tool-agent"
      data-part="tool-agent"
      data-state={view.kind === "set" ? (view.on ? "on" : "off") : "choice"}
    >
      {view.kind === "set" ? (
        <AgentToolsSwitch
          client={props.client}
          on={view.on}
          hint={hint}
          describedBy={props.describedBy}
          onDone={props.onDone}
          onChanged={props.onChanged}
        />
      ) : (
        props.choice && (
          <AgentToolsCheck
            client={props.client}
            choice={props.choice}
            hint={hint}
            describedBy={props.describedBy}
          />
        )
      )}
    </div>
  );
}

export function AgentToolsSection(props: AgentToolsProps & { children?: ComponentChildren }) {
  if (!showsAgentTools(props.client, props.choice !== undefined, props.connected)) return null;
  const tool = props.client.name;
  return (
    <section class="tool-section card" aria-labelledby="tool-agent-tools" data-part="tool-agent-section">
      <h2 id="tool-agent-tools">{t("heading")}</h2>
      <p>{t("about", { tool })}</p>
      <p class="muted">
        {t("asks")} {t("secret", { tool })}
      </p>
      <AgentToolsLine
        client={props.client}
        connected={props.connected}
        choice={props.choice}
        hint={false}
        onDone={props.onDone}
        onChanged={props.onChanged}
      />
      {props.children}
    </section>
  );
}
