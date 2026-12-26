import { Icon } from "../icons";
import { usePrivacy } from "../privacy";
import { type Computer, MACHINE_RATIO, type MachineKind, machineKind, toolsOf } from "./computers";
import { slug } from "./requestsRunning";
import { ToolMark } from "./toolMark";

const TOOLS_ON_SCREEN = 3;
const TOOLS_ON_HOME = 4;

function Outline(props: { kind: MachineKind }) {
  switch (props.kind) {
    case "laptop":
      return (
        <>
          <rect class="dmach-body" x="13" y="3" width="70" height="49" rx="5" />
          <rect class="dmach-lit" x="17" y="7" width="62" height="41" rx="2" />
          <path class="dmach-body" d="M4 54H92V56.5Q92 61 87 61H9Q4 61 4 56.5Z" />
          <path class="dmach-line" d="M40 54.5Q40 56.5 42 56.5H54Q56 56.5 56 54.5" />
          <circle class="dmach-led" cx="84" cy="57.5" r="1.8" />
        </>
      );
    case "desktop":
      return (
        <>
          <path class="dmach-body" d="M41 50H55L57 59H39Z" />
          <path class="dmach-body" d="M29 61Q29 58 32 58H64Q67 58 67 61Z" />
          <rect class="dmach-body" x="7" y="2" width="82" height="50" rx="5" />
          <rect class="dmach-lit" x="11" y="6" width="74" height="39" rx="2" />
          <circle class="dmach-led" cx="83" cy="48.5" r="1.8" />
        </>
      );
    case "server":
      return (
        <>
          <rect class="dmach-body" x="11" y="2" width="74" height="59" rx="5" />
          <rect class="dmach-lit" x="15" y="6" width="66" height="28" rx="2" />
          <path class="dmach-line" d="M11 38H85M11 49.5H85M18 43.8H48M18 55.3H48" />
          <circle class="dmach-led" cx="78" cy="43.8" r="2" />
          <circle class="dmach-led" cx="78" cy="55.3" r="2" />
        </>
      );
    default: {
      const _exhaustive: never = props.kind;
      return _exhaustive;
    }
  }
}

export function Machine(props: { computer: Computer; width: number }) {
  const { computer: c, width } = props;
  const p = usePrivacy();
  const tools = toolsOf(c).filter((tool) => tool.label !== "");
  const most = c.isHome ? TOOLS_ON_HOME : TOOLS_ON_SCREEN;
  const shown = tools.slice(0, tools.length > most ? most - 1 : most);
  const kind = machineKind(p.on ? { ...c, name: "" } : c);
  const trouble = c.state !== "offline" && c.problem !== undefined;
  return (
    <span
      class="dmach"
      data-kind={kind}
      data-state={c.state}
      style={{ width: `${width}px`, height: `${width * MACHINE_RATIO}px`, "--machine": `${width}px` }}
    >
      <svg viewBox="0 0 96 64" aria-hidden="true">
        <Outline kind={kind} />
      </svg>
      <span class="dmach-tools">
        {shown.map((tool) => (
          <span
            key={tool.label}
            class="dmach-tool"
            title={p.on ? undefined : tool.label}
            data-running={tool.running > 0 ? "" : undefined}
          >
            {p.on ? <Icon name="key" size={12} /> : <ToolMark id={slug(tool.label)} name={tool.label} />}
          </span>
        ))}
        {tools.length > shown.length && <span class="dmach-more b-num">+{tools.length - shown.length}</span>}
      </span>
      {trouble && (
        <span class="dmach-badge" data-kind={c.problem?.kind}>
          <Icon name={c.problem?.kind === "adding" ? "download" : "alert"} size={12} />
        </span>
      )}
    </span>
  );
}

export function MachineStack(props: { width: number; plus?: boolean }) {
  return (
    <span
      class="dmach"
      data-kind={props.plus ? "new" : "stack"}
      style={{ width: `${props.width}px`, height: `${props.width * MACHINE_RATIO}px` }}
    >
      <svg viewBox="0 0 96 64" aria-hidden="true">
        {props.plus ? (
          <>
            <rect class="dmach-body" x="13" y="3" width="70" height="49" rx="5" />
            <path class="dmach-body" d="M4 54H92V56.5Q92 61 87 61H9Q4 61 4 56.5Z" />
            <path class="dmach-plus" d="M48 19V36M39.5 27.5H56.5" />
          </>
        ) : (
          <>
            <rect class="dmach-body" x="25" y="3" width="60" height="38" rx="5" />
            <rect class="dmach-body" x="18" y="12" width="60" height="38" rx="5" />
            <rect class="dmach-body" x="11" y="21" width="60" height="40" rx="5" />
          </>
        )}
      </svg>
    </span>
  );
}
