import { useEffect, useState } from "preact/hooks";
import type { Mismatch } from "../../ui/kit/compat";
import { strings } from "../../ui/kit/strings";
import { Button } from "../../ui/kit/ui";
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

function UpdatePluxy(props: { connection: Connection }) {
  const [offer, setOffer] = useState<string>();
  const [asked, setAsked] = useState(false);
  const [failed, setFailed] = useState<string>();
  const running = props.connection.core?.version;
  useEffect(() => {
    let live = true;
    coreVersions().then(
      (v) => live && setOffer(newerOffer(v, running)),
      () => {},
    );
    return () => {
      live = false;
    };
  }, [running]);
  if (offer === undefined) return <Button onClick={goToUpdates}>{t("seeUpdates")}</Button>;
  return (
    <>
      <Button
        variant="primary"
        disabled={asked}
        onClick={async () => {
          setFailed(undefined);
          setAsked(true);
          try {
            await coreInstall(offer);
          } catch (e) {
            setAsked(false);
            setFailed(t("failed", { reason: String(e) }));
          }
        }}
      >
        {t("updatePluxy", { version: offer })}
      </Button>
      {asked && <span class="muted">{t("waiting")}</span>}
      {failed && <span class="muted">{failed}</span>}
    </>
  );
}

export function VersionActions(props: { connection: Connection; mismatch: Mismatch }) {
  const c = props.connection;
  if (props.mismatch.older === "client") return <Button onClick={goToUpdates}>{t("updateApp")}</Button>;
  if (c.mode === "managed") return <UpdatePluxy connection={c} />;
  if (c.mode === "remote" && c.target)
    return <span class="muted">{t("remote", { host: new URL(c.target).host })}</span>;
  return <span class="muted">{t("own")}</span>;
}
