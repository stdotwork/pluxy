import type { ComponentChildren } from "preact";
import type { SetupClient } from "../api";
import { Button } from "../base";
import { Icon } from "../icons";
import { ProviderMark, providerName } from "../parts";
import { strings } from "../strings";
import { Notice } from "../ui";
import type { SetupOptions } from "./setup";
import { cpaFound, onComputer } from "./setup.helpers";
import { addressWords } from "./setupImport";
import { type SetupNav, StepScreen, useSetupState } from "./setupStep";
import { ToolMark } from "./tools";

const t = strings("setupFound", {
  title: "Here is what pluxy found",
  lead: "pluxy looked for coding tools and AI sign-ins on this computer, so it can suggest what fits.",
  leadThere:
    "pluxy looked for coding tools and AI sign-ins on the computer it runs on, so it can suggest what fits.",
  looking: "Looking at this computer…",
  lookingThere: "Looking at the computer pluxy runs on…",
  tools: "Coding tools",
  signIns: "Signed in",
  proxy: "Another AI proxy",
  version: "version {version}",
  signedIn: "Signed in to {provider}",
  usesPluxy: "Uses pluxy",
  cpa: "CLIProxyAPI",
  cpaRunning: {
    one: "{count} account, running at {address}",
    other: "{count} accounts, running at {address}",
  },
  cpaStopped: { one: "{count} account, not running", other: "{count} accounts, not running" },
  cpaSwitched: "pluxy answers in its place, at {address}",
  nothing:
    "Nothing found: no coding tools and no sign-ins. That is fine: next you pick the AI accounts you use.",
  nothingThere:
    "Nothing found on the computer pluxy runs on: no coding tools and no sign-ins. That is fine: next you pick the AI accounts you use.",
  failed: "Could not look: {error}.",
  lookAgain: "Look again",
});

function Row(props: {
  mark: ComponentChildren;
  title: string;
  detail?: string;
  state?: ComponentChildren;
  on?: boolean;
}) {
  return (
    <li class="setup-found-row" data-part="setup-found-row" data-on={props.on ? "" : undefined}>
      <span class="setup-found-mark">{props.mark}</span>
      <span class="setup-found-text">
        <span class="setup-found-title">{props.title}</span>
        {props.detail && <span class="setup-found-detail">{props.detail}</span>}
      </span>
      {props.state && <span class="setup-found-state">{props.state}</span>}
    </li>
  );
}

function Group(props: { title: string; count: number; children: ComponentChildren }) {
  return (
    <section class="setup-found-group">
      <h3>
        {props.title}
        <span class="setup-found-count" aria-hidden="true">
          {props.count}
        </span>
      </h3>
      <ul>{props.children}</ul>
    </section>
  );
}

export function FoundStep(props: { nav: SetupNav; options?: SetupOptions }) {
  const s = useSetupState();
  const { setup, remote, tools } = s;
  const scanning = setup.scanning || tools.scanBusy;
  const looked = setup.scanned_at !== undefined;
  const installed = setup.found.clients.filter((c) => c.installed);
  const signIns = setup.found.sign_ins;
  const toolSignIn = (client: SetupClient) => signIns.find((s) => s.from === client.id);
  const loose = signIns.filter((s) => !installed.some((c) => c.id === s.from));
  const cpa = cpaFound(setup);
  const nothing = looked && !scanning && installed.length === 0 && signIns.length === 0 && !cpa;
  return (
    <StepScreen
      step="found"
      title={t("title")}
      lead={remote ? t("leadThere") : t("lead")}
      nav={props.nav}
      hero={{ busy: scanning }}
      extra={
        <Button
          size="small"
          onClick={async () => {
            await tools.scan();
            props.options?.onRefresh?.();
          }}
          disabled={scanning}
          icon="refresh"
        >
          {t("lookAgain")}
        </Button>
      }
    >
      {scanning && (
        <div class="setup-looking" role="status">
          <span class="setup-looking-text">{remote ? t("lookingThere") : t("looking")}</span>
          <span class="setup-looking-bar" aria-hidden="true">
            <span />
          </span>
          <span class="setup-looking-ghosts" aria-hidden="true">
            <span />
            <span />
          </span>
        </div>
      )}
      {!scanning && tools.scanError && (
        <Notice tone="danger">{t("failed", { error: tools.scanError.replace(/\.$/, "") })}</Notice>
      )}
      {nothing && (
        <div class="setup-empty">
          <span class="setup-empty-icon" aria-hidden="true">
            <Icon name="search" size={18} />
          </span>
          <p>{remote ? t("nothingThere") : t("nothing")}</p>
        </div>
      )}
      {installed.length > 0 && (
        <Group title={t("tools")} count={installed.length}>
          {installed.map((client) => {
            const signIn = toolSignIn(client);
            return (
              <Row
                key={client.id}
                on={client.state === "configured" || !!signIn}
                mark={<ToolMark id={client.id} name={client.name} size="large" />}
                title={client.name}
                detail={client.version ? t("version", { version: client.version }) : undefined}
                state={
                  client.state === "configured" ? (
                    <span class="setup-chip" data-tone="ok">
                      <Icon name="check" size={12} />
                      {t("usesPluxy")}
                    </span>
                  ) : signIn ? (
                    <span class="setup-chip" data-tone="ok">
                      <ProviderMark extension={signIn.provider} size="small" />
                      {t("signedIn", { provider: providerName(signIn.provider) })}
                    </span>
                  ) : undefined
                }
              />
            );
          })}
        </Group>
      )}
      {loose.length > 0 && (
        <Group title={t("signIns")} count={loose.length}>
          {loose.map((signIn) => (
            <Row
              key={`${signIn.provider}/${signIn.from}`}
              on
              mark={
                <span class="setup-mark-tile">
                  <ProviderMark extension={signIn.provider} size="medium" />
                </span>
              }
              title={providerName(signIn.provider)}
              detail={onComputer(signIn.label, remote)}
            />
          ))}
        </Group>
      )}
      {cpa && (
        <Group title={t("proxy")} count={1}>
          <Row
            on={!!cpa.switched || !!cpa.running}
            mark={
              <span class="setup-mark-tile setup-found-glyph" aria-hidden="true">
                <Icon name="routing" size={18} />
              </span>
            }
            title={t("cpa")}
            detail={
              cpa.switched
                ? t("cpaSwitched", { address: addressWords(cpa.switched.address) })
                : cpa.running && cpa.address
                  ? t("cpaRunning", { count: cpa.accounts, address: addressWords(cpa.address) })
                  : t("cpaStopped", { count: cpa.accounts })
            }
          />
        </Group>
      )}
    </StepScreen>
  );
}
