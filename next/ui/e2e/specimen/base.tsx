import { type ComponentChildren, render } from "preact";
import { useState } from "preact/hooks";
import {
  Button,
  Dialog,
  Empty,
  Group,
  PageHeader,
  Pill,
  PlanPill,
  type PoolMember,
  ProviderPlanPill,
  RawPane,
  Row,
  SegmentedControl,
  SettingRow,
  Skeleton,
  StateChip,
  Switch,
  TabPanel,
  Tabs,
  type Timers,
  ToastStack,
  Toasts,
  WindowMeter,
} from "../../kit/base";

const now = Date.now();
const MIN = 60_000;
const HOUR = 60 * MIN;
const FIVE = 5 * HOUR;
const WEEK = 7 * 24 * HOUR;

const held: Timers = { set: () => 0, clear: () => {}, now: () => now };

const CLAUDE = "var(--px-color-provider-claude)";
const CODEX = "var(--px-color-provider-codex)";
const GEMINI = "var(--px-color-provider-gemini)";

const claude: PoolMember[] = [
  {
    id: "c1",
    name: "Claude Max",
    plan: { name: "Max 20x", step: "200" },
    email: "work@example.com",
    usedPercent: 22,
    resetsAt: now + 3 * HOUR + 12 * MIN,
    windowMs: FIVE,
    windows: [
      { label: "5-hour", reading: { usedPercent: 22, resetsAt: now + 3 * HOUR + 12 * MIN, windowMs: FIVE } },
      { label: "Weekly", reading: { usedPercent: 41, resetsAt: now + 3 * 24 * HOUR, windowMs: WEEK } },
    ],
  },
  {
    id: "c2",
    name: "Claude Max 2",
    plan: { name: "Max 5x", step: "100" },
    email: "home@example.com",
    usedPercent: 74,
    resetsAt: now + 48 * MIN,
    windowMs: FIVE,
  },
  {
    id: "c3",
    name: "Claude Pro",
    plan: { name: "Pro", step: "20" },
    usedPercent: 100,
    resetsAt: now + 2 * HOUR,
    windowMs: FIVE,
  },
];

const codex: PoolMember[] = Array.from({ length: 6 }, (_, i) => ({
  id: `x${i}`,
  name: i === 0 ? "Codex Pro" : `Codex Plus ${i + 1}`,
  plan: i === 0 ? { name: "Pro", step: "200" } : { name: "Plus", step: "20" },
  usedPercent: [12, 55, 90, 33, 100, 64][i],
  resetsAt: now + (i + 1) * 40 * MIN,
  windowMs: FIVE,
}));

const gemini: PoolMember[] = [
  {
    id: "g1",
    name: "Gemini",
    plan: { name: "API", step: "api" },
    usedPercent: 8,
    resetsAt: now + 20 * HOUR,
    windowMs: 24 * HOUR,
  },
  { id: "g2", name: "Gemini 2", plan: { name: "Free", step: "free" } },
];

const LADDER = [
  { name: "Max 20x", step: "200" },
  { name: "API", step: "api" },
  { name: "Max 5x", step: "100" },
  { name: "Premium", step: "80" },
  { name: "Standard", step: "50" },
  { name: "Team", step: "30" },
  { name: "Plus", step: "20" },
  { name: "Lite", step: "10" },
  { name: "Starter", step: "3" },
  { name: "Free", step: "free" },
] as const;

const CODE = `{
  "model": "claude-opus-5.5",
  "max_tokens": 4096,
  "messages": [{ "role": "user", "content": "Summarise the failing test" }],
  "stream": true
}`;

const LOG = `14:02:11 INFO  request served model=claude-opus-5.5 account="Claude Max 2" took=4.1s
14:02:13 WARN  Claude Max is cooling down until 14:20 after a limit
14:02:13 INFO  request served model=claude-opus-5.5 account="Claude Max" took=3.8s
14:02:19 ERROR codex: sign-in refused for "Codex Plus 3"; it needs a new sign-in`;

const MESSAGE =
  "Summarise the failing test and suggest the smallest fix. Keep the model on claude-opus-5.5 for this conversation.";

