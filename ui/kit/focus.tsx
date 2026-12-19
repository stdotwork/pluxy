import { type ComponentChildren, createContext } from "preact";
import { useContext } from "preact/hooks";
import { BrandMark } from "./brand";
import { strings } from "./strings";

const t = strings("focus", {
  checking: "Checking setup…",
});

export const FocusedContext = createContext(false);

export const FocusBarContext = createContext<ComponentChildren>(null);

export function FocusBrand() {
  return (
    <span class="focus-brand" data-part="focus-brand">
      <BrandMark />
      <span>pluxy</span>
    </span>
  );
}

export function Focus(props: {
  part?: string;
  bar?: ComponentChildren;
  above?: ComponentChildren;
  width?: "narrow" | "wide";
  below?: ComponentChildren;
  children: ComponentChildren;
}) {
  const shell = useContext(FocusBarContext);
  return (
    <main class="focus" data-part={props.part ?? "focus"}>
      <header class="focus-bar">
        <FocusBrand />
        {(shell || props.bar) && (
          <div class="focus-bar-end">
            {shell}
            {props.bar}
          </div>
        )}
      </header>
      <div class="focus-stage" data-width={props.width ?? "narrow"}>
        {props.above}
        <div class="focus-unit">
          <div class="focus-card" data-part="focus-card">
            {props.children}
          </div>
          {props.below && <div class="focus-below">{props.below}</div>}
        </div>
      </div>
    </main>
  );
}

export function FocusGround(props: { label?: string }) {
  return (
    <main class="focus" data-part="focus" aria-busy="true">
      <header class="focus-bar">
        <FocusBrand />
      </header>
      <p class="sr-only" role="status" aria-live="polite">
        {props.label ?? t("checking")}
      </p>
    </main>
  );
}
