import type { ComponentChildren } from "preact";
import { useCallback, useEffect, useMemo, useState } from "preact/hooks";
import { type Status, statusApi } from "./api/status";
import { Button } from "./base";
import { type Mismatch, mismatchAbout, mismatchOf, mismatchTitle, reloadLabel, type Surface } from "./compat";
import type { Host, Reply } from "./host";
import { usePoll } from "./ui";

const ASK_EVERY_MS = 60_000;

export function useMismatch(host: Host, active: boolean): Mismatch | undefined {
  const read = useMemo(() => statusApi(host).status, [host]);
  const [mismatch, setMismatch] = useState<Mismatch>();
  const ask = useCallback(
    () =>
      read().then(
        (r: Reply<Status>) => {
          if (r.status === 200 && r.body) setMismatch(mismatchOf(r.body));
        },
        () => {},
      ),
    [read],
  );
  useEffect(() => {
    if (active) void ask();
    else setMismatch(undefined);
  }, [active, ask]);
  usePoll(ask, ASK_EVERY_MS, active);
  return mismatch;
}

export function VersionNotice(props: { mismatch: Mismatch; surface: Surface; actions?: ComponentChildren }) {
  const { mismatch, surface } = props;
  const fallback =
    surface === "page" && mismatch.older === "client" ? (
      <Button size="small" onClick={() => location.reload()}>
        {reloadLabel()}
      </Button>
    ) : undefined;
  const actions = props.actions ?? fallback;
  return (
    <div
      class="notice version-notice"
      data-part="version-notice"
      data-tone="info"
      data-older={mismatch.older}
      role="status"
    >
      <p>
        <strong>{mismatchTitle(mismatch, surface)}</strong> {mismatchAbout(mismatch, surface)}
      </p>
      {actions && <div class="actions">{actions}</div>}
    </div>
  );
}
