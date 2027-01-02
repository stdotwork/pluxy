import { useLayoutEffect, useRef, useState } from "preact/hooks";
import { type Account, type ClientKey, problem } from "../api";
import type { DevicesReply } from "../api/devices";
import { Button, Select } from "../base";
import { ProviderMark, requestKeyName, useNaming, useNow } from "../parts";
import { usePrivacy } from "../privacy";
import { strings } from "../strings";
import { ConfirmButton, Notice, useKit, useLoad } from "../ui";
import { ConfigDialog } from "./configDialog";
import { linkAddress } from "./devices.helpers";
import { keyEndText } from "./keyLimits";
import { FreshKey } from "./tools";

const t = strings("guestAccess", {
  intro:
    "Give someone a temporary key for their coding tool. Their requests go through your pluxy. Your provider sign-ins stay here.",
  address: "Share this address and the key privately. Anyone with the key can use it until it ends.",
  private: "They need a secure connection to this pluxy. Use HTTPS or Tailscale before sharing a key.",
  risk: "Requests count against your limits and can cost money. This key has no spending cap.",
  name: "Guest name",
  duration: "Access lasts",
  hour: "1 hour",
  hours: "12 hours",
  day: "1 day",
  week: "1 week",
  accounts: "Accounts they may use",
  apiKey: "API key",
  empty: "Add an account first.",
  make: "Create guest key",
  usage: "See usage",
  usageFor: "See usage for {name}",
  done: "Done",
  end: "End access",
  confirmEnd:
    "End access for {name}? Running requests can finish. Offline linked computers may still accept the key until they reconnect or the key expires.",
  ended:
    "Access ended here. Running requests can finish. Offline computers get the change when they reconnect.",
  checkEnd: "Could not confirm the end of access. Review the key in Tools.",
  keys: "Temporary keys with selected accounts",
  past: "Ended visits ({count})",
  mismatch: "The key did not get the requested limits. Do not share it. Review keys in Tools.",
});

const durations = [
  [1, "hour"],
  [12, "hours"],
  [24, "day"],
  [168, "week"],
] as const;
export function guestLimits(ids: string[], hours: number, now: number) {
  if (!ids.length || !durations.some(([n]) => n === hours)) return;
  return { accounts: ids, ends_at: new Date(now + hours * 3600000).toISOString() };
}

export function guestMatches(key: ClientKey, limits: NonNullable<ReturnType<typeof guestLimits>>) {
  const ids = key.accounts;
  return (
    !!ids &&
    !!key.ends_at &&
    !key.ended &&
    Math.floor(Date.parse(key.ends_at) / 1000) === Math.floor(Date.parse(limits.ends_at) / 1000) &&
    Date.parse(key.ends_at) <= Date.parse(limits.ends_at) &&
    ids.length === limits.accounts.length &&
    limits.accounts.every((id) => ids.includes(id))
  );
}

