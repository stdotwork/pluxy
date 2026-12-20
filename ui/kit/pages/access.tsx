import { useContext, useEffect, useMemo, useRef, useState } from "preact/hooks";
import { type ClientKey, problem, type UsageEvent, type UsageEventsReply } from "../api";
import type { ConfigDocument } from "../api/config";
import { Button, Group, GroupRow, SkeletonRows, StateChip } from "../base";
import type { Tagged } from "../host";
import { Icon } from "../icons";
import { matchesSearch, SettingRow, SettingsSearchContext } from "../parts";
import { usePrivacy } from "../privacy";
import type { PageDef } from "../shell";
import { strings } from "../strings";
import { parseTime, when } from "../time";
import { ConfirmButton, type Loaded, Notice, PageHead, useCoreEvents, useKit, useLoad, usePoll } from "../ui";
import { accessWarning } from "./configAccess.rules";
import { ManagementKey, useReplaceKey } from "./configKeys";
import { CoreSettingsFrame, useCoreSettings } from "./coreSettings";
import { SettingGroup } from "./settingGroup";
import { type Field, LinkRow, SwitchRow, useWarningDialog } from "./settingRows";
import { sendOnVersion } from "./settingsWrite.rules";

const t = strings("access", {
  title: "Keys & access",
  codingTools: "Coding tools",
  clientKeys: "Keys for coding tools",
  clientKeysAboutCount: {
    one: "{count} key. Each coding tool you connect gets its own key; they are made and removed in Tools. You can also revoke a key here.",
    other:
      "{count} keys. Each coding tool you connect gets its own key; they are made and removed in Tools. You can also revoke a key here.",
  },
  clientKeysAbout:
    "Each coding tool you connect gets its own key; they are made and removed in Tools. You can also revoke a key here.",
  openTools: "Open Tools",
  fromHome: "From your home",
  homeKey: "A key of your home: it works here too. Change or remove it on your home.",
  ownKeys: "Keys on this core",
  loadingKeys: "Reading keys",
  keysFailed: "Could not read keys.",
  retry: "Try again",
  lastUse: "Last recorded use",
  loadingUse: "Checking recent use…",
  noUse: "No use in recent requests",
  usageUnknown: "Recent use unavailable",
  usageScope: "Based on requests retained by this core.",
  copy: "Copy key",
  copyNamed: "Copy key for {name}",
  copied: "Copied",
  copyFailed: "Could not copy the key. You can open Tools to view it.",
  revoke: "Revoke key",
  confirmRevoke: "Yes, revoke key",
  revokeNamed: "Revoke key for {name}",
  revokeQuestion: "Revoke the key for {name}? Tools using it will lose access immediately.",
  revoked: "Key revoked",
  revokeFailed: "Could not revoke the key.",
  changed: "The key list changed. Check the updated list and try again.",
  lastKey: "Add another key before revoking this one.",
  managing: "Managing pluxy",
  remote: "Let other computers manage pluxy",
  remoteAbout:
    "When on, you can use the management key to manage pluxy from any computer that can reach it. When off, only the computer pluxy runs on can. Takes effect at once.",
});

const remoteField = (): Field => ({
  key: "management_allow_remote",
  kind: "switch",
  name: t("remote"),
  about: t("remoteAbout"),
});

const managementKeyFile: Record<ConfigDocument["format"], string> = {
  json: "management_key",
  yaml: "management.secret-key",
};

const RECENT_REQUESTS = 200;

function recentUses(events: UsageEvent[]) {
  const used = new Map<string, Date>();
  for (const event of events) {
    if (!event.key_id) continue;
    const at = parseTime(event.timestamp);
    if (at && at.getTime() > (used.get(event.key_id)?.getTime() ?? -Infinity)) used.set(event.key_id, at);
  }
  return used;
}

type KeyList = Loaded<Tagged<{ keys: ClientKey[] }>>;

type UsageState = "loading" | "unavailable" | "ready";

const emptyUse = {
  loading: "loadingUse",
  unavailable: "usageUnknown",
  ready: "noUse",
} as const;

function usageStatus(usage: Loaded<UsageEventsReply>): UsageState {
  if (usage.phase === "loading") return "loading";
  return usage.phase === "ready" && usage.data && usage.data.enabled !== false ? "ready" : "unavailable";
}

