import type { ComponentChildren } from "preact";
import { useEffect, useId, useState } from "preact/hooks";
import { problem, type SetupClient } from "../api";
import { usePrivacy } from "../privacy";
import { strings } from "../strings";
import { useKit } from "../ui";
import type { RowNote } from "./tools";
import { agentToolsOf } from "./tools.helpers";

const t = strings("agentTools", {
  hint: "{tool}'s agent can ask pluxy about quota, models, routes and failed requests.",
  heading: "Agent tools",
  choice: "Add when connecting",
  readOnly: "These checks run without asking and can't change your settings.",
  on: "Agent tools are on. Start {tool} again so it reads the change.",
  off: "Agent tools are off. Start {tool} again so it reads the change.",
  failedOn: "Could not turn on agent tools for {tool}. {reason}",
  failedOff: "Could not turn off agent tools for {tool}. {reason}",
  problem: "Its agent tools could not be added: {reason}",
  left: "Its agent tools could not be taken out: {reason}",
});

export const agentToolsProblemText = (reason: string, after: "connect" | "disconnect" = "connect") =>
  t(after === "connect" ? "problem" : "left", { reason });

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

export function choiceFor(
  client: SetupClient,
  choice: AgentToolsChoice,
  connected = false,
): boolean | undefined {
  return agentToolsOf(client, connected).kind === "choice" ? choice.wanted(client.id) : undefined;
}

export function AgentToolsSection(props: {
  client: SetupClient;
  connected?: boolean;
  choice?: AgentToolsChoice;
  onDone: (note: RowNote, state?: "on" | "off") => void;
  onChanged: () => void;
  children?: ComponentChildren;
}) {
  const { api, unauthorized } = useKit();
  const p = usePrivacy();
  const labelId = useId();
  const hintId = useId();
  const tool = props.client.name;
  const [asked, setAsked] = useState<boolean>();
  const [told, setTold] = useState<boolean>();
  useEffect(() => setTold(undefined), [props.client]);
  const view = agentToolsOf(props.client, props.connected);
  if (view.kind === "none" || (view.kind === "choice" && !props.choice)) return props.children ?? null;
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
    const state = now === "on" || now === "off" ? now : on ? "on" : "off";
    setTold(state === "on");
    props.onDone({ tone: "ok", text: t(state, { tool }) }, state);
    props.onChanged();
  };
  const live = view.kind === "set";
  const shown = live ? (asked ?? told ?? view.on) : props.choice?.wanted(props.client.id);
  const busy = asked !== undefined;
  return (
    <section class="tool-section card" aria-labelledby={labelId} data-part="tool-agent-section">
      <h2 id={labelId}>{t("heading")}</h2>
      <div class="tool-agent" data-part="tool-agent" data-state={live ? (shown ? "on" : "off") : "choice"}>
        <label class={live ? "field switch tool-agent-control" : "check tool-agent-control"}>
          <input
            type="checkbox"
            role={live ? "switch" : undefined}
            aria-labelledby={labelId}
            aria-describedby={hintId}
            aria-checked={live ? shown : undefined}
            aria-busy={busy || undefined}
            aria-disabled={busy || undefined}
            checked={shown}
            onClick={(e) => {
              if (busy) e.preventDefault();
            }}
            onChange={(e) => {
              if (live) void turn(e.currentTarget.checked);
              else props.choice?.set(props.client.id, e.currentTarget.checked);
            }}
          />
          {live && <span class="track" data-slot="switch" aria-hidden="true" />}
          <span class="tool-agent-text" id={hintId}>
            {!live && <span>{t("choice")}</span>}
            <span class="tool-agent-hint">
              {t("hint", { tool })} {t("readOnly")}
            </span>
          </span>
        </label>
      </div>
      {props.children}
    </section>
  );
}
