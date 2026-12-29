import { useEffect, useState } from "preact/hooks";
import type { Device } from "../api";
import { LinkButton } from "../base";
import { useTurnedSource } from "../refresh";
import { rich, strings } from "../strings";
import { dateText, formatTime, parseTime } from "../time";
import { useKit } from "../ui";
import { FilterMenu } from "./activityChips";
import { devicesHash, HERE } from "./computers";
import type { NameOf } from "./usageNames";
import type { UsageRead } from "./usageRead";

const t = strings("usage.computers", {
  filter: "Filter by computer",
  open: "View computer",
  connected: "Online · View computer",
  lastOnline: "Last known online · View computer",
  online: "Online",
  offline: "Offline",
  delay: "Usage may be delayed.",
  one: "{computer} was offline at the last check (last seen {time}). It reports usage when it reconnects.",
  many: "{count} computers were offline at the last check. They report usage when they reconnect.",
  seen: "Last seen {time}",
});

export function useLocalComputer(needed: boolean) {
  const { api, unauthorized } = useKit();
  const [id, setId] = useState<string>();
  const { turn, settle } = useTurnedSource("devices");
  useEffect(() => {
    if (!needed || id) return settle(turn, true);
    let live = true;
    void api.linkStatus().then((r) => {
      if (!live) return;
      if (r.status === 401) return unauthorized();
      const local = r.status === 200 && r.body?.core_id;
      if (local) setId(local);
      settle(turn, !!local);
    });
    return () => {
      live = false;
    };
  }, [api, unauthorized, needed, id, turn, settle]);
  return id;
}

export function ComputerFilter(props: {
  here?: string;
  devices: readonly Device[];
  selected?: string;
  live: boolean;
  nameOf: NameOf;
  onPick: (id: string) => void;
}) {
  const { devices, selected, nameOf, here } = props;
  if (selected) {
    const device = devices.find((d) => d.id === selected);
    const pick = selected === here ? HERE : device?.id;
    if (!pick) return null;
    return (
      <LinkButton variant="ghost" size="small" icon="computer" href={devicesHash({ pick })}>
        {t(device?.online === true ? (props.live ? "connected" : "lastOnline") : "open")}
      </LinkButton>
    );
  }
  if (!devices.length) return null;
  const options = devices
    .map((d) => ({
      value: d.id,
      label: nameOf("device", d.id),
      hint: !props.live
        ? undefined
        : d.online === true
          ? t("online")
          : d.online === false && parseTime(d.last_seen)
            ? t("offline")
            : undefined,
    }))
    .sort((a, b) => a.label.localeCompare(b.label, undefined, { numeric: true }));
  if (here) options.unshift({ value: here, label: nameOf("device", here), hint: undefined });
  return (
    <FilterMenu
      only="device"
      dialogLabel={t("filter")}
      choices={[{ filter: "device", kind: t("filter"), icon: "computer", options, value: "" }]}
      onPick={(_, id) => props.onPick(id)}
    />
  );
}

export function delayedComputers(devices: readonly Device[], read: UsageRead) {
  const { device, ...others } = read.view.picks;
  const filtered = Object.values(others).some(Boolean);
  return offlineBefore(
    filtered ? devices.filter((d) => read.now.devices?.some((g) => g.name === d.id)) : devices,
    device,
    read.span.until?.getTime(),
  );
}

export function offlineBefore(devices: readonly Device[], device?: string, end = Date.now()) {
  return devices.flatMap((d) => {
    if (d.online !== false || (device && d.id !== device)) return [];
    const seen = parseTime(d.last_seen);
    return seen && seen.getTime() < end ? [{ id: d.id, seen }] : [];
  });
}

export function UsageDelay(props: {
  delayed: ReturnType<typeof delayedComputers>;
  nameOf: (id: string) => string;
}) {
  const { delayed, nameOf } = props;
  const [first] = delayed;
  if (!first) return null;
  const time = (at: Date) => `${dateText(at, Date.now())}, ${formatTime(at, "clock")}`;
  const link = (id: string) => <a href={devicesHash({ pick: id })}>{nameOf(id)}</a>;
  return (
    <div class="notice usage-delay" data-tone="warn" role="status">
      <strong>{t("delay")}</strong>{" "}
      {delayed.length === 1 ? (
        rich(t("one"), { computer: link(first.id), time: time(first.seen) })
      ) : (
        <details>
          <summary>{t("many", { count: delayed.length })}</summary>
          {delayed.map(({ id, seen }) => (
            <p key={id}>
              {link(id)} <span>{t("seen", { time: time(seen) })}</span>
            </p>
          ))}
        </details>
      )}
    </div>
  );
}