function OlderUse(props: { id: string }) {
  const { api } = useKit();
  const usage = useLoad(() => api.usageEventsBefore({ key_id: props.id }, 0, 1));
  return <UsageTime at={parseTime(usage.data?.events?.[0]?.timestamp)} state={usageStatus(usage)} />;
}

function LastUse(props: { at?: Date; state: UsageState; older?: string }) {
  if (!props.at && props.older && props.state === "ready") return <OlderUse id={props.older} />;
  return <UsageTime at={props.at} state={props.state} />;
}

function UsageTime(props: { at?: Date; state: UsageState }) {
  return (
    <span class="access-key-use" title={t("usageScope")}>
      {props.at ? (
        <>
          {t("lastUse")} {when(props.at.toISOString())}
        </>
      ) : (
        t(emptyUse[props.state])
      )}
    </span>
  );
}

function LocalKey(props: {
  item: ClientKey;
  name: string;
  used?: Date;
  usageState: UsageState;
  more: boolean;
  only: boolean;
  etag?: string;
  disabled?: string;
  reload: () => void;
}) {
  const { api, unauthorized, toasts } = useKit();
  const p = usePrivacy();
  const [revoking, setRevoking] = useState(false);
  const [copyState, setCopyState] = useState<"copied" | "failed">();
  const [failure, setFailure] = useState<string>();
  const live = useRef(true);
  useEffect(
    () => () => {
      live.current = false;
    },
    [],
  );
  const key = props.item;
  const copy = async () => {
    setCopyState(undefined);
    const reply = await api.revealClientKey(key.id);
    if (!live.current) return;
    if (reply.status === 401) return unauthorized();
    if (reply.status === 404) props.reload();
    if (!reply.body?.value || problem(reply)) return setCopyState("failed");
    try {
      await navigator.clipboard.writeText(reply.body.value);
      if (live.current) setCopyState("copied");
    } catch {
      if (live.current) setCopyState("failed");
    }
  };
  const revoke = async () => {
    if (props.only || props.disabled || revoking) return;
    setFailure(undefined);
    setRevoking(true);
    const result = await sendOnVersion({
      etag: props.etag,
      send: (match) => api.deleteClientKey(key.id, match),
      reread: async () => {
        const r = await api.clientKeys();
        if (!r.body) return undefined;
        const fresh = r.body.keys.find((k) => k.id === key.id);
        return {
          etag: r.body.etag,
          unchanged:
            fresh === undefined ||
            (fresh.source === key.source && fresh.masked === key.masked && fresh.label === key.label),
        };
      },
    });
    if (!live.current) return;
    setRevoking(false);
    if (result.kind === "changed" || result.reply.status === 412) {
      setFailure(t("changed"));
      return props.reload();
    }
    const { reply } = result;
    if (reply.status === 401) return unauthorized();
    if (reply.status === 404) return props.reload();
    const why = problem(reply);
    if (why) {
      setFailure(p.text(why) || t("revokeFailed"));
      if (reply.status === 409) props.reload();
      return;
    }
    toasts?.show({ kind: "note", tone: "good", title: t("revoked") });
    props.reload();
  };
  return (
    <GroupRow
      title={props.name === key.masked ? <code>{key.masked}</code> : props.name}
      lead={
        <span class="access-key-tile">
          <Icon name="key" />
        </span>
      }
      sub={
        <>
          {props.name !== key.masked && key.masked && <code>{key.masked}</code>}
          <LastUse at={props.used} state={props.usageState} older={props.more ? key.id : undefined} />
          {props.only && <span class="access-key-use">{t("lastKey")}</span>}
          {copyState && (
            <span class="access-key-use" role="status">
              {t(copyState === "copied" ? "copied" : "copyFailed")}
            </span>
          )}
          {failure && <span role="alert">{failure}</span>}
        </>
      }
      end={
        <>
          <Button
            size="small"
            icon="copy"
            label={t("copyNamed", { name: props.name })}
            onClick={copy}
            disabled={revoking}
          >
            {t("copy")}
          </Button>
          <ConfirmButton
            variant="danger"
            label={t("revokeNamed", { name: props.name })}
            question={t("revokeQuestion", { name: props.name })}
            confirmLabel={t("confirmRevoke")}
            onConfirm={revoke}
            disabled={props.only || !!props.disabled}
          >
            {t("revoke")}
          </ConfirmButton>
        </>
      }
    />
  );
}

