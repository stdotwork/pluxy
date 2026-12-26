import { useEffect, useMemo, useState } from "preact/hooks";
import { renderSVG } from "uqr";
import { problem } from "../api";
import type { NetworkMethod, NetworkStatus, TailscaleDetail } from "../api/network";
import type { CoreSettings } from "../api/settings";
import { Button, LinkButton, StateChip } from "../base";
import { splitHash } from "../nav";
import { usePrivacy } from "../privacy";
import { strings } from "../strings";
import { Notice, useKit } from "../ui";
import { CopyButton } from "./copyButton";
import type { CoreSettingsState } from "./coreSettings";
import type { PanelSessions } from "./panelSessions";
import { type Destination, type Path, reachStep } from "./reachGuide.rules";
import { SettingGroup } from "./settingGroup";
import { RestartCoreButton } from "./settingRows";

const t = strings("reachGuide", {
  title: "Use pluxy from…",
  phone: "My phone",
  computer: "Another computer",
  local: "Local network",
  tailscale: "Tailscale",
  panel: "Open the panel and manage accounts. You’ll need the management key.",
  tools: "Connect a coding tool with a client key from Tools. This won’t turn on remote management.",
  home: "Use the same Wi-Fi or wired network. This opens pluxy on all networks this computer joins.",
  tail: "From anywhere with Tailscale on both devices. Anyone your Tailscale rules allow can reach pluxy. The share stays on across restarts.",
  http: "HTTPS is off. Someone on the network could read your keys and requests. Only continue on a network you trust.",
  tunnel: "HTTPS is off. Tailscale still encrypts the connection, but your browser may block some features.",
  open: "Open network access",
  share: "Share through Tailscale",
  manage: "Allow remote sign-in",
  scope: "Anyone who can reach pluxy at any address can manage it with the management key.",
  already: "Remote sign-in is already on. Anyone with the management key can manage pluxy here.",
  checking: "Checking addresses…",
  restart: "Restart pluxy to apply the network change.",
  blocked: "No local address found. Connect this computer to your local network and refresh.",
  missing: "Install Tailscale on both devices and sign in to the same network.",
  download: "Get Tailscale",
  trouble: "Check Tailscale below and refresh.",
  scan: "Scan and sign in. This code contains no key. You’ll see the device here when it connects.",
  qr: "QR code for the panel address",
  private: "Turn off privacy mode to show the QR code.",
  use: "Use this server address and a client key from Tools. Send a request and look for it in Requests.",
  copy: "Copy address",
  other: "Try another address",
  help: "Can’t connect?",
  wifi: "Use the same network. Guest Wi-Fi can keep devices apart. On a phone, turn off mobile data for this check.",
  vpn: "Check both devices are online in the same Tailscale network and its rules allow this connection.",
  firewall: "Keep this computer awake and allow pluxy through its firewall on your private network.",
  closeHome: "To stop, switch off Open to other computers below.",
  closeTail: "To stop, switch off Share on your tailnet below.",
  closePanel: "To stop remote sign-ins on all networks, turn off Let other computers manage pluxy.",
  verified: "Remote sign-in confirmed",
  confirmed: "{device} connected",
  another: "Connect another phone",
  goHome: "Go to Overview",
});

function Code({ url }: { url: string }) {
  const src = useMemo(
    () => `data:image/svg+xml,${encodeURIComponent(renderSVG(url, { border: 4, ecc: "M" }))}`,
    [url],
  );
  return <img src={src} width={180} height={180} alt={t("qr")} />;
}

function newCheck() {
  return Array.from(crypto.getRandomValues(new Uint8Array(8)), (b) => b.toString(16).padStart(2, "0")).join(
    "",
  );
}

type Sessions = PanelSessions["sessions"];

function DestinationAddress({
  phone,
  origins,
  sessions,
}: {
  phone: boolean;
  origins: string[];
  sessions?: Sessions;
}) {
  const [chosen, setChosen] = useState(0);
  const p = usePrivacy();
  const origin = origins[chosen] ?? origins[0];
  const [round, setRound] = useState(0);
  const check = useMemo(newCheck, [origin, round, phone]);
  if (!origin) return null;
  const connected = phone && sessions?.find((s) => s.check === check && !s.current);
  if (connected)
    return (
      <div class="actions" role="status">
        <StateChip tone="good">{t("confirmed", { device: connected.device })}</StateChip>
        <span class="remote-address">{p.id(connected.address)}</span>
        <Button size="small" onClick={() => setRound(round + 1)}>
          {t("another")}
        </Button>
      </div>
    );
  const url = phone ? `${origin}/panel/#/settings/access?check=${check}` : origin;
  return (
    <>
      <span class="setting-name">{phone ? t("scan") : t("use")}</span>
      {phone && (p.on ? <span>{t("private")}</span> : <Code url={url} />)}
      <div class="network-identity">
        <span class="remote-address">{p.id(url)}</span>
        <CopyButton name={t("copy")} value={url} />
      </div>
      {origins.length > 1 && (
        <Button size="small" onClick={() => setChosen((chosen + 1) % origins.length)}>
          {t("other")}
        </Button>
      )}
    </>
  );
}

