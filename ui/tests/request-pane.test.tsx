import { expect, test } from "bun:test";
import type { ComponentChildren } from "preact";
import { renderToString } from "preact-render-to-string";
import type { ActiveRequest, UsageEvent } from "../kit/api";
import { traceMode } from "../kit/pages/activity";
import { shownNames } from "../kit/pages/computers";
import { causesOf, RequestCauses } from "../kit/pages/requestCauses";
import { RequestLines } from "../kit/pages/requestLines";
import { RequestPane, type SignIn } from "../kit/pages/requestPane";
import { attemptsOf } from "../kit/pages/requestTimeline";
import { PrivacyContext, privacyMasks } from "../kit/privacy";
import { type Kit, KitContext } from "../kit/ui";

const NOW = Date.parse("2026-11-27T12:00:00Z");
const NAMES: Record<string, string> = { acc_a: "Alpha", acc_b: "Beta" };
const nameOf = (id: string) => NAMES[id] ?? id;

const KIT = { api: {}, host: { prefs: { get: () => null, set: () => {} } } } as unknown as Kit;

const event = (fields: Partial<UsageEvent> = {}): UsageEvent => ({
  seq: 1,
  id: "trace-abc",
  timestamp: new Date(NOW).toISOString(),
  endpoint: "/v1/messages",
  model: "opus-5",
  provider: "pluxy/claude",
  account: "acc_b",
  failed: false,
  status: 200,
  latency_ms: 2200,
  tokens: { input_tokens: 1200, output_tokens: 300, cached_tokens: 1000, total_tokens: 1500 },
  ...fields,
});

