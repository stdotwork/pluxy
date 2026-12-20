import { type ComponentChildren, createContext } from "preact";
import { useContext } from "preact/hooks";

const InGroup = createContext(false);

export function useRowTag(): "li" | "div" {
  return useContext(InGroup) ? "li" : "div";
}

export function GroupLabel(props: { children: ComponentChildren; meta?: ComponentChildren; id?: string }) {
  return (
    <h3 class="b-group-label" id={props.id}>
      {props.children}
      {props.meta !== undefined && <span class="b-group-meta">{props.meta}</span>}
    </h3>
  );
}

export function Group(props: { label?: string; labelledBy?: string; children: ComponentChildren }) {
  return (
    <ul class="b-group" data-part="group" aria-label={props.label} aria-labelledby={props.labelledBy}>
      <InGroup.Provider value={true}>{props.children}</InGroup.Provider>
    </ul>
  );
}

export function GroupRow(props: {
  title: ComponentChildren;
  sub?: ComponentChildren;
  lead?: ComponentChildren;
  end?: ComponentChildren;
  current?: boolean;
}) {
  return (
    <li class="b-group-row" data-part="group-row" aria-current={props.current ? "true" : undefined}>
      {props.lead}
      <span class="b-group-main">
        <span class="b-group-title">{props.title}</span>
        {props.sub !== undefined && <span class="b-group-sub">{props.sub}</span>}
      </span>
      {props.end !== undefined && <span class="b-group-end">{props.end}</span>}
    </li>
  );
}
