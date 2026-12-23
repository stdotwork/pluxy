import { useState } from "preact/hooks";
import type { CoreSettings, StaleClient } from "../api/settings";
import { Button, StateChip } from "../base";
import { Icon } from "../icons";
import { isEveryHost, isLoopbackHost, programOrigin } from "../loopback";
import { SettingRow, useSetting } from "../parts";
import type { PageDef } from "../shell";
import { rich, strings } from "../strings";
import { List, Notice, PageHead, Switch, useKit } from "../ui";
import { accessWarning, movedOrigin, parseListen, type Reach, type Warning } from "./configAccess.rules";
import { CopyButton } from "./copyButton";
import { type ChangeSetting, CoreSettingsFrame, useCoreSettings } from "./coreSettings";
import { addressesAt, NetworkReachability, useNetwork } from "./remoteAccess";
import { SettingGroup } from "./settingGroup";
import { type Field, FieldRow, FieldRows, ListRow, useWarningDialog } from "./settingRows";

const t = strings("network", {
  title: "Network",
  listening: "Listening address",
  nextListen: "After restart",
  addressUnavailable: "No listening address reported",
  httpScheme: "HTTP",
  httpsScheme: "HTTPS",
  whoCanReach: "Who can reach pluxy",
  openToOthers: "Open to other computers",
  openToOthersAbout:
    "When on, pluxy listens for requests from other computers. They need a key from Tools. A firewall or your network settings may block the connection. When off, pluxy listens only on this computer.",
  listen: "Address and port",
  listenAbout:
    "Where pluxy waits for connections: an address and a port. 127.0.0.1:7589 lets only the computer pluxy runs on connect; 0.0.0.0:7589 lets any computer that can reach it connect.",
  listenPlaceholder: "0.0.0.0:7589",
  https: "HTTPS",
  usedAfterRestart: "Changes here are used the next time pluxy starts.",
  staleTitle: "These tools are not set up for {address}: {names}.",
  staleAction: "Update tools",
  staleUpdating: "Updating…",
  staleUpdated: "Updated {names}. Start each tool again if it is open.",
  staleManual: "Update these by hand in {tools}: {names}.",
  staleFailed: "Could not update {name}: {reason}",
  outsideReaders:
    "Programs pluxy cannot update itself, such as T3 Code on another computer, need the new address: {address}",
  outsideReadersNoAddress:
    "Programs pluxy cannot update itself, such as T3 Code on another computer, need the new address.",
  copyAddress: "Copy {address}",
  movedOrigin: "pluxy now answers at {next}. Open it there to carry on.",
  openNewOrigin: "Open {next}",
  useHttps: "Use HTTPS",
  useHttpsAbout:
    "Tools and browsers connect with https:// instead of http://. Needs a certificate and its key, as files on the computer pluxy runs on.",
  httpsHttpOnly:
    "This app reaches the pluxy it runs over http://, so HTTPS can be turned on only for a pluxy you connect to.",
  httpsNeedsFiles: "Set the certificate file and the key file first.",
  httpsFilesLocked:
    "Turn off Use HTTPS to change these files. pluxy checks the certificate and key together.",
  certFile: "Certificate file",
  certPlaceholder: "/etc/pluxy/cert.pem",
  keyFile: "Key file",
  keyPlaceholder: "/etc/pluxy/key.pem",
  addresses: "Addresses for other programs",
  addressesText:
    "Coding tools are set up in {tools}. Other programs take the base URL for the API they speak and a key from Tools.",
  tools: "Tools",
  speaks: "What it speaks",
  baseUrl: "Base URL",
  copy: "Copy",
  copyUrl: "Copy {url}",
  openai: "OpenAI API",
  claude: "Anthropic (Claude) API",
  gemini: "Gemini API",
  codexKey: "Codex with an API key",
  codexChatgpt: "Codex signed in with ChatGPT",
  noAddress: "This page cannot tell pluxy's address. Tools shows the address pluxy listens on.",
  goingOut: "Going out",
  proxy: "Outbound proxy",
  proxyAbout: "Send pluxy's requests to AI services through this proxy. Leave empty to connect directly.",
  proxyPlaceholder: "socks5://user:pass@host:1080",
  trustedProxies: "Trusted proxies",
  trustedProxiesAbout:
    "Only if pluxy sits behind another proxy, such as nginx or Caddy: the addresses whose forwarded client address pluxy believes. One address or range per line, such as 10.0.0.0/8.",
  cors: "Web pages that may call pluxy",
  corsAbout:
    "Only for a web app in a browser that calls pluxy's AI routes itself. One origin per line, such as https://app.example.com, or * for any page. The panel needs none.",
  corsPlaceholder: "https://app.example.com",
});