const toasts = new Toasts(held);
const showToasts = () => {
  for (const t of toasts.list) toasts.dismiss(t.id);
  toasts.show({
    kind: "note",
    tone: "good",
    title: "Claude Code now points at pluxy",
    body: "A backup of settings.json is in ~/.claude.",
  });
  toasts.show({
    kind: "note",
    tone: "bad",
    title: "Could not reach Claude",
    body: "Check this computer's connection, then try again.",
  });
  toasts.show({ kind: "undo", title: "Claude Max 2 removed", undo: () => {} });
};

function Section(props: { title: string; wide?: boolean; children: ComponentChildren }) {
  return (
    <section class="sb-section" data-wide={props.wide ? "" : undefined} aria-label={props.title}>
      <h3 class="sb-title">{props.title}</h3>
      {props.children}
    </section>
  );
}

const Mark = (props: { colour: string; letter: string }) => (
  <span class="sb-mark" style={{ "--sb-mark": props.colour }} aria-hidden="true">
    {props.letter}
  </span>
);

function Settings() {
  const [affinity, setAffinity] = useState(true);
  const [notify, setNotify] = useState(false);
  const [cooldown, setCooldown] = useState<"short" | "normal" | "long">("normal");
  return (
    <Group title="Routing" description="How pluxy picks an account for each request.">
      <SettingRow
        title="Keep a conversation on one account"
        description="Requests from one chat stay on the account that started it, so its cache keeps working."
        control={(ids) => (
          <Switch
            checked={affinity}
            onChange={setAffinity}
            labelledBy={ids.label}
            describedBy={ids.description}
          />
        )}
      />
      <SettingRow
        title="Pause an account after a limit"
        description="How long an account rests after its provider says it is out."
        control={() => (
          <SegmentedControl
            label="Pause length"
            value={cooldown}
            onChange={setCooldown}
            choices={[
              { value: "short", label: "1 min" },
              { value: "normal", label: "5 min" },
              { value: "long", label: "30 min" },
            ]}
          />
        )}
      />
      <SettingRow
        title="Tell the tool when quota comes back"
        description="When every account is out, the reply says when the first one resets."
        control={(ids) => <Switch checked={notify} onChange={setNotify} labelledBy={ids.label} />}
      />
      <SettingRow
        title="Fallback chains"
        description="Experimental. Send a model's requests to another model when every account for it is out."
        control={(ids) => <Switch checked={false} onChange={() => {}} labelledBy={ids.label} disabled />}
      />
      <SettingRow title="Routing order" control={() => <Button size="small">Edit order</Button>} />
    </Group>
  );
}

