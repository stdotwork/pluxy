import { type ComponentChildren, render } from "preact";
import { useState } from "preact/hooks";
import {
  Button,
  CardHeader,
  ControlRow,
  CopyButton,
  Dialog,
  Empty,
  Group,
  GroupLabel,
  GroupRow,
  Hero,
  KeyRow,
  LIST_COLUMNS,
  MenuButton,
  PageHeader,
  PlanPill,
  type PoolMember,
  ProviderPlanPill,
  Search,
  SectionHeading,
  SegmentedControl,
  Select,
  Skeleton,
  SkeletonRows,
  StateChip,
  Tabs,
  type Timers,
  ToastStack,
  Toasts,
  ToggleRow,
  TraceId,
  WindowMeter,
} from "../../kit/base";
import { StatePane } from "../../kit/parts/statePane";
import { Badge, Choices, ConfirmButton, Notice, Button as OldButton, Switch } from "../../kit/ui";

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
    plan: { name: "Ultra", step: "200" },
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
    plan: { name: "Max", step: "100" },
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
  { name: "Max 20x", step: "500" },
  { name: "Ultra", step: "200" },
  { name: "API", step: "api" },
  { name: "Max", step: "100" },
  { name: "Premium", step: "80" },
  { name: "Standard", step: "50" },
  { name: "Team", step: "30" },
  { name: "Plus", step: "20" },
  { name: "Lite", step: "10" },
  { name: "Starter", step: "3" },
  { name: "Free", step: "free" },
] as const;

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

