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
  online: "Online",
  offline: "Offline",
  delay: "Usage may be delayed.",
  one: "{computer} is offline (last seen {time}). It reports usage when it reconnects.",
  many: "{count} computers are offline. They report usage when they reconnect.",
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
        {t(device?.online === true ? "connected" : "open")}
      </LinkButton>
    );
  }
  if (!devices.length) return null;
  const options = devices
    .map((d) => ({
      value: d.id,
      label: nameOf("device", d.id),
      hint:
        d.online === true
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
  const end = read.span.until?.getTime() ?? Date.now();
  return devices.flatMap((d) => {
    if (d.online !== false || (device && d.id !== device)) return [];
    if (filtered && !read.now.devices?.some((g) => g.name === d.id)) return [];
    const seen = parseTime(d.last_seen);
    return seen && seen.getTime() < end ? [{ id: d.id, seen }] : [];
  });
}

export function UsageDelay(props: { delayed: ReturnType<typeof delayedComputers>; nameOf: NameOf }) {
  const { delayed, nameOf } = props;
  const [first] = delayed;
  if (!first) return null;
  const time = (at: Date) => `${dateText(at, Date.now())}, ${formatTime(at, "clock")}`;
  const link = (id: string) => <a href={devicesHash({ pick: id })}>{nameOf("device", id)}</a>;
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