const plain = (html: string) => html.replace(/<[^>]+>/g, "").replaceAll("&amp;", "&");
const shown = (html: string) =>
  [plain(html), ...[...html.matchAll(/(?:title|aria-label)="([^"]*)"/g)].map((m) => m[1])].join("\n");
const hidden = (tree: ComponentChildren) =>
  renderToString(<PrivacyContext.Provider value={privacyMasks(true)}>{tree}</PrivacyContext.Provider>);

function Pane(props: {
  e: UsageEvent;
  trace?: "link" | "text";
  linked?: ReadonlyMap<string, string>;
  signIn?: (account: string) => SignIn | undefined;
  identities?: string[];
}) {
  return (
    <KitContext.Provider value={KIT}>
      <RequestPane
        event={props.e}
        linked={props.linked}
        name={nameOf}
        choiceName={nameOf}
        idOf={(id) => id}
        editable={() => true}
        signIn={props.signIn ?? (() => undefined)}
        identities={props.identities}
        trace={props.trace ?? traceMode(props.e, true)}
        onClose={() => {}}
      />
    </KitContext.Provider>
  );
}

test("the cost source is visible without hovering, including for paid extra usage", () => {
  const cost = (fields: Partial<UsageEvent>) =>
    plain(renderToString(<Pane e={event({ cost_usd: 0.0018, ...fields })} />));
  const price = { model: "opus-5", input: 3, output: 15, source: "models.dev" };
  expect(cost({ price })).toContain("Estimated cost$0.0018");
  expect(cost({ device: "studio", cost_estimated: true })).toContain("Estimated cost$0.0018");
  expect(cost({ device: "studio" })).toContain("source unknown");
  expect(cost({ cost_usd: 0, cost_estimated: true })).toContain("Estimated cost$0.00");
  expect(cost({ cost_usd: undefined, account_kind: "api_key" })).toContain("Cost—not recorded");
  expect(cost({ price, account_kind: "oauth", paid_extra: true })).toContain(
    "Estimated cost$0.0018Extra usage",
  );
  expect(cost({ price, account_kind: "oauth" })).toContain("At API prices$0.0018subscription");
  expect(cost({ cost_source: "upstream" })).toContain("Reported cost$0.0018");
});

test("a total without token breakdown or a missing reading does not mean zero tokens", () => {
  const detail = (tokens: UsageEvent["tokens"]) => plain(renderToString(<Pane e={event({ tokens })} />));
  expect(detail({ total_tokens: 42 })).toContain("Tokens42Cost—not recorded");
  expect(detail({})).toContain("Cost—not recorded");
  expect(detail({ total_tokens: 0 })).toContain("Cost—no tokens");
  expect(detail({ input_tokens: 0, output_tokens: 0 })).toContain("Cost—no tokens");
});

function Lines(props: {
  events?: UsageEvent[];
  running?: ActiveRequest[];
  rows?: number;
  ofAccount?: boolean;
  keys?: { id: string; masked: string }[];
}) {
  return (
    <RequestLines
      events={props.events ?? []}
      running={props.running ?? []}
      names={{ account: nameOf, keys: props.keys }}
      now={NOW}
      rows={props.rows}
      ofAccount={props.ofAccount}
    />
  );
}

const rows = (html: string) => html.split("<li").slice(1);

test("a request line opens its request, says a failure once, and names its account unless the page is that account's", () => {
  const ok = renderToString(<Lines events={[event()]} />);
  expect(ok).toContain('href="#/requests?trace=trace-abc"');
  expect(plain(ok)).toContain("Beta");
  const own = renderToString(<Lines events={[event()]} ofAccount />);
  expect(plain(own)).toContain("opus-5");
  expect(plain(own)).not.toContain("Beta");
  const failed = hidden(
    <Lines events={[event({ failed: true, error_code: "rate_limit", status: 429 })]} ofAccount />,
  );
  expect(shown(failed).split("Rate limited").length - 1).toBe(1);
});

test("requests under way come first, repeats are one line, and the list stops at its number of rows", () => {
  const running = [{ id: "r1", started_at: new Date(NOW).toISOString(), model: "opus-5", account: "acc_b" }];
  const events = [
    event({ seq: 9, model: "haiku" }),
    event({ seq: 8, model: "haiku" }),
    event({ seq: 7, model: "sonnet" }),
    event({ seq: 6, model: "opus-5" }),
  ];
  const html = renderToString(<Lines running={running as ActiveRequest[]} events={events} rows={3} />);
  expect(rows(html)).toHaveLength(3);
  expect(rows(html)[0]).toContain('aria-label="Running"');
  expect(plain(`<li${rows(html)[1]}`)).toContain("haiku ×2");
  expect(plain(`<li${rows(html)[2]}`)).toContain("sonnet");
});

test("privacy mode masks an address in a request's model names, on its line and opened", () => {
  const model = "ft:alice.smith@example.com:custom";
  const e = event({
    model,
    served_model: `${model}-2026`,
    tried: [
      { account: "acc_a", provider: "pluxy/claude", model, result: "upstream" },
      { account: "acc_b", provider: "pluxy/claude", model, result: "ok" },
    ],
  });
  for (const html of [hidden(<Lines events={[e]} />), hidden(<Pane e={e} />)]) {
    expect(shown(html)).not.toContain("alice.smith");
    expect(shown(html)).toContain("ft:al***@e***.com:custom");
  }
  expect(plain(renderToString(<Lines events={[e]} />))).toContain(model);
});

test("in privacy mode an opened request masks its key's label, and a key without one shows its masked value", () => {
  const html = hidden(<Pane e={event({ key_id: "k1", label: "Alice laptop key" })} />);
  expect(shown(html)).not.toContain("Alice laptop key");
  expect(plain(html)).toContain("Al***ey");
  const unnamed = hidden(
    <Lines events={[event({ key_id: "k1" })]} keys={[{ id: "k1", masked: "sk-****48" }]} />,
  );
  expect(plain(unnamed)).toContain("Key sk-…48");
});

test("an opened request says the model used only when it is another, its path and its tokens", () => {
  const html = plain(renderToString(<Pane e={event({ served_model: "opus-5-20261101" })} />));
  expect(html).toContain("opus-5-20261101");
  expect(html).toContain("/v1/messages");
  expect(html).toContain("1,200");
  const same = plain(renderToString(<Pane e={event({ served_model: "opus-5" })} />));
  expect(same).not.toContain("Model used");
});

test("one attempt at a fallback shows the model sent and the provider's reply without inventing a failed try", () => {
  const e = event({
    account_name: "Before rename",
    chain_step: 2,
    attempts: 1,
    upstream_model: "fast",
    served_model: "fast-2026",
    why: "only",
  });
  const html = plain(renderToString(<Pane e={e} />));
  expect(html).toContain("Before rename");
  expect(html).toContain("fallback step 2");
  expect(html).toContain("Upstream modelfast");
  expect(html).toContain("Model usedfast-2026");
  expect(html).not.toContain("did not work");
  expect(html).not.toContain("serves opus-5");
});

test("failed fallbacks keep the step name separate from the model sent and mask both", () => {
  const e = event({
    chain_step: 2,
    chain_model: "reserve:alice.smith@example.com",
    upstream_model: "fast:bob.smith@example.com",
    failed: true,
    attempts: 1,
    status: 500,
    why: "only",
    account_name: "Old name",
    tried: [
      {
        account: "public_b",
        provider: "pluxy/claude",
        model: "fast:bob.smith@example.com",
        result: "upstream",
      },
    ],
  });
  const html = plain(renderToString(<Pane e={e} />));
  expect(html).toContain("Tried reserve:alice.smith@example.com at fallback step 2.");
  expect(html).toContain("fast:bob.smith@example.com");
  expect(html).toContain("Old name was the only account for step 2.");
  expect(html).not.toContain("Model used");
  expect(html).not.toContain("public_b:");
  const linked = plain(renderToString(<Pane e={{ ...e, device_name: "Other", tried: undefined }} />));
  expect(linked).toContain("Upstream modelfast:bob.smith@example.com");
  expect(linked).not.toContain("Sent as");
  const masked = shown(hidden(<Pane e={e} />));
  expect(masked).not.toContain(".smith");
  expect(masked).not.toContain("Old name");
  expect(masked).toContain("reserve:al***@e***.com");
});

test("an opened request lists each attempt's account, provider, model and result", () => {
  const html = renderToString(
    <Pane
      e={event({
        tried: [
          { account: "acc_a", provider: "pluxy/codex", model: "gpt-5", result: "rate_limit" },
          { account: "acc_b", provider: "pluxy/claude", model: "opus-5", result: "ok" },
        ],
      })}
    />,
  );
  const items = html
    .slice(html.indexOf('data-part="request-timeline"'))
    .split("</ol>")[0]
    ?.split("<li")
    .slice(1);
  expect(items).toHaveLength(2);
  expect(items?.[0]).toContain('href="#/accounts/acc_a"');
  expect(plain(`<li${items?.[0]}`)).toMatch(/^Alpha\W*ChatGPT \(Codex\)\W*gpt-5\W*Rate limited$/);
  expect(items?.[1]).toContain('href="#/accounts/acc_b"');
  expect(plain(`<li${items?.[1]}`)).toMatch(/^Beta\W*Claude\W*opus-5\W*Succeeded$/);
});

const widths = (html: string) =>
  [...html.matchAll(/class="attempt-bar"[^>]*style="([^"]+)"/g)].map((m) => m[1]);

test("a timed request draws each account at the time it was tried, and says when the first word came", () => {
  const html = renderToString(
    <Pane
      e={event({
        account: "acc_b",
        failed: false,
        status: 200,
        latency_ms: 10_000,
        ttft_ms: 4_000,
        why: "order",
        tried: [
          { account: "acc_a", provider: "pluxy/codex", result: "rate_limit", start_ms: 0, took_ms: 2_000 },
          { account: "acc_b", provider: "pluxy/claude", result: "ok", start_ms: 2_000, took_ms: 8_000 },
        ],
      })}
    />,
  );
  expect(widths(html)).toEqual(["left:0.00%;width:20.00%;", "left:20.00%;width:80.00%;"]);
  expect(plain(html)).toMatch(/Rate limited · 2\.0 s/);
  expect(plain(html)).toMatch(/First word after 4\.0 s/);
  expect(html).toContain('data-phase="waiting" style="width:25.00%;"');
});

test("an attempt pluxy did not time is listed with no bar, and a request no account took has no timeline", () => {
  const old = attemptsOf(
    event({
      latency_ms: 900,
      tried: [
        { account: "acc_a", provider: "pluxy/codex", result: "rate_limit" },
        { account: "acc_b", provider: "pluxy/claude", result: "ok" },
      ],
    }),
  );
  expect(old.map((x) => x.took)).toEqual([undefined, undefined]);
  const [single] = attemptsOf(
    event({ failed: false, account: "acc_a", provider: "pluxy/codex", latency_ms: 900, tried: undefined }),
  );
  expect(single).toMatchObject({ account: "acc_a", result: "ok", start: 0, took: 900 });
  expect(attemptsOf(event({ failed: true, account: undefined, tried: undefined }))).toEqual([]);
});

test("a successful request can have a log even after Log every request is off", () => {
  expect(renderToString(<Pane e={event()} />)).toContain('href="#/failed-requests/trace-abc"');
  const text = renderToString(<Pane e={event()} trace="text" />);
  expect(text).toContain('href="#/failed-requests/trace-abc">Check for a log</a>');
  expect(text).toContain("only if “Log every request” was on.");
  expect(text).toContain('data-part="trace-id"');
});

test("linked requests keep the trace copyable and point to the computer that handled them", () => {
  const device = { device: "opaque-device-id", device_name: "Study laptop" };
  for (const e of [
    event(device),
    untried(device),
    untried({ ...device, left_out: [{ account: "acc_a", state: "needs_login" }] }),
  ]) {
    const html = renderToString(<Pane e={e} />);
    expect(html).not.toContain("#/failed-requests/");
    expect(shown(html)).toContain("Study laptop");
    expect(shown(html)).toContain("Requests → All requests");
    expect(shown(html)).toContain("Find in all requests");
    expect(shown(html)).toContain("Show older");
    expect(html).toContain('aria-label="Copy trace ID trace-abc"');
    const masked = hidden(<Pane e={e} />);
    expect(masked).not.toContain("Study laptop");
    expect(masked).not.toContain(device.device);
    expect(masked).toContain("Requests → All requests");
  }
  const unnamed = renderToString(<Pane e={untried({ device: device.device })} />);
  expect(unnamed).not.toContain(device.device);
  expect(unnamed).toContain("another computer");
  expect(unnamed).not.toContain("#/failed-requests/");
});

const linked = new Map([
  ["computer-id", "Study laptop"],
  ["another-id", "Desktop"],
]);
const reasons = (...events: UsageEvent[]) => renderReasons(events, false);
const renderReasons = (events: UsageEvent[], capped: boolean) =>
  renderToString(
    <RequestCauses
      causes={causesOf(events)}
      linked={linked}
      counted={events.length}
      capped={capped}
      now={NOW}
      accountName={nameOf}
      modelName={nameOf}
      idOf={nameOf}
      onPick={() => {}}
    />,
  );

test("a model unavailable on a linked computer leads to its current accounts only while still linked", () => {
  const missing = untried({
    device: "computer-id",
    device_name: "Study laptop",
    error_code: "not_found",
    status: 404,
    error: "no account serves opus-5. Add a model alias.",
  });
  const pane = renderToString(<Pane e={missing} linked={linked} />);
  expect(plain(pane)).toContain("Tools → Models");
  expect(plain(pane)).toContain("when the request ran");
  expect(plain(pane)).toContain("Check current accounts for Study laptop");
  expect(plain(pane)).not.toMatch(/no account serves|alias|reading the models/i);
  expect(pane).toContain('href="#/devices/computer-id"');
  for (const e of [
    { ...missing, device: "removed-id" },
    { ...missing, device: undefined },
  ]) {
    const gone = renderToString(<Pane e={e} linked={linked} />);
    expect(gone).not.toContain("#/devices/");
    expect(plain(gone)).toContain("Tools → Models");
    expect(reasons(e)).not.toContain("#/devices/");
  }
});

test("answered and failed requests link back to the computer only while it is still linked", () => {
  const failed = event({
    device: "computer-id",
    device_name: "Study laptop",
    failed: true,
    error_code: "rate_limit",
    status: 429,
    attempts: 1,
    tokens: {},
  });
  const answered = event({ device: "computer-id", device_name: "Study laptop" });
  const masked = shownNames(
    [...linked].map(([id, name]) => ({ id, name })),
    privacyMasks(true),
  );
  for (const e of [answered, failed]) {
    const pane = hidden(<Pane e={e} linked={masked} />);
    expect(shown(pane)).toContain("Ran on St***op");
    expect(pane).toContain('href="#/devices/computer-id"');
    expect(shown(pane)).toContain("View in Devices");
    expect(shown(pane)).not.toContain("Study laptop");
    expect(renderToString(<Pane e={e} linked={new Map()} />)).not.toContain("#/devices/");
  }
  for (const e of [event(), event({ device_name: "Study laptop" })]) {
    expect(renderToString(<Pane e={e} linked={linked} />)).not.toContain("#/devices/");
  }
});

test("model guidance only points to a computer shared by every failure in the group", () => {
  const local = untried({ error_code: "not_found", status: 404 });
  const laptop = { ...local, device: "computer-id", device_name: "Study laptop" };
  const desktop = { ...local, device: "another-id", device_name: "Desktop" };
  expect(reasons(local)).toContain('href="#/models"');
  const single = reasons(laptop, { ...laptop, seq: 2 });
  expect(single).toContain('href="#/devices/computer-id"');
  expect(plain(single)).toContain("Study laptop");
  expect(single).not.toContain("#/models");
  for (const events of [
    [local, laptop],
    [laptop, local],
    [desktop, laptop],
    [laptop, { ...laptop, device: undefined }],
  ]) {
    const mixed = reasons(...events);
    expect(mixed).not.toMatch(/#\/(models|devices)|no account has/);
    expect(plain(mixed)).toContain("Open a request");
  }
});

test("a reported attempt still counts when the computer did not send the list of attempts", () => {
  const failed = event({
    device: "computer-id",
    failed: true,
    error_code: "upstream",
    status: 500,
    attempts: 1,
    tokens: {},
    error: "The provider failed.",
  });
  const html = renderToString(<Pane e={failed} />);
  expect(plain(html)).not.toContain("could not send");
  expect(plain(html)).toContain("1 attempt");
  expect(plain(html)).toContain("HTTP 500");
  expect(plain(html)).toContain("The provider failed.");
  expect(plain(renderToString(<Pane e={{ ...failed, attempts: 2, account: undefined }} />))).toContain(
    "2 attempts",
  );
});

test("a group with failures on other computers does not send everyone to this computer's log", () => {
  const local = untried({ error_code: "internal" });
  const remote = { ...local, device: "computer-id" };
  expect(reasons(local)).toContain('href="#/logs"');
  for (const events of [[remote], [local, remote], [remote, local]]) {
    const html = reasons(...events);
    expect(html).not.toContain('href="#/logs"');
    expect(plain(html)).toContain("computer");
  }
});

const inHours = (hours: number) => new Date(Date.now() + hours * 3_600_000).toISOString();
const untried = (fields: Partial<UsageEvent>) =>
  event({ failed: true, status: 503, account: undefined, tokens: {}, error: "from core", ...fields });

test("a model missing from the pinned account does not lead to model setup", () => {
  const e = untried({ status: 404, error_code: "not_found", pinned_account: "acc_a" });
  const pane = renderToString(<Pane e={e} />);
  expect(plain(pane)).toContain("pinned to Alpha");
  expect(plain(pane)).toContain("change the pin");
  expect(plain(pane)).not.toMatch(/No account serves|Tried Alpha|Add a model/);
  const other = { ...e, pinned_account: undefined };
  for (const events of [[e], [e, other], [other, e]]) {
    const summary = reasons(...events);
    expect(plain(summary)).toContain("pin");
    expect(summary).not.toMatch(/#\/models|unavailable here/);
  }
});

test("pin advice belongs to the cause that counted the pinned requests", () => {
  const quota = untried({ status: 429, error_code: "quota", pinned_account: "acc_private" });
  const tried = {
    ...quota,
    seq: 2,
    account: "acc_a",
    tried: [{ account: "acc_a", provider: "pluxy/claude", result: "quota" }],
    pinned_account: "acc_a",
  };
  const missing = untried({ seq: 3, status: 404, error_code: "not_found" });
  const summary = reasons(quota, tried, missing);
  const advice = (html: string, group: string) =>
    plain(html.split(`data-reason="${group}"`)[1]?.split("</button>")[0] ?? "");
  expect(advice(summary, "quota")).toContain("change the pin in your tool or session");
  expect(advice(summary, "quota")).not.toContain("add another account");
  expect(advice(summary, "not_found")).toContain("Check which models");
  expect(summary).toContain('href="#/models"');
  expect(summary).not.toContain("acc_private");

  const pinned = { ...missing, pinned_account: "acc_private" };
  const other = reasons({ ...quota, pinned_account: undefined }, pinned);
  expect(advice(other, "not_found")).toMatch(/could not serve the model.*change the pin/i);
  expect(advice(other, "quota")).toContain("add another account");
  expect(other).not.toMatch(/acc_private|#\/models/);
});

test("mixed causes keep general advice alongside the pin instructions in either order", () => {
  for (const [code, status, general] of [
    ["quota", 429, "reset"],
    ["not_found", 404, "available models"],
  ] as const) {
    const older = untried({ status, error_code: code });
    const pinned = { ...older, seq: 2, pinned_account: "acc_a" };
    for (const events of [
      [older, pinned],
      [pinned, older],
    ]) {
      const text = plain(reasons(...events));
      expect(text).toContain("For pinned requests");
      expect(text).toContain("change the pin");
      expect(text).toContain(general);
    }
    expect(plain(reasons(older))).not.toContain("pin");
  }
});

test("a capped summary limits pin claims to the requests counted", () => {
  const quota = untried({ status: 429, error_code: "quota", pinned_account: "acc_private" });
  const text = plain(renderReasons([quota, { ...quota, seq: 2 }], true));
  expect(text).toContain("Each request counted here was pinned");
  expect(text).toContain("Counted over the last 2 failed requests");
});

test("a pin limits a request even when no account was tried", () => {
  const e = untried({
    status: 429,
    error_code: "quota",
    pinned_account: "acc_a",
    left_out: [{ account: "acc_a", state: "exhausted", until: inHours(1) }],
  });
  const html = renderToString(<Pane e={e} />);
  expect(plain(html)).toContain("pinned to Alpha");
  expect(plain(html)).toContain("change the pin");
  expect(plain(html)).toContain("Alpha: limit used up");
  expect(plain(html)).not.toContain("No account could take it");
  expect(plain(html)).not.toContain("Tried Alpha");
});

test("a request no account could take lists the first one back first, and says who that is", () => {
  const html = renderToString(
    <Pane
      e={untried({
        status: 429,
        error_code: "quota",
        left_out: [
          { account: "Key", state: "other_pool" },
          { account: "Off", state: "disabled" },
          { account: "acc_a", state: "exhausted", until: inHours(3) },
          { account: "acc_b", state: "exhausted", until: inHours(1) },
        ],
      })}
    />,
  );
  expect(plain(html)).toMatch(/No account could take it\. Beta is back first, [^.]+\./);
  const listed = [...html.matchAll(/<li>([^:<]+):/g)].map((m) => m[1]);
  expect(listed).toEqual(["Beta", "Alpha", "Off", "Key"]);
  expect(plain(html)).not.toContain("from core");
  expect(html).not.toMatch(/data-variant="primary"/);
});

test("no account is called back first once another one's time has passed", () => {
  const html = renderToString(
    <Pane
      e={untried({
        status: 429,
        error_code: "quota",
        left_out: [
          { account: "acc_a", state: "exhausted", until: inHours(-1) },
          { account: "acc_b", state: "exhausted", until: inHours(1) },
          { account: "Third", state: "exhausted", until: inHours(2) },
        ],
      })}
    />,
  );
  expect(plain(html)).toContain("No account could take it.");
  expect(plain(html)).not.toContain("is back first");
});

test("a request whose accounts all need sign-in says so, and its main button signs in while one still does", () => {
  const e = untried({
    error_code: "unavailable",
    left_out: [
      { account: "acc_a", state: "needs_login" },
      { account: "acc_b", state: "needs_login" },
    ],
  });
  const now = renderToString(
    <Pane e={e} signIn={(id) => ({ label: "Sign in again", href: `#/accounts/${id}/sign-in` })} />,
  );
  expect(plain(now)).toContain("Needs sign-in");
  expect(now).toContain('href="#/accounts/acc_a/sign-in"');
  expect(plain(now)).toContain("Sign in again: Alpha");
  expect(plain(now)).toContain("pluxy skips the log when it tries no accounts");
  const other = renderToString(
    <Pane e={e} signIn={(id) => (id === "acc_b" ? { label: "Sign in again", href: "#/b" } : undefined)} />,
  );
  expect(plain(other)).toContain("Sign in again: Beta");
  const since = renderToString(<Pane e={e} />);
  expect(plain(since)).not.toContain("Sign in again");
  expect(plain(since)).toContain("Check for a log");
});

test("a request an account refused shows the reason it was given, masked in privacy mode", () => {
  const refused = event({
    failed: true,
    status: 401,
    error_code: "auth",
    error: "No seat left for owner@example.com",
    tried: [{ account: "acc_b", provider: "pluxy/claude", result: "auth" }],
  });
  expect(plain(renderToString(<Pane e={refused} />))).toContain(
    "Reason given: No seat left for owner@example.com",
  );
  const masked = plain(hidden(<Pane e={refused} identities={[]} />));
  expect(masked).toContain("Reason given: No seat left for");
  expect(masked).not.toContain("owner@example.com");
  const named = plain(
    hidden(<Pane e={{ ...refused, error: 'account "Team seat" has no seat' }} identities={["Team seat"]} />),
  );
  expect(named).toContain("has no seat");
  expect(named).not.toContain("Team seat");
  expect(plain(hidden(<Pane e={refused} />))).toContain("Reason given: ***");
});

test("a failed request explains the last account choice and keeps its model private", () => {
  const e = event({
    model: "ft:alice.smith@example.com:custom",
    failed: true,
    status: 503,
    why: "only",
    tried: [
      { account: "acc_a", provider: "pluxy/claude", result: "rate_limit" },
      { account: "acc_b", provider: "pluxy/claude", result: "upstream" },
    ],
  });
  const text = shown(hidden(<Pane e={e} />));
  expect(text).toContain("Beta is the only account that serves ft:al***@e***.com:custom.");
  expect(text).not.toContain("alice.smith");
});

test("a request total is not a measurement of an untimed account or several attempts", () => {
  const e = event({ failed: true, tried: [{ account: "acc_a", provider: "test", result: "upstream" }] });
  expect(widths(renderToString(<Pane e={e} />))).toEqual([]);
  expect(attemptsOf(event({ attempts: 3, device: "laptop" }))).toEqual([]);
  const fast = event({
    failed: true,
    latency_ms: 0,
    tried: [{ account: "acc_a", provider: "test", result: "upstream", took_ms: 1 }],
  });
  expect(widths(renderToString(<Pane e={fast} />))).toEqual([]);
  const shorter = event({
    ttft_ms: 1000,
    tried: [{ account: "acc_b", provider: "test", result: "ok", took_ms: 900 }],
  });
  expect(plain(renderToString(<Pane e={shorter} />))).not.toContain("Replied for");
});
