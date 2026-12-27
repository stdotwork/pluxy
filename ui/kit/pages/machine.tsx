import { Icon } from "../icons";
import { usePrivacy } from "../privacy";
import { type Computer, machineKind } from "./computers";

export function Machine({ computer }: { computer: Computer }) {
  const p = usePrivacy();
  const kind = machineKind(p.on ? { ...computer, name: "" } : computer);
  return (
    <span class="dmach" data-kind={kind} aria-hidden="true">
      <svg aria-hidden="true" viewBox="0 0 64 48">
        {kind === "server" ? (
          <>
            <rect x="8" y="5" width="48" height="17" rx="4" />
            <rect x="8" y="26" width="48" height="17" rx="4" />
            <path d="M15 13h16m-16 21h16" />
            <path class="dmach-led" d="M48 13h.1M48 34h.1" />
          </>
        ) : (
          <>
            {kind === "laptop" ? (
              <>
                <rect x="8" y="5" width="48" height="34" rx="4" />
                <path d="M2 39h60q-1 5-6 5H8q-5 0-6-5Z" />
              </>
            ) : (
              <>
                <path d="M28 36l-1 7h10l-1-7M21 43h22" />
                <rect x="4" y="3" width="56" height="34" rx="4" />
              </>
            )}
            <path class="dmach-screen" d="M12 9h40v23H12z" />
          </>
        )}
      </svg>
      {kind !== "server" && <Icon name={computer.isHome ? "home" : "terminal"} />}
    </span>
  );
}
