import type { ComponentChildren } from "preact";
import { type LineWindow, ProviderMark } from "../parts";
import { strings } from "../strings";
import type { Line, Section } from "./accounts.helpers";
import { ServingWords } from "./servingWords";

const t = strings("accounts.section", { shown: "{count} of {total} shown" });

const HEADED_WINDOWS = 2;

export function headsOf(lines: readonly Line[]): LineWindow[] {
  const heads = lines.find((l) => l.windows.length > 0)?.windows ?? [];
  const fits = (l: Line) =>
    l.windows.length <= HEADED_WINDOWS && l.windows.every((w, i) => w.label === heads[i]?.label);
  return lines.every(fits) ? heads : [];
}

export function SectionHead(props: {
  section: Section;
  heads: readonly LineWindow[];
  now: number;
  id?: string;
  level?: 2 | 3;
  children?: ComponentChildren;
}) {
  const { section: s, heads } = props;
  const count = s.groups.reduce((n, group) => n + group.lines.length, 0);
  const total = s.glance.provider.pools.reduce((n, pool) => n + pool.members.length, 0);
  const Title = props.level === 3 ? "h3" : "h2";
  return (
    <header class="al-section-head">
      <ProviderMark extension={s.extension || undefined} />
      <span class="al-section-id">
        <Title class="al-section-name" id={props.id}>
          {s.name}
        </Title>
        {count < total ? (
          <span class="serving-words">{t("shown", { count, total })}</span>
        ) : (
          <ServingWords glance={s.glance} now={props.now} />
        )}
      </span>
      {heads.length > 0 && (
        <span class="al-head" aria-hidden="true">
          {heads.map((w) => (
            <span class="al-head-window" key={w.seconds}>
              {w.label}
            </span>
          ))}
        </span>
      )}
      {props.children}
    </header>
  );
}
