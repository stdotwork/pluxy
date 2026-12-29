import type { LinkStatus } from "../api/devices";
import { Empty, LinkButton } from "../base";
import { strings } from "../strings";
import { SETUP_LINK } from "./setupChoice";
import { pageTitle } from "./titles";

const t = strings("linkedEmpty", {
  none: "No accounts from home yet",
  share:
    "On your home, open Devices and select this computer or its group. Choose which accounts to share and save.",
  check: "Check the connection to your home",
  retry: "Check that pluxy is running on your home and both computers can reach each other.",
  providers: "Check providers in Devices",
  needsProvider: "This computer needs a provider for accounts from home.",
  tools: "Connect tools once an account is ready.",
  setup: "Check again in Setup",
});

export function LinkedEmpty({ link, caption }: { link: LinkStatus | undefined; caption?: boolean }) {
  const online = link?.connection === "online";
  const provider = online && link.providers?.length;
  const title = !online ? t("check") : provider ? t("providers") : t("none");
  const detail = !online ? t("retry") : provider ? t("needsProvider") : t("share");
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
