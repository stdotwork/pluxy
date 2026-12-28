import { useId } from "preact/hooks";
import type { DevicesReply, LinkStatus } from "../api/devices";
import { LINK_FORM_ADDRESS } from "../homeLink";
import { Icon, type IconName } from "../icons";
import { strings } from "../strings";
import type { Loaded } from "../ui";
import { isHome, linkingNow } from "./devices.helpers";

const t = strings("setupChoice", {
  linkHere: "Use accounts from another computer",
  elsewhere: "Link with a join code or address. No need to sign in again.",
});

export const SETUP_LINK = "#/setup?link";

export function SetupChoice(props: { icon: IconName; href: string; label: string; detail: string }) {
  const detail = useId();
  return (
    <div class="setup-choice">
      <Icon name={props.icon} size={18} />
      <div>
        <a class="setup-choice-link" href={props.href} aria-describedby={detail}>
          {props.label}
        </a>
        <p id={detail} class="setup-quiet">
          {props.detail}
        </p>
      </div>
      <Icon name="chevron" size={16} />
    </div>
  );
}

export function LinkChoice(props: {
  link: Loaded<LinkStatus>;
  devices: Loaded<DevicesReply>;
  setup?: boolean;
}) {
  const { link, devices } = props;
  if (link.phase !== "ready" || link.data?.state !== "none" || linkingNow(link.data)) return null;
  if (devices.phase !== "ready" || !devices.data || isHome(devices.data)) return null;
  return (
    <div data-part="setup-link">
      <SetupChoice
        icon="devices"
        href={props.setup ? SETUP_LINK : LINK_FORM_ADDRESS}
        label={t("linkHere")}
        detail={t("elsewhere")}
      />
    </div>
  );
}
