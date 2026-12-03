import type { ComponentChildren } from "preact";
import { useEffect, useState } from "preact/hooks";
import type { Reply } from "../../ui/kit/host";
import { strings } from "../../ui/kit/strings";
import { Button, Notice } from "../../ui/kit/ui";
import { answeredNo, sentence } from "./clientPage";
import { type DeviceCatalog, type DeviceTrust, device } from "./device";
import { plainReply, useShown } from "./toolWords";

const t = strings("toolRows", {
  connect: "Connect",
  gettingReady: "Getting {tool} ready…",
  answer: "Answer the confirmation window to go on.",
  readyFailed: "Could not get {tool} ready. {reason}",
  checking: "Checking…",
  settingUp: "Setting up pluxy.",
  backToSetup: "Back to setup",
});

export type AddonStep = "install" | "enable";

interface AddonStatus {
  working?: AddonStep;
  failed?: { step: AddonStep; reason: string };
}

const statuses = new Map<string, AddonStatus>();
const watchers = new Set<() => void>();

function setStatus(pkg: string, status?: AddonStatus) {
  if (status) statuses.set(pkg, status);
  else statuses.delete(pkg);
  for (const watch of [...watchers]) watch();
}

function useAddonStatus(pkg: string): AddonStatus {
  const [, again] = useState(0);
  useEffect(() => {
    const watch = () => again((n) => n + 1);
    watchers.add(watch);
    return () => {
      watchers.delete(watch);
    };
  }, []);
  return statuses.get(pkg) ?? {};
}

export async function runAddon(
  pkg: string,
  step: AddonStep,
  call: () => Promise<Reply<DeviceCatalog>>,
  changed: () => void,
): Promise<DeviceCatalog | undefined> {
  if (statuses.get(pkg)?.working) return undefined;
  setStatus(pkg, { working: step });
  let reply: Reply<DeviceCatalog>;
  try {
    reply = plainReply(await call());
  } catch (e) {
    reply = { status: 0, error: { code: "native", message: String(e) } };
  }
  const message = reply.error?.message;
  if (message === undefined || answeredNo(message)) setStatus(pkg);
  else setStatus(pkg, { failed: { step, reason: message } });
  changed();
  return message === undefined ? reply.body : undefined;
}

export async function setUpAddon(
  pkg: string,
  step: AddonStep,
  install: () => Promise<Reply<DeviceCatalog>>,
  changed: () => void,
  opens?: () => void,
) {
  const on = (c?: DeviceCatalog) =>
    c?.packages.some((p) => p.id === pkg && p.enabled && p.authorized) === true;
  if (step === "install") {
    const after = await runAddon(pkg, "install", install, changed);
    if (!after?.packages.some((p) => p.id === pkg)) return;
    if (on(after)) {
      opens?.();
      return;
    }
  }
  if (on(await runAddon(pkg, "enable", () => device.setEnabled(pkg, true), changed))) opens?.();
}

export const addonStatus = (pkg: string): AddonStatus => statuses.get(pkg) ?? {};

export function AddonAction(props: {
  tool: string;
  name?: string;
  pkg: string;
  step: AddonStep;
  registry?: string;
  version?: string;
  trust?: DeviceTrust;
  primary?: boolean;
  changed: () => void;
  opens?: () => void;
}) {
  const status = useAddonStatus(props.pkg);
  const shown = useShown();
  const working = status.working;
  const toolName = props.name ?? props.tool;
  const label = working ? t("gettingReady", { tool: toolName }) : t("connect");
  const press = () => {
    void setUpAddon(
      props.pkg,
      props.step,
      () => device.install(props.registry ?? "", props.pkg, props.version),
      props.changed,
      props.opens,
    );
  };
  const failed = status.failed?.reason;
  return (
    <>
      <span
        class="addon-action"
        data-part="addon-action"
        data-row={props.tool}
        data-package={props.pkg}
        data-step={props.step}
      >
        <Button
          variant={props.primary ? "primary" : "quiet"}
          busy={!!working}
          disabled={!!working}
          onClick={press}
        >
          {label}
        </Button>
      </span>
      {working === "enable" && props.trust !== "bundled" && (
        <span class="addon-note muted" data-part="addon-note" role="status">
          {t("answer")}
        </span>
      )}
      {failed !== undefined && !working && (
        <span class="addon-note" data-part="addon-note" data-tone="danger" role="alert">
          {t("readyFailed", {
            tool: toolName,
            reason: sentence(shown.text(failed)),
          })}
        </span>
      )}
    </>
  );
}

export const Checking = () => (
  <span class="muted addon-checking" data-part="addon-checking">
    {t("checking")}
  </span>
);

let fromSetup = false;

export const openedFromSetup = () => {
  fromSetup = true;
};

export const leftSetup = () => {
  fromSetup = false;
};

export const cameFromSetup = () => fromSetup;

export function SetupReturn(): ComponentChildren {
  const [from] = useState(cameFromSetup);
  useEffect(() => {
    const onHash = () => {
      if (location.hash.replace(/^#\/?/, "") === "setup") leftSetup();
    };
    window.addEventListener("hashchange", onHash);
    return () => {
      window.removeEventListener("hashchange", onHash);
      leftSetup();
    };
  }, []);
  if (!from) return null;
  return (
    <div data-part="setup-return">
      <Notice tone="muted">
        {t("settingUp")} <a href="#/setup">{t("backToSetup")}</a>
      </Notice>
    </div>
  );
}
