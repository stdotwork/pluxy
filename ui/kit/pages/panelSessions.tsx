import { useState } from "preact/hooks";
import { problem } from "../api";
import { Button, StateChip } from "../base";
import { SettingRow } from "../parts";
import { usePrivacy } from "../privacy";
import { strings } from "../strings";
import { fullTime, whenText } from "../time";
import { Notice, useKit, useLoad, usePoll } from "../ui";
import { SettingGroup } from "./settingGroup";

const t = strings("panelSessions", {
  title: "Signed-in browsers",
  device: "{device} · {address}",
  current: "This browser",
  none: "No browsers signed in.",
  failed: "Failed sign-ins",
  ended: "Sign out",
  since: "Signed in {since} · Last active {last}",
  reason: "{reason} · {at}",
  about:
    "Browsers share one management key. Signing out ends that session. Replace the key if someone else knows it.",
});
type Browser = { device: string; address: string };
export interface PanelSessions {
  sessions: (Browser & { id: string; since: string; last_seen: string; current?: boolean; check?: string })[];
  failures: (Browser & { reason: string; at: string })[];
}

export function usePanelSessions() {
  const { host } = useKit();
  const load = useLoad("panelSessions", () => host.call<PanelSessions>("GET", "/panel/sessions"));
  usePoll(load.reload, 5000, !load.loading);
  return load;
}

export function BrowserSessions({ load }: { load: ReturnType<typeof usePanelSessions> }) {
  const { host, unauthorized } = useKit();
  const p = usePrivacy();
  const [error, setError] = useState<string>();
  const end = async (id: string, current?: boolean) => {
    if (current) return host.signOut();
    setError(undefined);
    const reply = await host.call("DELETE", `/panel/sessions/${encodeURIComponent(id)}`);
    if (reply.status === 401) return unauthorized();
    const why = problem(reply);
    if (why) return setError(why);
    load.reload();
  };
  const name = (s: Browser) => t("device", { device: s.device, address: p.id(s.address) });
  if (!load.data) return load.phase === "failed" ? <Notice tone="warn">{load.error}</Notice> : null;
  const { sessions, failures } = load.data;
  return (
    <SettingGroup title={t("title")} about={t("about")}>
      {error && <Notice tone="danger">{error}</Notice>}
      {!sessions.length && <div class="setting-piece">{t("none")}</div>}
      {sessions.map((s) => (
        <SettingRow
          key={s.id}
          name={name(s)}
          description={t("since", {
            since: fullTime(new Date(s.since)),
            last: whenText(s.last_seen) ?? "",
          })}
        >
          <div class="actions">
            {s.current && <StateChip tone="good">{t("current")}</StateChip>}
            <Button size="small" onClick={() => end(s.id, s.current)}>
              {t("ended")}
            </Button>
          </div>
        </SettingRow>
      ))}
      {!!failures.length && (
        <details class="setting-piece remote-peers">
          <summary>
            <span class="setting-name">{t("failed")}</span>
            <StateChip tone="warn">{String(failures.length)}</StateChip>
          </summary>
          {failures.map((f) => (
            <div key={f.at} class="setting-piece">
              <div class="setting-name">{name(f)}</div>
              <span class="setting-description">
                {t("reason", { reason: f.reason, at: fullTime(new Date(f.at)) })}
              </span>
            </div>
          ))}
        </details>
      )}
    </SettingGroup>
  );
}
