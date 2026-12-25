import { render } from "preact";
import {
  Flow,
  Heatmap,
  OTHER_COLOUR,
  Ring,
  type Series,
  Spark,
  StackedBars,
  slotColour,
} from "../../kit/charts";

const names = ["Claude Code", "Codex", "Crush", "OpenCode", "Pi", "Aider", "Gemini CLI", "Kilo CLI"];
const series: Series[] = [
  ...names.map((name, i) => ({ id: name, name, colour: slotColour(i + 1) })),
  { id: "other", name: "Other", colour: OTHER_COLOUR },
];
const wave = (seed: number, n: number) =>
  Math.max(0, Math.round(30 * Math.sin(n / 2 + seed) + 14 + seed * 2));
const days = Array.from({ length: 14 }, (_, d) => ({
  key: String(d),
  name: `Day ${d + 1}`,
  tick: `${d + 1}`,
  values: series.map((_, s) => wave(s, d)),
  before: 220,
}));
const hours = Array.from({ length: 24 }, (_, h) => ({
  key: String(h),
  name: `${h}:00`,
  ...(h % 6 === 0 ? { tick: `${h}:00` } : {}),
}));
const week = ["Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"].map((name) => ({ key: name, name }));

const node = (id: string, height = 40) => ({ id, height, body: <strong>{id}</strong>, href: "#/usage" });

function Specimen() {
  return (
    <div class="sb">
      <div class="sb-body">
        <section class="sb-section">
          <StackedBars
            label="Requests by tool"
            step="Day"
            series={series}
            columns={days}
            format={String}
            onPick={() => {}}
          />
        </section>
        <section class="sb-section">
          <Heatmap
            label="Requests"
            corner="Hour"
            rows={week}
            columns={hours}
            values={week.map((_, d) => hours.map((_, h) => (h > 7 && h < 23 ? wave(d, h) : 0)))}
            format={String}
          />
        </section>
        <section class="sb-section">
          <Spark values={[2, 5, 3, 8, 9]} before={[1, 2, 4, 4, 6, 7, 7, 8]} label="Requests today" />
          <div class="sb-row">
            {[92, 18, 3, 0, undefined].map((left) => (
              <Ring key={String(left)} name="Work" left={left} />
            ))}
          </div>
        </section>
        <section class="sb-section">
          <Flow
            label="What uses what"
            columns={[
              { name: "Tools", share: 0.25, nodes: ["Claude Code", "Codex", "Pi"].map((id) => node(id)) },
              { name: "pluxy", share: 0.2, nodes: [node("pluxy", 80)] },
              {
                name: "Providers",
                share: 0.25,
                nodes: ["Claude", "ChatGPT", "Gemini", "Grok"].map((id) => node(id)),
              },
            ]}
            links={[
              { id: "1", from: "Claude Code", to: "pluxy", value: 90, colour: slotColour(1), live: 2 },
              { id: "2", from: "Codex", to: "pluxy", value: 20, colour: slotColour(2), live: 0 },
              { id: "3", from: "Pi", to: "pluxy", value: 0, colour: slotColour(5) },
              { id: "4", from: "pluxy", to: "Claude", value: 90, colour: slotColour(1), live: 2 },
              { id: "5", from: "pluxy", to: "ChatGPT", value: 15, colour: slotColour(2) },
              { id: "6", from: "pluxy", to: "Gemini", value: 5, colour: slotColour(7) },
              { id: "7", from: "pluxy", to: "Grok", value: 0, colour: slotColour(4) },
            ]}
          />
        </section>
      </div>
    </div>
  );
}

const root = document.getElementById("specimen");
if (root) render(<Specimen />, root);