export interface ProgramAddress {
  id: string;
  name: string;
  url: string;
}

export function programAddresses(origin: string): ProgramAddress[] {
  return [
    { id: "openai", name: t("openai"), url: `${origin}/v1` },
    { id: "claude", name: t("claude"), url: origin },
    { id: "gemini", name: t("gemini"), url: origin },
    { id: "codex-key", name: t("codexKey"), url: `${origin}/v1` },
    { id: "codex-chatgpt", name: t("codexChatgpt"), url: `${origin}/backend-api/codex` },
  ];
}

const listenField = (): Field => ({
  key: "listen",
  kind: "text",
  name: t("listen"),
  about: t("listenAbout"),
  placeholder: t("listenPlaceholder"),
});

const proxyField = (): Field => ({
  key: "proxy_url",
  kind: "text",
  name: t("proxy"),
  about: t("proxyAbout"),
  placeholder: t("proxyPlaceholder"),
});

function httpsSwitchDisabled(settings: CoreSettings, httpOnly: boolean): string | undefined {
  const tls = settings.tls_after_restart ?? settings.tls;
  if (tls?.enable) return undefined;
  if (httpOnly) return t("httpsHttpOnly");
  if (!tls?.cert || !tls?.key) return t("httpsNeedsFiles");
  return undefined;
}

const httpsFields = (settings: CoreSettings, httpOnly: boolean): Field[] => {
  const tls = settings.tls_after_restart ?? settings.tls;
  const filesDisabled = tls?.enable ? t("httpsFilesLocked") : undefined;
  return [
    {
      key: "tls.enable",
      kind: "switch",
      name: t("useHttps"),
      about: t("useHttpsAbout"),
      disabled: httpsSwitchDisabled(settings, httpOnly),
    },
    {
      key: "tls.cert",
      kind: "text",
      name: t("certFile"),
      about: "",
      placeholder: t("certPlaceholder"),
      disabled: filesDisabled,
    },
    {
      key: "tls.key",
      kind: "text",
      name: t("keyFile"),
      about: "",
      placeholder: t("keyPlaceholder"),
      disabled: filesDisabled,
    },
  ];
};

const trustedProxiesField = (): Field => ({
  key: "trusted_proxies",
  kind: "list",
  name: t("trustedProxies"),
  about: t("trustedProxiesAbout"),
});

const corsField = (): Field => ({
  key: "cors.allowed_origins",
  kind: "list",
  name: t("cors"),
  about: t("corsAbout"),
  placeholder: t("corsPlaceholder"),
});

function OpenToOtherComputersRow(props: {
  settings: CoreSettings;
  disabled?: string;
  change: ChangeSetting;
  reach: Reach;
  ask: (warning: Warning) => Promise<boolean>;
}) {
  const saved = props.settings.listen_after_restart ?? props.settings.listen ?? "";
  const parsed = parseListen(saved);
  const open = parsed ? !isLoopbackHost(parsed.host) : false;
  const port = parsed?.port ?? 7589;
  const s = useSetting(open, (on: boolean) =>
    props.change("listen", `${on ? "0.0.0.0" : "127.0.0.1"}:${port}`),
  );
  const [, redraw] = useState(0);
  const toggle = async (on: boolean) => {
    const next = `${on ? "0.0.0.0" : "127.0.0.1"}:${port}`;
    const warning = accessWarning("listen", next, props.reach);
    if (warning && !(await props.ask(warning))) return redraw((n) => n + 1);
    void s.set(on);
  };
  return (
    <SettingRow
      name={t("openToOthers")}
      description={t("openToOthersAbout")}
      saving={s.saving}
      saved={s.saved}
      error={s.error}
      disabled={props.disabled}
    >
      <Switch label={t("openToOthers")} checked={s.value} onChange={(on) => void toggle(on)} />
    </SettingRow>
  );
}