function Base() {
  const [tab, setTab] = useState<"tool" | "account" | "model" | "key">("tool");
  const [range, setRange] = useState<"24h" | "7d" | "30d" | "90d">("7d");
  const [dialog, setDialog] = useState(false);
  const [selected, setSelected] = useState("c2");
  return (
    <div class="sb">
      <PageHeader
        title="Accounts"
        scope="All accounts"
        freshness="Updated 12 s ago"
        controls={
          <SegmentedControl
            label="Range"
            value={range}
            onChange={setRange}
            choices={[
              { value: "24h", label: "24 h" },
              { value: "7d", label: "7 d" },
              { value: "30d", label: "30 d" },
              { value: "90d", label: "90 d" },
            ]}
          />
        }
        action={
          <Button variant="primary" icon="plus">
            Add account
          </Button>
        }
      />

      <div class="sb-body">
        <Section title="Quota windows" wide>
          <div class="sb-grid">
            <WindowMeter
              label="5-hour"
              colour={CLAUDE}
              now={now}
              source={{
                kind: "one",
                reading: { usedPercent: 42, resetsAt: now + 2 * HOUR + 14 * MIN, windowMs: FIVE },
              }}
            />
            <WindowMeter
              label="Weekly"
              colour={CODEX}
              now={now}
              source={{
                kind: "one",
                reading: { usedPercent: 94, resetsAt: now + 4 * 24 * HOUR, windowMs: WEEK },
              }}
            />
            <WindowMeter
              label="5-hour"
              colour={GEMINI}
              now={now}
              unreported="Not reported by Gemini"
              source={{ kind: "one", reading: {} }}
            />
            <WindowMeter
              label="Weekly"
              colour={CLAUDE}
              now={now}
              stale="Last seen 3 min ago · core is not answering"
              source={{
                kind: "one",
                reading: { usedPercent: 30, resetsAt: now + 2 * 24 * HOUR, windowMs: WEEK },
              }}
            />
          </div>
        </Section>

        <Section title="Pooled accounts" wide>
          <div class="sb-stack">
            <WindowMeter
              label="Claude · 5-hour"
              colour={CLAUDE}
              now={now}
              source={{ kind: "pool", members: claude }}
            />
            <div class="sb-grid">
              <WindowMeter
                label="Codex · 5-hour"
                colour={CODEX}
                now={now}
                source={{ kind: "pool", members: codex }}
              />
              <WindowMeter
                label="Gemini · Daily"
                colour={GEMINI}
                now={now}
                source={{ kind: "pool", members: gemini }}
              />
            </div>
          </div>
        </Section>

        <Section title="Rows">
          <Group>
            <Row
              leading={<Mark colour={CLAUDE} letter="C" />}
              title={
                <>
                  Claude Max <PlanPill name="Max 20x" step="200" />
                </>
              }
              detail="78% left · resets in 3h 12m · 17:20"
              aside="resets 17:20"
              open={{ kind: "button", onOpen: () => setSelected("c1") }}
              selected={selected === "c1"}
              actions={
                <>
                  <Button size="small" variant="ghost">
                    Test
                  </Button>
                  <Button size="small" variant="ghost">
                    Pause
                  </Button>
                </>
              }
            />
            <Row
              leading={<Mark colour={CLAUDE} letter="C" />}
              title={
                <>
                  Claude Max 2 <PlanPill name="Max 5x" step="100" />
                </>
              }
              detail="26% left · resets in 48m · 14:50"
              aside="resets 14:50"
              open={{ kind: "button", onOpen: () => setSelected("c2") }}
              selected={selected === "c2"}
              actions={
                <Button size="small" variant="ghost">
                  Refresh
                </Button>
              }
            />
            <Row
              leading={<Mark colour={CODEX} letter="X" />}
              title={
                <>
                  Codex Plus 3 <StateChip tone="bad">Needs sign-in</StateChip>
                </>
              }
              detail="Codex no longer accepts this account's sign-in"
              aside={<Button size="small">Sign in again</Button>}
              open={{ kind: "button", onOpen: () => setSelected("x2") }}
            />
            <Row
              leading={<Mark colour={GEMINI} letter="G" />}
              title={
                <>
                  Gemini 2 <PlanPill name="Free" step="free" />
                </>
              }
              detail="Turned off"
              aside="—"
              quiet
            />
            <Row
              leading={<Mark colour={CODEX} letter="X" />}
              title="a-very-long-account-name-that-keeps-going-and-going@example.com"
              detail="Serving · 64% left · resets in 3h · 17:00 · last used 2 min ago by Claude Code"
              aside="2m"
              open={{ kind: "link", href: "#" }}
            />
          </Group>
        </Section>

        <Section title="Plans and states">
          <div class="sb-line">
            {LADDER.map((l) => (
              <PlanPill key={l.step} name={l.name} step={l.step} />
            ))}
            <PlanPill name="Enterprise" />
          </div>
          <div class="sb-line">
            <ProviderPlanPill provider="pluxy/claude" plan="Max 20x" />
            <ProviderPlanPill provider="pluxy/claude" plan="Pro" />
            <ProviderPlanPill provider="pluxy/codex" plan="plus" />
            <ProviderPlanPill provider="pluxy/gemini" plan="paid" />
            <ProviderPlanPill provider="pluxy/gemini" plan="free" />
          </div>
          <div class="sb-line">
            <StateChip tone="good">Serving</StateChip>
            <StateChip tone="warn">Cooling down</StateChip>
            <StateChip tone="bad">Needs sign-in</StateChip>
            <StateChip tone="info">Update available</StateChip>
            <StateChip tone="muted">Turned off</StateChip>
          </div>
          <div class="sb-line">
            <Pill>Coding tool</Pill>
            <Pill hue={CLAUDE}>Claude</Pill>
            <Pill hue={CODEX}>Codex</Pill>
            <Pill hue={GEMINI}>Gemini</Pill>
          </div>
        </Section>

        <Section title="Buttons">
          {(["primary", "secondary", "ghost", "danger"] as const).map((variant) => (
            <div class="sb-line" key={variant}>
              <Button variant={variant} size="small">
                {variant === "danger" ? "Remove" : "Small"}
              </Button>
              <Button variant={variant}>{variant === "danger" ? "Remove account" : "Medium"}</Button>
              <Button variant={variant} size="large">
                {variant === "danger" ? "Remove account" : "Large"}
              </Button>
              <Button variant={variant} disabled>
                Disabled
              </Button>
              <Button variant={variant} busy>
                Working
              </Button>
              <Button variant={variant} icon="refresh" label="Refresh" />
            </div>
          ))}
        </Section>

        <Section title="Settings">
          <Settings />
          <div class="sb-narrow">
            <Settings />
          </div>
        </Section>

        <Section title="Tabs and controls">
          <Tabs
            label="Usage by"
            value={tab}
            onChange={setTab}
            panelId="sb-tab-panel"
            choices={[
              { value: "tool", label: "By tool", count: 4 },
              { value: "account", label: "By account", count: 9 },
              { value: "model", label: "By model", count: 12 },
              { value: "key", label: "By key", count: 2 },
            ]}
          />
          <TabPanel id="sb-tab-panel" label="Usage by tool">
            <p class="sb-note">Showing usage grouped {tab === "tool" ? "by tool" : `by ${tab}`}.</p>
          </TabPanel>
          <div class="sb-line">
            <Switch checked onChange={() => {}} label="On" />
            <Switch checked={false} onChange={() => {}} label="Off" />
            <Switch checked onChange={() => {}} label="On, disabled" disabled />
            <SegmentedControl
              label="Appearance"
              value="system"
              onChange={() => {}}
              choices={[
                { value: "light", label: "Light" },
                { value: "dark", label: "Dark" },
                { value: "system", label: "System" },
              ]}
            />
            <SegmentedControl
              label="Layout"
              value="pools"
              disabled
              onChange={() => {}}
              choices={[
                { value: "pools", label: "Pools" },
                { value: "accounts", label: "Accounts" },
              ]}
            />
          </div>
        </Section>

        <Section title="Empty and loading">
          <div class="sb-grid">
            <Group>
              <Empty
                question="Which account should pluxy use first?"
                sentence="Add an account to start pooling."
                actions={
                  <>
                    <Button variant="primary" size="small">
                      Add account
                    </Button>
                    <Button size="small">Finish setup</Button>
                  </>
                }
              />
            </Group>
            <Group>
              <div class="sb-pad">
                <Skeleton lines={4} />
              </div>
            </Group>
          </div>
        </Section>

        <Section title="Raw panes">
          <div class="sb-grid">
            <RawPane kind="code" label="Request body" text={CODE} find="model" active={0} />
            <RawPane kind="log" label="Core log" text={LOG} find="Claude Max" active={1} />
          </div>
          <RawPane kind="message" label="First message" text={MESSAGE} find="claude" active={0} />
        </Section>

        <Section title="Dialog and toasts">
          <div class="sb-line">
            <Button onClick={() => setDialog(true)}>Open dialog</Button>
            <Button onClick={showToasts}>Show toasts</Button>
          </div>
          <Dialog
            open={dialog}
            onClose={() => setDialog(false)}
            title="Connect Claude Code"
            description="pluxy will point Claude Code at this computer's pluxy. It changes one file and keeps a backup first."
            actions={
              <>
                <Button onClick={() => setDialog(false)}>Cancel</Button>
                <Button variant="primary" onClick={() => setDialog(false)}>
                  Connect
                </Button>
              </>
            }
          >
            <RawPane
              kind="code"
              label="What changes"
              text={'~/.claude/settings.json\n+ "ANTHROPIC_BASE_URL": "http://127.0.0.1:8317"'}
            />
          </Dialog>
        </Section>
      </div>
      <ToastStack store={toasts} />
    </div>
  );
}

const root = document.getElementById("specimen");
if (root) {
  render(<Base />, root);
}
