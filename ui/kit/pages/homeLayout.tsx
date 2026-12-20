import { useEffect, useRef } from "preact/hooks";
import { type Choice, SegmentedControl } from "../base";
import { strings } from "../strings";
import { usePref } from "../ui";

const t = strings("home.layout", {
  label: "Home layout",
  preview: "Layout preview",
  cockpit: "A · Cockpit",
  cards: "B · Cards",
  timeline: "C · Timeline",
});

export type HomeLayout = "a" | "b" | "c";

const LAYOUTS: readonly HomeLayout[] = ["a", "b", "c"];

export const DEFAULT_LAYOUT: HomeLayout = "a";

const LAYOUT_PREF = "home-layout";
const LAYOUT_QUERY = "home";

export const isHomeLayout = (v: unknown): v is HomeLayout => (LAYOUTS as readonly unknown[]).includes(v);

export function layoutAsked(hash: string): HomeLayout | undefined {
  const asked = new URLSearchParams(hash.split("?")[1] ?? "").get(LAYOUT_QUERY);
  return isHomeLayout(asked) ? asked : undefined;
}

function layoutChoices(): Choice<HomeLayout>[] {
  return [
    { value: "a", label: t("cockpit") },
    { value: "b", label: t("cards") },
    { value: "c", label: t("timeline") },
  ];
}

export function useHomeLayout(): [HomeLayout, (layout: HomeLayout) => void] {
  const [layout, setLayout] = usePref<HomeLayout>(LAYOUT_PREF, isHomeLayout, DEFAULT_LAYOUT);
  const latest = useRef(setLayout);
  latest.current = setLayout;
  useEffect(() => {
    const read = () => {
      const asked = layoutAsked(location.hash);
      if (asked) latest.current(asked);
    };
    read();
    window.addEventListener("hashchange", read);
    return () => window.removeEventListener("hashchange", read);
  }, []);
  const choose = (next: HomeLayout) => {
    setLayout(next);
    if (layoutAsked(location.hash)) {
      const [path = "", query = ""] = location.hash.split("?");
      const rest = new URLSearchParams(query);
      rest.set(LAYOUT_QUERY, next);
      history.replaceState(history.state, "", `${path}?${rest}`);
    }
  };
  return [layout, choose];
}

export function LayoutSwitch(props: { layout: HomeLayout; onChange: (layout: HomeLayout) => void }) {
  return (
    <div class="home-layouts" data-part="home-layouts">
      <span class="home-layouts-word">{t("preview")}</span>
      <SegmentedControl
        label={t("label")}
        choices={layoutChoices()}
        value={props.layout}
        onChange={props.onChange}
      />
    </div>
  );
}
