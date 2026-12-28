import { strings } from "../strings";

const t = strings("parts.requestRow", {
  underMs: "<1 ms",
  ms: "{count} ms",
  seconds: "{count} s",
  minutes: "{minutes}m {seconds}s",
});

export function timeTaken(ms: number): string {
  if (Math.round(ms) < 1) return t("underMs");
  if (ms < 1000) return t("ms", { count: Math.round(ms) });
  if (ms < 60_000) return t("seconds", { count: (ms / 1000).toFixed(1) });
  const seconds = Math.round(ms / 1000);
  return t("minutes", { minutes: Math.floor(seconds / 60), seconds: seconds % 60 });
}

export function ResultMark(props: { failed: boolean; label?: string; size?: number }) {
  const size = props.size ?? 16;
  return (
    <svg
      class="result-mark"
      data-part="result-mark"
      data-outcome={props.failed ? "failed" : "ok"}
      viewBox="0 0 16 16"
      width={size}
      height={size}
      role={props.label ? "img" : undefined}
      aria-label={props.label}
      aria-hidden={props.label ? undefined : "true"}
      focusable="false"
    >
      <circle cx="8" cy="8" r="7" />
      <path d={props.failed ? "M5.6 5.6l4.8 4.8M10.4 5.6l-4.8 4.8" : "M4.9 8.3l2.1 2.1 4.1-4.5"} />
    </svg>
  );
}

export const requestHref = (id?: string) =>
  id ? `#/requests?trace=${encodeURIComponent(id)}` : "#/requests";