function Base() {
  const [tab, setTab] = useState<"tool" | "account" | "model" | "key">("tool");
  const [range, setRange] = useState<"24h" | "7d" | "30d" | "90d">("7d");
  const [dialog, setDialog] = useState(false);
  const [sort, setSort] = useState<"order" | "name" | "needs">("order");
  const [model, setModel] = useState("claude-sonnet-4-5");
  const [query, setQuery] = useState("");
  const [filled, setFilled] = useState("work");
  const [on, setOn] = useState(true);
  const [off, setOff] = useState(false);
  const [look, setLook] = useState<"list" | "cards">("list");
  const [lanOn, setLanOn] = useState(false);
  const [tlsOn, setTlsOn] = useState(true);
  const [picked, setPicked] = useState("");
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

        <Section title="Plans and states">
          <div class="sb-line">
            {LADDER.map((l) => (
              <PlanPill key={l.step} name={l.name} step={l.step} />
            ))}
            <PlanPill name="Enterprise" />
          </div>
          <div class="sb-line">
            <ProviderPlanPill provider="pluxy/claude" plan="Ultra" />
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
          <div id="sb-tab-panel" role="tabpanel" aria-label="Usage by tool">
            <p class="sb-note">Showing usage grouped {tab === "tool" ? "by tool" : `by ${tab}`}.</p>
          </div>
          <div class="sb-line">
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

        <Section title="Inputs and pickers">
          <div class="sb-line">
            <Select
              label="Sort"
              prefix="Sort"
              size="small"
              value={sort}
              onChange={setSort}
              options={[
                { value: "order", label: "Order pluxy uses" },
                { value: "name", label: "Name" },
                { value: "needs", label: "Needs you first" },
              ]}
            />
            <Select
              label="Model"
              value={model}
              onChange={setModel}
              width="240px"
              options={[
                { value: "claude-opus-4-1", label: "claude-opus-4-1", hint: "Max" },
                { value: "claude-sonnet-4-5", label: "claude-sonnet-4-5", hint: "Pro" },
                { value: "claude-haiku-4-5", label: "claude-haiku-4-5" },
                { value: "gone", label: "claude-2", disabled: true },
              ]}
            />
            <Select
              label="Provider"
              size="small"
              disabled
              value="claude"
              onChange={() => {}}
              options={[{ value: "claude", label: "Claude" }]}
            />
          </div>
          <div class="sb-line">
            <Search label="Find an account" value={query} onInput={setQuery} width="220px" />
            <Search label="Find a request" value={filled} onInput={setFilled} width="220px" />
          </div>
          <div class="sb-line sb-fields">
            <label class="field">
              <span class="label">Label</span>
              <input type="text" placeholder="Work laptop" />
            </label>
            <label class="field">
              <span class="label">API key</span>
              <input type="password" value="sk-ant-api03-specimen" aria-invalid="true" />
            </label>
            <label class="field">
              <span class="label">Port</span>
              <input type="number" value="8317" disabled />
            </label>
          </div>
          <div class="sb-line">
            <label class="check">
              <input type="checkbox" checked /> Keep a backup
            </label>
            <label class="check">
              <input type="checkbox" /> Send usage
            </label>
            <kbd>Ctrl</kbd>
            <kbd>K</kbd>
          </div>
          <div class="sb-line">
            <Switch label="Record requests" hint="Kept for 7 days" checked={on} onChange={setOn} />
            <Switch label="Share with this network" checked={off} onChange={setOff} />
          </div>
          <Choices
            label="View"
            value={look}
            onChange={setLook}
            choices={[
              { value: "list", label: "List" },
              { value: "cards", label: "Cards", note: "beta" },
            ]}
          />
        </Section>

        <Section title="Grouped cards" wide>
          <div class="sb-stack">
            <GroupLabel meta="3">Claude</GroupLabel>
            <Group label="Claude accounts">
              <GroupRow
                title="work@example.com"
                sub="Serving · 5-hour 78% left"
                lead={<StateChip tone="good">Serving</StateChip>}
                end={
                  <>
                    <PlanPill name="Max 20x" step="500" />
                    <span class="b-group-meta">2 min ago</span>
                  </>
                }
              />
              <GroupRow
                current
                title="home@example.com"
                sub="Limit used up · back in 48 min"
                lead={<StateChip tone="warn">Cooling down</StateChip>}
                end={<PlanPill name="Max" step="100" />}
              />
              <GroupRow
                title="old@example.com"
                sub="Sign in again to keep using it"
                lead={<StateChip tone="bad">Needs sign-in</StateChip>}
                end={<Button size="small">Sign in</Button>}
              />
            </Group>
            <GroupLabel>Loading</GroupLabel>
            <div class="sb-grid">
              <SkeletonRows rows={3} label="Loading accounts" />
              <div class="sb-stack">
                <Skeleton width="40%" height="14px" shape="line" />
                <Skeleton width="70%" height="12px" shape="line" />
                <Skeleton height="72px" shape="card" />
              </div>
            </div>
          </div>
        </Section>

        <Section title="Older controls">
          <div class="sb-line">
            <OldButton variant="primary">Save</OldButton>
            <OldButton>Cancel</OldButton>
            <OldButton variant="ghost">Skip</OldButton>
            <OldButton variant="danger">Delete key</OldButton>
            <OldButton disabled>Disabled</OldButton>
            <ConfirmButton onConfirm={() => {}}>Remove</ConfirmButton>
          </div>
          <div class="sb-line">
            <Badge tone="ok">Running</Badge>
            <Badge tone="warn">Slow</Badge>
            <Badge tone="danger">Failed</Badge>
            <Badge tone="info">New</Badge>
            <Badge tone="update">Update</Badge>
            <Badge tone="muted">Off</Badge>
          </div>
          <Notice tone="warn">Claude Max 2 is out of quota until 14:20.</Notice>
          <Notice tone="danger">Could not save the settings file.</Notice>
          <Notice tone="info">pluxy keeps a backup before it changes a file.</Notice>
        </Section>

        <Section title="Headings" wide>
          <div class="sb-stack">
            <div>
              <SectionHeading
                count={3}
                action={
                  <Button variant="secondary" icon="plus">
                    New key
                  </Button>
                }
              >
                Keys
              </SectionHeading>
              <Group label="Keys in a card">
                <GroupRow title="Coding tools" sub="Three tools use this computer's pluxy" />
              </Group>
            </div>
            <div class="sb-card">
              <CardHeader meta="3 changes" action={<Button size="small">Review</Button>}>
                What Connect changes
              </CardHeader>
              <p class="sb-pad sb-card-body">
                Read the <a href="#/settings/network">network settings</a> or open{" "}
                <a class="b-entity" href="#/accounts/work">
                  work@example.com
                </a>
                .
              </p>
            </div>
          </div>
        </Section>

        <Section title="Hero" wide>
          <div class="sb-stack">
            <Hero
              icon="globe"
              label="Listening on"
              value="127.0.0.1:8317"
              status={<StateChip tone="good">This computer only</StateChip>}
            />
            <Hero
              icon="devices"
              label="This computer"
              value="e-waste-express"
              status={<StateChip tone="info">2 devices</StateChip>}
            >
              Linux · signed in 3 days ago
            </Hero>
            <Hero icon="tools" label="Coding tools" value="5 installed · 0 connected" />
          </div>
        </Section>

        <Section title="Copy">
          <div class="sb-line">
            <CopyButton value="http://127.0.0.1:8317/v1" name="Copy http://127.0.0.1:8317/v1" />
            <span class="sb-field">
              <span class="mono">sk-pluxy-…4f2a</span>
              <CopyButton value="sk-pluxy-demo" name="Copy the key" />
            </span>
            <CopyButton value="sk-pluxy-demo" text="Copy key" />
          </div>
          <TraceId
            id="trace-1a2b3c4d5e6f7a8b9c0d"
            href="#/settings/logging/failed/trace-1a2b3c4d5e6f7a8b9c0d"
          />
        </Section>

        <Section title="Setting rows">
          <Group label="Setting rows">
            <ToggleRow
              title="Reach from other computers"
              description="Other computers on your network can use this pluxy."
              checked={lanOn}
              onChange={setLanOn}
            />
            <ToggleRow
              title="HTTPS"
              description="Serve pluxy over TLS."
              checked={tlsOn}
              onChange={setTlsOn}
            />
            <ToggleRow
              title="Tailnet"
              checked={false}
              onChange={() => {}}
              disabled="Install Tailscale to share over your tailnet."
            />
            <ControlRow title="Default model" description="Used when a tool names no model.">
              <Select
                label="Default model"
                size="small"
                value={picked}
                onChange={setPicked}
                options={[
                  { value: "", label: "Ask each time" },
                  { value: "claude-sonnet-4-5", label: "claude-sonnet-4-5" },
                ]}
              />
            </ControlRow>
          </Group>
        </Section>

        <Section title="Keys" wide>
          <Group label="Keys">
            <KeyRow
              name="Claude Code"
              masked="sk-pluxy-…4f2a"
              lastUsed="used 2 min ago"
              days={[4, 12, 9, 30, 22, 41, 37]}
              actions={[
                { label: "Copy", icon: "copy", onSelect: () => {} },
                { label: "Rename", icon: "pencil", onSelect: () => {} },
                { label: "Revoke", icon: "trash", danger: true, onSelect: () => {} },
              ]}
            />
            <KeyRow
              name="Codex"
              masked="sk-pluxy-…9b10"
              lastUsed="never used"
              days={[0, 0, 0, 0, 0, 0, 0]}
              actions={[
                { label: "Copy", icon: "copy", onSelect: () => {} },
                { label: "Revoke", icon: "trash", danger: true, disabled: true, onSelect: () => {} },
              ]}
            />
            <KeyRow
              name="Home"
              masked="sk-pluxy-…77c1"
              lastUsed="used yesterday"
              end={<StateChip tone="info">From Home</StateChip>}
              actions={[{ label: "Show", icon: "eye", onSelect: () => {} }]}
            />
          </Group>
          <div class="sb-line">
            <MenuButton
              label="More actions"
              items={[
                { label: "Open Tools", icon: "tools", onSelect: () => {} },
                { label: "Delete", icon: "trash", danger: true, onSelect: () => {} },
              ]}
            />
          </div>
        </Section>

        <Section title="Loading" wide>
          <div class="sb-card sb-pad">
            <SkeletonRows rows={4} header columns={LIST_COLUMNS} label="Reading requests…" />
          </div>
          <div class="sb-grid">
            <div class="sb-card sb-pad">
              <SkeletonRows rows={3} label="Loading keys…" />
            </div>
            <div class="sb-card">
              <StatePane kind="loading" title="Loading accounts…" rows={3} />
            </div>
          </div>
        </Section>

        <Section title="Empty">
          <Empty
            icon="accounts"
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
          <div class="sb-card">
            <StatePane kind="empty" title="No failed requests" mark="checkCircle">
              Failed requests show here with what went wrong.
            </StatePane>
          </div>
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
            <p class="sb-note">~/.claude/settings.json</p>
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
