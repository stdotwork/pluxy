import { useEffect, useState } from "preact/hooks";
import type { ClientKey, UsageEvent } from "../api";
import { Icon } from "../icons";
import { timeTaken } from "../parts";
import { usePrivacy } from "../privacy";
import { strings } from "../strings";
import { ToolMark } from "./toolMark";

const t = strings("requests.running", {
  seconds: "{count} s",
});

export const slug = (name: string) =>
  name
    .trim()
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-|-$/g, "");

export function SourceMark(props: {
  event: Pick<UsageEvent, "key_id" | "label">;
  keys?: ClientKey[];
  name: string;
  kind: "key" | "package";
}) {
  const p = usePrivacy();
  const e = props.event;
  if (props.kind === "package") {
    return (
      <span class="req-mark" data-mark="package" aria-hidden="true">
        <Icon name="extensions" size={12} />
      </span>
    );
  }
  const labelled = !!(e.label?.trim() || props.keys?.find((k) => k.id === e.key_id)?.label?.trim());
  if (!labelled || p.on) {
    return (
      <span class="req-mark" data-mark="key" aria-hidden="true">
        <Icon name="key" size={12} />
      </span>
    );
  }
  return (
    <span class="req-mark" data-mark="tool">
      <ToolMark id={slug(props.name)} name={props.name} />
    </span>
  );
}

export function runningFor(startedAt: number, now: number): string {
  const seconds = Math.max(0, Math.floor((now - startedAt) / 1_000));
  return seconds < 60 ? t("seconds", { count: seconds }) : timeTaken(seconds * 1_000);
}

export function useSeconds() {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    const timer = setInterval(() => setNow(Date.now()), 1_000);
    return () => clearInterval(timer);
  }, []);
  return now;
}