export function ReachGuide(props: {
  settings: CoreSettings;
  core: CoreSettingsState;
  sessions?: Sessions;
  network?: NetworkStatus;
  changed: (m?: NetworkMethod) => void;
}) {
  const { settings, network, core, changed } = props;
  const { api, unauthorized, host } = useKit();
  const [destination, setDestination] = useState<Destination>();
  const [path, setPath] = useState<Path>();
  const [error, setError] = useState<string>();
  const [busy, setBusy] = useState(false);
  const remote = settings.from_this_computer === false;
  useEffect(() => {
    if (!remote) return;
    const check = new URLSearchParams(splitHash(location.hash).query).get("check");
    if (!check || !/^[0-9a-f]{16}$/.test(check)) return;
    void host.call("POST", "/panel/sessions/current/confirm", { check });
  }, [remote, host]);
  if (remote)
    return (
      <SettingGroup>
        <div class="setting-piece network-identity">
          <StateChip tone="good">{t("verified")}</StateChip>
          <LinkButton href="#/home">{t("goHome")}</LinkButton>
        </div>
      </SettingGroup>
    );
  const method = network?.methods.find((m) => m.id === path);
  const step = destination && path ? reachStep(path, destination, settings, method) : undefined;
  const phone = destination === "phone";
  const home = path === "local";
  const issue =
    method?.share?.problem ?? method?.problem ?? method?.notes?.find((n) => n.code === "magic_dns_off");
  const http =
    step?.kind === "ready" || step?.kind === "manage"
      ? step.origins.some((a) => a.startsWith("http:"))
      : home
        ? !settings.tls.enable
        : (method?.detail as TailscaleDetail | undefined)?.https === false;
  const apply = async () => {
    if (busy || core.disabled || !step) return;
    setError(undefined);
    setBusy(true);
    try {
      if (step.kind === "share") {
        const result = await api.share("tailscale");
        if (result.status === 401) return unauthorized();
        const why = problem(result);
        const fix = result.error && "fix" in result.error ? result.error.fix : undefined;
        setError(why && typeof fix === "string" ? `${why} ${fix}` : why);
        changed(result.body);
      } else if (step.kind === "open" || step.kind === "manage") {
        const result =
          step.kind === "open"
            ? await core.change("listen", step.listen)
            : await core.change("management_allow_remote", true);
        setError(problem(result));
      }
    } finally {
      setBusy(false);
    }
  };
  return (
    <SettingGroup title={t("title")}>
      <div class="setting-piece reach-guide">
        <div class="actions">
          {(["phone", "computer"] as const).map((d) => (
            <Button
              key={d}
              disabled={busy}
              pressed={destination === d}
              icon={destination === d ? "check" : undefined}
              onClick={() => {
                setDestination(destination === d ? undefined : d);
                setError(undefined);
              }}
            >
              {t(d)}
            </Button>
          ))}
        </div>
        {destination && (
          <>
            <span class="setting-description">{t(destination === "phone" ? "panel" : "tools")}</span>
            <div class="actions">
              {(["local", "tailscale"] as const).map((p) => (
                <Button
                  key={p}
                  icon={path === p ? "check" : p === "local" ? "wifi" : "share"}
                  disabled={busy}
                  pressed={path === p}
                  onClick={() => {
                    setPath(p);
                    setError(undefined);
                  }}
                >
                  {t(p)}
                </Button>
              ))}
            </div>
          </>
        )}
        {step && (
          <>
            <span class="setting-description">{t(home ? "home" : "tail")}</span>
            {step.kind === "checking" && <span>{t("checking")}</span>}
            {step.kind === "restart" && (
              <>
                <span>{t("restart")}</span>
                <RestartCoreButton canRestart={settings.can_restart} reload={core.reload} />
              </>
            )}
            {step.kind === "blocked" &&
              (method?.state === "not_installed" ? (
                <>
                  <span>{t("missing")}</span>
                  <LinkButton href="https://tailscale.com/download" target="_blank" rel="noreferrer">
                    {t("download")}
                  </LinkButton>
                </>
              ) : (
                <Notice tone="warn">
                  {issue ? `${issue.message} ${issue.fix ?? ""}` : t(home ? "blocked" : "trouble")}
                </Notice>
              ))}
            {step.kind !== "blocked" && step.kind !== "checking" && step.kind !== "restart" && (
              <>
                {http && <Notice tone="warn">{t(home ? "http" : "tunnel")}</Notice>}
                {(step.kind === "open" || step.kind === "share") && settings.management_allow_remote && (
                  <span>{t("already")}</span>
                )}
                {step.kind === "manage" && <span>{t("scope")}</span>}
                {step.kind === "ready" ? (
                  <>
                    <DestinationAddress phone={phone} origins={step.origins} sessions={props.sessions} />
                    <details>
                      <summary>{t("help")}</summary>
                      {t(home ? "wifi" : "vpn")} {t("firewall")}
                    </details>
                  </>
                ) : (
                  <Button variant="primary" disabled={!!core.disabled || busy} onClick={apply}>
                    {t(step.kind)}
                  </Button>
                )}
                {step.kind !== "open" && step.kind !== "share" && (
                  <span class="setting-description">
                    {t(home ? "closeHome" : "closeTail")}{" "}
                    {phone && settings.management_allow_remote && t("closePanel")}
                  </span>
                )}
              </>
            )}
            {error && <Notice tone="danger">{error}</Notice>}
          </>
        )}
      </div>
    </SettingGroup>
  );
}
