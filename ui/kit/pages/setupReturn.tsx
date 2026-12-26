import { useEffect } from "preact/hooks";
import { splitHash } from "../nav";
import { strings } from "../strings";
import { Notice, useCoreEvents, useKit, useLoad } from "../ui";
import { stepDone } from "./setup.helpers";
import { readSetupFacts } from "./setupLater";

const t = strings("setupReturn", {
  settingUp: "You are in the middle of setting up pluxy.",
  back: "Back to setup",
});

export function SetupReturn(props: { href: string; left: boolean; quiet: boolean; onWorking: () => void }) {
  const { api } = useKit();
  const steps = useLoad("setup", async () => {
    const facts = await readSetupFacts(api);
    if (!facts.body) return { ...facts, body: undefined };
    return {
      status: 200,
      body: { accounts: stepDone("accounts", facts.body), tools: stepDone("tools", facts.body) },
    };
  });
  useCoreEvents(["account.changed"], steps.reload);
  const { left, onWorking } = props;
  const settingUpTool = splitHash(location.hash).path.startsWith("tools/");
  const working = steps.data?.accounts && (steps.data.tools || (!left && !settingUpTool));
  useEffect(() => {
    if (working) onWorking();
  }, [working, onWorking]);
  if (props.quiet || working || steps.phase === "loading") return null;
  return (
    <div class="back-to-setup" data-part="back-to-setup">
      <Notice tone="muted">
        {t("settingUp")} <a href={props.href}>{t("back")}</a>
      </Notice>
    </div>
  );
}