export function GuestAccess(props: {
  devices: DevicesReply;
  accounts: Account[];
  title: string;
  returnTo?: string;
  onUsage: (id: string) => void;
  close: () => void;
}) {
  const { api, host, unauthorized } = useKit();
  const keys = useLoad("keys", api.clientKeys);
  const now = useNow();
  const returning = useRef(props.returnTo);
  const link = useRef<HTMLAnchorElement>(null);
  useLayoutEffect(() => {
    if (!keys.data || !returning.current) return;
    link.current?.focus();
    returning.current = undefined;
  }, [keys.data]);
  const p = usePrivacy();
  const [name, setName] = useState("");
  const [hours, setHours] = useState("12");
  const [selected, setSelected] = useState<string[]>([]);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const [ended, setEnded] = useState(false);
  const [made, setMade] = useState<{ key: ClientKey; value: string }>();
  const accounts = props.accounts.filter((a) => a.source !== "home" && !a.quota_only && !a.disabled);
  const naming = useNaming(accounts);
  const destination = linkAddress(host.address, props.devices);
  const address =
    destination.kind === "listed"
      ? destination.addresses.find((a) => a.url.startsWith("https://") || a.kind === "tailnet")?.url
      : destination.kind === "reached" && destination.address.startsWith("https://")
        ? destination.address
        : undefined;
  const active: ClientKey[] = [];
  const past: ClientKey[] = [];
  for (const key of keys.data?.keys ?? []) {
    if (key.source === "home" || !key.accounts || !key.ends_at) continue;
    if (key.ended || Date.parse(key.ends_at) <= now) past.push(key);
    else active.push(key);
  }
  const valid = name.trim() && selected.length && selected.every((id) => accounts.some((a) => a.id === id));
  async function create(e: Event) {
    e.preventDefault();
    const limits = guestLimits(selected, Number(hours), Date.now());
    if (!limits || busy || !valid) return;
    setBusy(true);
    setError(undefined);
    setEnded(false);
    const reply = await api.addClientKey(name.trim(), limits);
    setBusy(false);
    if (reply.status === 401) return unauthorized();
    keys.reload();
    const why = problem(reply);
    if (why || !reply.body) return setError(why ?? t("mismatch"));
    if (!guestMatches(reply.body.key, limits)) return setError(t("mismatch"));
    setMade(reply.body);
    setName("");
    setSelected([]);
  }
  async function end(id: string) {
    setBusy(true);
    setError(undefined);
    setEnded(false);
    const reply = await api.limitClientKey(id, { ends_at: new Date(0).toISOString() }, keys.data?.etag);
    setBusy(false);
    if (reply.status === 401) return unauthorized();
    keys.reload();
    const why = problem(reply);
    if (why || !reply.body?.ended) return setError(why ?? t("checkEnd"));
    if (made?.key.id === id) setMade(undefined);
    setEnded(true);
  }
  function visit(k: ClientKey, ended: boolean) {
    const name = k.label && requestKeyName(k.id, keys.data?.keys, k.label, p.id);
    return (
      <div class="devices-open-head" key={k.id}>
        <div class="devices-device-main">
          <strong>
            {name && <>{name} · </>}
            {p.id(k.masked)}
          </strong>
          <span class="devices-muted">
            {keyEndText(k, now)} ·{" "}
            {k.accounts
              ?.map((id) => {
                const a = accounts.find((a) => a.id === id);
                return a ? naming.of(a) : p.id(id);
              })
              .join(", ")}
          </span>
          <span>
            <a
              ref={k.id === returning.current ? link : undefined}
              href={busy ? undefined : `#/usage?range=30d&key=${encodeURIComponent(k.id)}`}
              aria-label={t("usageFor", { name: name || p.id(k.masked) })}
              onClick={busy ? undefined : () => props.onUsage(k.id)}
            >
              {t("usage")}
            </a>
          </span>
        </div>
        {!ended && (
          <ConfirmButton
            disabled={busy || keys.loading}
            question={t("confirmEnd", { name: name || p.id(k.masked) })}
            onConfirm={() => end(k.id)}
          >
            {t("end")}
          </ConfirmButton>
        )}
      </div>
    );
  }
  return (
    <ConfigDialog
      title={props.title}
      close={() => {
        if (!busy) props.close();
      }}
    >
      <div class="device-guest">
        {made ? (
          <>
            <p>{address ? t("address") : t("private")}</p>
            {address && <code>{p.text(address)}</code>}
            <FreshKey value={made.value} name={p.id(made.key.label)} onClose={() => setMade(undefined)} />
          </>
        ) : (
          <>
            <p>{t("intro")}</p>
            {!address && <Notice tone="warn">{t("private")}</Notice>}
            {accounts.length ? (
              <form class="tools-new" onSubmit={create}>
                <label class="tools-new-name">
                  {t("name")}
                  <input
                    type="text"
                    value={name}
                    maxLength={64}
                    disabled={busy}
                    onInput={(e) => setName(e.currentTarget.value)}
                  />
                </label>
                <div class="devices-actions">
                  {t("duration")}
                  <Select
                    label={t("duration")}
                    value={hours}
                    options={durations.map(([n, label]) => ({
                      value: String(n),
                      label: t(label),
                    }))}
                    onChange={setHours}
                  />
                </div>
                <strong>{t("accounts")}</strong>
                <ul class="dpane-checks">
                  {accounts.map((a) => (
                    <li key={a.id}>
                      <label>
                        <input
                          type="checkbox"
                          disabled={busy}
                          checked={selected.includes(a.id)}
                          onChange={(e) =>
                            setSelected(
                              e.currentTarget.checked
                                ? [...selected, a.id]
                                : selected.filter((id) => id !== a.id),
                            )
                          }
                        />
                        {a.extension && <ProviderMark extension={a.extension} size="small" />}
                        <span class="dpane-main">
                          {naming.of(a)} {a.kind === "api_key" && t("apiKey")}
                        </span>
                      </label>
                    </li>
                  ))}
                </ul>
                <span class="devices-muted">{t("risk")}</span>
                <Button variant="primary" type="submit" disabled={!valid || busy}>
                  {t("make")}
                </Button>
              </form>
            ) : (
              <a href="#/accounts">{t("empty")}</a>
            )}
          </>
        )}
        {error && <Notice tone="danger">{p.text(error, [name])}</Notice>}
        {keys.error && <Notice tone="danger">{p.text(keys.error)}</Notice>}
        {ended && <Notice tone="ok">{t("ended")}</Notice>}
        {active.length > 0 && <strong>{t("keys")}</strong>}
        {active.map((k) => visit(k, false))}
        {past.length > 0 && (
          <details class="guest-history" open={ended || past.some((k) => k.id === props.returnTo)}>
            <summary>{t("past", { count: past.length })}</summary>
            {past.map((k) => visit(k, true))}
          </details>
        )}
        <div>
          <Button disabled={busy} onClick={props.close}>
            {t("done")}
          </Button>
        </div>
      </div>
    </ConfigDialog>
  );
}