export function StaleToolsNotice(props: {
  stale: readonly StaleClient[];
  address: string;
  onUpdated: () => void;
}) {
  const { api } = useKit();
  const [busy, setBusy] = useState(false);
  const [updated, setUpdated] = useState<string[]>([]);
  const [errors, setErrors] = useState<string[]>([]);
  const connectable = props.stale.filter((c) => c.can_connect);
  const manual = props.stale.filter((c) => !c.can_connect);
  if (props.stale.length === 0 && updated.length === 0 && errors.length === 0) return null;
  const updateAll = async () => {
    setBusy(true);
    setUpdated([]);
    setErrors([]);
    const done: string[] = [];
    const failed: string[] = [];
    for (const c of connectable) {
      const r = c.quota_source ? await api.connectQuotaSource(c.id) : await api.connectClient(c.id);
      if (r.status >= 200 && r.status < 300) {
        done.push(c.name);
      } else {
        failed.push(t("staleFailed", { name: c.name, reason: r.error?.message ?? `HTTP ${r.status}` }));
      }
    }
    setUpdated(done);
    setErrors(failed);
    setBusy(false);
    props.onUpdated();
  };
  return (
    <div class="network-stale">
      {props.stale.length > 0 && (
        <Notice tone="warn">
          <div class="network-stale-body">
            <span>
              {t("staleTitle", { address: props.address, names: props.stale.map((c) => c.name).join(", ") })}
            </span>
            {connectable.length > 0 && (
              <Button size="small" disabled={busy} onClick={() => void updateAll()}>
                {busy ? t("staleUpdating") : t("staleAction")}
              </Button>
            )}
          </div>
          {manual.length > 0 && (
            <p class="network-stale-manual">
              {rich(t("staleManual"), {
                tools: <a href="#/tools">{t("tools")}</a>,
                names: manual.map((c) => c.name).join(", "),
              })}
            </p>
          )}
        </Notice>
      )}
      {updated.length > 0 && <Notice tone="muted">{t("staleUpdated", { names: updated.join(", ") })}</Notice>}
      {errors.map((e) => (
        <Notice key={e} tone="danger">
          {e}
        </Notice>
      ))}
    </div>
  );
}

const everyAddress = (listen: string) => isEveryHost(parseListen(listen)?.host ?? "");

function OutsideReadersNotice(props: { addresses: readonly string[] }) {
  if (props.addresses.length === 0) return <Notice tone="muted">{t("outsideReadersNoAddress")}</Notice>;
  return (
    <Notice tone="muted">
      {rich(t("outsideReaders"), {
        address: props.addresses.map((address) => (
          <span key={address} class="network-outside-address">
            {address}
            <CopyButton value={address} name={t("copyAddress", { address })} />
          </span>
        )),
      })}
    </Notice>
  );
}

function ListeningCard(props: { settings: CoreSettings }) {
  const { listen, listen_after_restart: pending, tls } = props.settings;
  return (
    <SettingGroup title={t("listening")}>
      <div class="setting-piece network-listen">
        <span class="network-mark">
          <Icon name="server" size={22} />
        </span>
        <div class="network-listen-main">
          <strong>{listen || t("addressUnavailable")}</strong>
          {listen && tls && (
            <StateChip tone={tls.enable ? "good" : "muted"}>
              {tls.enable ? t("httpsScheme") : t("httpScheme")}
            </StateChip>
          )}
        </div>
        {listen && !everyAddress(listen) && (
          <CopyButton value={listen} name={t("copyAddress", { address: listen })} />
        )}
      </div>
      {pending && pending !== listen && (
        <div class="setting-piece network-listen-pending">
          <span class="setting-description">{t("nextListen")}</span>
          <span class="network-listen-value">{pending}</span>
        </div>
      )}
    </SettingGroup>
  );
}