function LocalKeys(props: {
  list: KeyList;
  disabled?: string;
  used: ReadonlyMap<string, Date>;
  usageState: UsageState;
  more: boolean;
}) {
  const p = usePrivacy();
  const query = useContext(SettingsSearchContext);
  const own = props.list.data?.keys.filter((key) => key.source !== "home") ?? [];
  const visible = own.flatMap((item) => {
    const label = item.label?.trim();
    const name = label ? p.id(label) : item.masked;
    return matchesSearch(query, name, item.masked, t("clientKeys")) ? [{ item, name }] : [];
  });
  if (!query && props.list.phase === "loading")
    return (
      <div class="access-key-list">
        <SkeletonRows rows={2} label={t("loadingKeys")} />
      </div>
    );
  return (
    <>
      {!query && props.list.phase === "failed" && (
        <Notice tone="danger">
          {t("keysFailed")} <Button onClick={props.list.reload}>{t("retry")}</Button>
        </Notice>
      )}
      {visible.length > 0 && (
        <div class="access-key-list">
          <Group label={t("ownKeys")}>
            {visible.map(({ item, name }) => (
              <LocalKey
                key={item.id}
                item={item}
                name={name}
                used={props.used.get(item.id)}
                usageState={props.usageState}
                more={props.more}
                etag={props.list.data?.etag}
                only={own.length === 1}
                disabled={props.disabled ?? (props.list.phase === "failed" ? t("keysFailed") : undefined)}
                reload={props.list.reload}
              />
            ))}
          </Group>
        </div>
      )}
    </>
  );
}

export function AccessPage() {
  const { api, host } = useKit();
  const core = useCoreSettings();
  const clientKeys = useLoad(api.clientKeys);
  const usage = useLoad(() => api.usageEventsBefore({}, 0, RECENT_REQUESTS));
  const used = useMemo(() => recentUses(usage.data?.events ?? []), [usage.data]);
  const usageState = usageStatus(usage);
  usePoll(usage.reload, 60_000, !usage.loading);
  useCoreEvents(["link.changed"], clientKeys.reload);
  const { ask, dialog } = useWarningDialog();
  const keys = useReplaceKey({ replaced: core.refreshFile, refused: core.refused });
  const left = useRef(keys.left);
  left.current = keys.left;
  useEffect(() => () => left.current(), []);
  const p = usePrivacy();
  const homeKeys = clientKeys.data?.keys.filter((k) => k.source === "home") ?? [];
  const keyCount = clientKeys.data && clientKeys.data.keys.length - homeKeys.length;
  const clientKeysAbout =
    keyCount !== undefined ? t("clientKeysAboutCount", { count: keyCount }) : t("clientKeysAbout");

  return (
    <>
      <PageHead title={t("title")} />
      <CoreSettingsFrame state={core} class="access-settings" search>
        {(settings) => {
          const reach = {
            fromThisComputer: settings.from_this_computer !== false,
            reachedAt: host.address,
          };
          const warning = (key: string, value: unknown) => accessWarning(key, value, reach);
          return (
            <>
              <SettingGroup title={t("codingTools")}>
                <LinkRow
                  name={t("clientKeys")}
                  about={clientKeysAbout}
                  label={t("openTools")}
                  href="#/tools"
                />
                <LocalKeys
                  list={clientKeys}
                  disabled={core.disabled}
                  used={used}
                  usageState={usageState}
                  more={!!usage.data?.more}
                />
                {homeKeys.map((k) => (
                  <SettingRow
                    key={k.id}
                    name={k.label?.trim() ? p.id(k.label.trim()) : k.masked}
                    description={t("homeKey")}
                    note={k.label?.trim() ? k.masked : undefined}
                  >
                    <span class="access-home-key-state">
                      <StateChip tone="info">{t("fromHome")}</StateChip>
                      <LastUse
                        at={used.get(k.id)}
                        state={usageState}
                        older={usage.data?.more ? k.id : undefined}
                      />
                    </span>
                  </SettingRow>
                ))}
              </SettingGroup>
              <SettingGroup title={t("managing")}>
                <SwitchRow
                  field={remoteField()}
                  settings={settings}
                  format={core.format}
                  disabled={core.disabled}
                  change={core.change}
                  warning={warning}
                  ask={ask}
                />
                <ManagementKey
                  state={keys}
                  configKey={core.format && managementKeyFile[core.format]}
                  disabled={core.disabled}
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

export const accessPage = (): PageDef => ({
  id: "access",
  title: t("title"),
  render: () => <AccessPage />,
});
