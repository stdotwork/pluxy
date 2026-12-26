import { useState } from "preact/hooks";
import type { NetworkStatus } from "../api/network";
import type { CoreSettings, StaleClient } from "../api/settings";
import { Button } from "../base";
import { isEveryHost } from "../loopback";
import { rich, strings } from "../strings";
import { Notice, useKit } from "../ui";
import { movedOrigin, parseListen } from "./configAccess.rules";
import { CopyButton } from "./copyButton";
import type { CoreSettingsState } from "./coreSettings";
import { addressesAt } from "./network.helpers";

const t = strings("listenNotices", {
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
  tools: "Tools",
});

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

export function useListenChange(state: CoreSettingsState, changed: () => void) {
  const [listenChanged, setListenChanged] = useState(false);
  const core: CoreSettingsState = {
    ...state,
    change: async (key, value) => {
      const reply = await state.change(key, value);
      if (key === "listen" && reply.status >= 200 && reply.status < 300) {
        setListenChanged(true);
        changed();
      }
      return reply;
    },
  };
  return { core, listenChanged };
}

export function ListenNotices(props: {
  settings: CoreSettings;
  network?: NetworkStatus;
  listenChanged: boolean;
  address: string;
  reload: () => void;
}) {
  const { host } = useKit();
  const { settings } = props;
  const moved =
    !host.features.has("followsCoreAddress") && !settings.listen_after_restart
      ? movedOrigin(host.address, settings.listen)
      : undefined;
  const listen = settings.listen_after_restart ?? settings.listen ?? "";
  return (
    <>
      {moved ? (
        <Notice tone="warn">
          {t("movedOrigin", { next: moved })}{" "}
          <a href={`${moved}/panel/#/${props.address}`}>{t("openNewOrigin", { next: moved })}</a>
        </Notice>
      ) : (
        <StaleToolsNotice
          stale={settings.stale_clients ?? []}
          address={settings.listen ?? ""}
          onUpdated={props.reload}
        />
      )}
      {props.listenChanged && (
        <OutsideReadersNotice
          addresses={everyAddress(listen) ? addressesAt(listen, props.network) : [listen]}
        />
      )}
    </>
  );
}