export function NetworkPage() {
  const { host } = useKit();
  const state = useCoreSettings();
  const network = useNetwork();
  const [listenChanged, setListenChanged] = useState(false);
  const core = {
    ...state,
    change: async (key: string, value: unknown) => {
      const reply = await state.change(key, value);
      if (key === "listen" && reply.status >= 200 && reply.status < 300) {
        setListenChanged(true);
        network.reload();
      }
      return reply;
    },
  };
  const { ask, dialog } = useWarningDialog();
  return (
    <>
      <PageHead title={t("title")} />
      <CoreSettingsFrame state={core} search>
        {(settings) => {
          const reach: Reach = {
            fromThisComputer: settings.from_this_computer !== false,
            reachedAt: host.address,
            followsCore: host.features.has("followsCoreAddress"),
          };
          const warning = (key: string, value: unknown) => accessWarning(key, value, reach);
          const moved =
            !host.features.has("followsCoreAddress") && !settings.listen_after_restart
              ? movedOrigin(host.address, settings.listen)
              : undefined;
          const answersAt = programOrigin(moved ?? host.address);
          const listen = settings.listen_after_restart ?? settings.listen ?? "";
          return (
            <>
              {moved && (
                <Notice tone="warn">
                  {t("movedOrigin", { next: moved })}{" "}
                  <a href={`${moved}/panel/#/settings/network`}>{t("openNewOrigin", { next: moved })}</a>
                </Notice>
              )}
              {!moved && (
                <StaleToolsNotice
                  stale={settings.stale_clients ?? []}
                  address={settings.listen ?? ""}
                  onUpdated={core.reload}
                />
              )}
              {listenChanged && (
                <OutsideReadersNotice
                  addresses={everyAddress(listen) ? addressesAt(listen, network.data) : [listen]}
                />
              )}
              <div class="network-overview">
                <ListeningCard settings={settings} />
                <NetworkReachability load={network} />
              </div>
              <SettingGroup title={t("whoCanReach")}>
                <OpenToOtherComputersRow
                  settings={settings}
                  disabled={core.disabled}
                  change={core.change}
                  reach={reach}
                  ask={ask}
                />
                <FieldRow
                  field={listenField()}
                  settings={settings}
                  format={core.format}
                  disabled={core.disabled}
                  change={core.change}
                  reload={core.reload}
                  warning={warning}
                  ask={ask}
                />
              </SettingGroup>
              <SettingGroup title={t("https")} about={t("usedAfterRestart")}>
                <FieldRows
                  fields={httpsFields(settings, host.features.has("httpOnly"))}
                  settings={settings}
                  format={core.format}
                  disabled={core.disabled}
                  change={core.change}
                  reload={core.reload}
                  warning={warning}
                  ask={ask}
                />
              </SettingGroup>
              <SettingGroup
                title={t("addresses")}
                about={rich(t("addressesText"), { tools: <a href="#/tools">{t("tools")}</a> })}
              >
                {answersAt ? (
                  <List<ProgramAddress>
                    label={t("addresses")}
                    items={programAddresses(answersAt)}
                    id={(a) => a.id}
                    columns={[
                      { label: t("speaks"), value: (a) => a.name },
                      {
                        label: t("baseUrl"),
                        value: (a) => (
                          <span class="network-url mono" title={a.url}>
                            {a.url}
                          </span>
                        ),
                      },
                      {
                        label: t("copy"),
                        value: (a) => <CopyButton value={a.url} name={t("copyUrl", { url: a.url })} />,
                      },
                    ]}
                  />
                ) : (
                  <Notice tone="muted">{t("noAddress")}</Notice>
                )}
              </SettingGroup>
              <SettingGroup title={t("goingOut")}>
                <FieldRow
                  field={proxyField()}
                  settings={settings}
                  format={core.format}
                  disabled={core.disabled}
                  change={core.change}
                  reload={core.reload}
                  warning={warning}
                  ask={ask}
                />
                <ListRow
                  field={trustedProxiesField()}
                  settings={settings}
                  format={core.format}
                  disabled={core.disabled}
                  change={core.change}
                  reload={core.reload}
                />
                <ListRow
                  field={corsField()}
                  settings={settings}
                  format={core.format}
                  disabled={core.disabled}
                  change={core.change}
                  reload={core.reload}
                />
              </SettingGroup>
              {dialog}
            </>
          );
        }}
      </CoreSettingsFrame>
    </>
  );
}

export const networkPage = (): PageDef => ({
  id: "network",
  title: t("title"),
  render: () => <NetworkPage />,
});
