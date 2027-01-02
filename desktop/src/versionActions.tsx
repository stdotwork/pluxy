import { useEffect, useState } from "preact/hooks";
import type { Mismatch } from "../../ui/kit/compat";
import { usePrivacy } from "../../ui/kit/privacy";
import { strings } from "../../ui/kit/strings";
import { Button } from "../../ui/kit/ui";
import { hostOf } from "./connectionCopy";
import { type Connection, coreInstall, coreVersions, type Versions } from "./host";

export const UPDATES = "#/settings/updates/app";

const t = strings("versionActions", {
  updateApp: "Update the app",
  updatePluxy: "Update pluxy to {version}",
  seeUpdates: "See Updates",
  waiting: "Answer the confirmation window pluxy opened.",
  remote: "pluxy runs on {host}. Update it there.",
  own: "This pluxy is not run by the app. Update it where you installed it.",
  failed: "Could not start the update: {reason}",
  cancelled: "Update cancelled.",
  updateFailed: "Update failed.",
  updateFailedReason: "Update failed: {reason}",
});

function parts(version: string): number[] {
  return (/^v?(\d+(?:\.\d+)*)/.exec(version)?.[1] ?? "").split(".").map(Number);
}

export function compareVersions(a: string, b: string): number {
  const x = parts(a);
  const y = parts(b);
  for (let i = 0; i < Math.max(x.length, y.length); i++) {
    const d = (x[i] ?? 0) - (y[i] ?? 0);
    if (d !== 0) return d;
  }
  return 0;
}

export function newerOffer(v: Versions, running: string | undefined): string | undefined {
  const installed = new Set(v.installed.map((i) => i.id));
  return v.available
    .map((a) => a.version)
    .filter((version) => !installed.has(version) && (!running || compareVersions(version, running) > 0))
    .sort(compareVersions)
    .at(-1);
}

const goToUpdates = () => {
  location.hash = UPDATES;
};

type Update = { kind: "waiting"; version: string; seq: number } | { kind: "message"; text: string };

function settleUpdate(update: Update | undefined, outcome: Versions["outcome"]): Update | undefined {
  if (
    update?.kind !== "waiting" ||
    outcome?.action !== "install" ||
    outcome.version !== update.version ||
    outcome.seq <= update.seq
  )
    return update;
  if (outcome.result === "done") return undefined;
  if (outcome.result === "cancelled") return { kind: "message", text: t("cancelled") };
  return {
    kind: "message",
    text: outcome.detail ? t("updateFailedReason", { reason: outcome.detail }) : t("updateFailed"),
  };
}

function UpdatePluxy(props: { connection: Connection }) {
  const [versions, setVersions] = useState<Versions>();
  const [update, setUpdate] = useState<Update>();
  useEffect(() => {
    let live = true;
    coreVersions().then(
      (v) => {
        if (!live) return;
        setVersions(v);
        setUpdate((current) => settleUpdate(current, v.outcome));
      },
      () => {},
    );
    return () => {
      live = false;
    };
  }, [props.connection]);
  const asked = update?.kind === "waiting";
  const offer = asked ? update.version : versions && newerOffer(versions, props.connection.core?.version);
  return (
    <>
      {offer === undefined ? (
        <Button onClick={goToUpdates}>{t("seeUpdates")}</Button>
      ) : (
        <Button
          variant="primary"
          disabled={asked}
          onClick={async () => {
            setUpdate({ kind: "waiting", version: offer, seq: versions?.outcome?.seq ?? 0 });
            try {
              await coreInstall(offer);
            } catch (e) {
              setUpdate({ kind: "message", text: t("failed", { reason: String(e) }) });
            }
          }}
        >
          {t("updatePluxy", { version: offer })}
        </Button>
      )}
      {update && <span class="muted">{asked ? t("waiting") : update.text}</span>}
    </>
  );
}

export function VersionActions(props: { connection: Connection; mismatch: Mismatch }) {
  const c = props.connection;
  const host = hostOf(c.target, usePrivacy());
  if (props.mismatch.older === "client") return <Button onClick={goToUpdates}>{t("updateApp")}</Button>;
  if (c.mode === "managed") return <UpdatePluxy connection={c} />;
  if (c.mode === "remote" && host) return <span class="muted">{t("remote", { host })}</span>;
  return <span class="muted">{t("own")}</span>;
}
