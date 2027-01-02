import type { LinkStatus } from "../api/devices";
import { Empty, LinkButton } from "../base";
import { strings } from "../strings";
import { SETUP_LINK } from "./setupChoice";
import { pageTitle } from "./titles";

const t = strings("linkedEmpty", {
  none: "No accounts from home",
  share:
    "On your home, open Devices and select this computer or its group. Choose which accounts to share and save.",
  connecting: "Connecting to your home",
  wait: "Wait for the connection before checking for shared accounts.",
  unknown: "Connection status unavailable",
  refresh: "Choose Refresh to check the link.",
  check: "Check the connection to your home",
  retry: "Check that pluxy is running on your home and both computers can reach each other.",
  providers: "Check providers in Devices",
  needsProvider: "This computer needs a provider for accounts from home.",
  tools: "Connect tools once an account is ready.",
  setup: "Check access in Setup",
});

function guidance(link: LinkStatus | undefined): [string, string] {
  switch (link?.connection) {
    case "online":
      return link.providers?.length ? [t("providers"), t("needsProvider")] : [t("none"), t("share")];
    case "offline":
      return [t("check"), t("retry")];
    case "connecting":
      return [t("connecting"), t("wait")];
    default:
      return [t("unknown"), t("refresh")];
  }
}

export function LinkedEmpty({ link, caption }: { link: LinkStatus | undefined; caption?: boolean }) {
  const [title, detail] = guidance(link);
  if (caption) {
    return (
      <p class="dnet-caption">
        <strong>{title}.</strong> {detail} {t("tools")} <a href={SETUP_LINK}>{t("setup")}</a> ·{" "}
        <a href="#/add-account">{pageTitle("addAccount")}</a>
      </p>
    );
  }
  return (
    <Empty
      icon="devices"
      question={title}
      sentence={`${detail} ${t("tools")}`}
      actions={
        <>
          <LinkButton href={SETUP_LINK} variant="primary">
            {t("setup")}
          </LinkButton>
          <LinkButton href="#/add-account">{pageTitle("addAccount")}</LinkButton>
        </>
      }
    />
  );
}
