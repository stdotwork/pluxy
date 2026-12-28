import type { SetupClient } from "../../ui/kit/api";
import type { SetupOptions } from "../../ui/kit/pages/setup";
import type { ToolPageOptions } from "../../ui/kit/pages/tool";
import type { ToolsOptions } from "../../ui/kit/pages/tools";
import {
  type AddonView,
  type agentPages,
  localToolPage,
  rowAction,
  toolAction,
  toolNotes,
} from "./agentPages";
import { FIRST } from "./connectionCopy";
import type { Connection } from "./host";
import { readKeyOwners } from "./keyOwners";

export interface ToolHooksInput {
  conn: Pick<Connection, "mode" | "target">;
  agents: ReturnType<typeof agentPages>;
  view: AddonView;
  extraTools?: SetupClient[];
  loadDevice: () => void;
  onRefresh: () => void;
  keepRunning?: SetupOptions["keepRunning"];
}

export function toolHooks(input: ToolHooksInput): {
  tools: ToolsOptions;
  setup: SetupOptions;
  tool: ToolPageOptions;
} {
  const { agents, view } = input;
  const remote = input.conn.mode === "remote";
  const toolConnectable = remote
    ? undefined
    : (client: SetupClient) => rowAction(client, agents, view).kind === "connect";
  const common = {
    extraTools: remote ? undefined : (input.extraTools ?? []),
    isRemote: remote,
    localPages: remote ? agents.map((a) => ({ name: a.title, page: a.id })) : undefined,
    onRefresh: input.onRefresh,
    notes: remote ? undefined : toolNotes(view),
    toolConnectable,
  };
  return {
    tools: {
      ...common,
      toolAction: remote ? undefined : toolAction(agents, view, input.loadDevice),
      keyOwners: () => readKeyOwners(input.conn.target),
    },
    setup: {
      ...common,
      before: [FIRST.rail[0] ?? ""],
      keepRunning: input.keepRunning,
      toolAction: remote ? undefined : toolAction(agents, view, input.loadDevice),
    },
    tool: {
      isRemote: remote,
      localPage: (client) => (remote ? undefined : localToolPage(client, agents, view)),
    },
  };
}
