# How pluxy routes requests

For each request, pluxy picks an account that serves the requested model, sends the request, and
moves on to another account when that one fails or runs out. This page explains how it chooses and
how to change it. The keys named here are in [config.md](../reference/config.md#routing), and
`pluxy settings set` changes them while pluxy runs.

## Which accounts serve a model

A model is served by one provider's accounts of one kind: subscription sign-ins, API keys, or a kind
the provider defines. pluxy never mixes kinds for a model, so a subscription running out never
starts spending an API key. The kind is that of the highest-`priority` account serving the model; at
equal priority, a sign-in comes before an API key. To use API keys once subscriptions are out, add a
[fallback chain](#fallback-chains).

Within that pool, only the accounts of the highest priority are used. Lower-priority accounts take
over while every higher one is blocked.

To see what a request would do now, without sending one:

```bash
pluxy route claude-sonnet-4-6
```

It lists the accounts in the order they would be tried, with why, and each account left out with its
reason and when it comes back. Some accounts may be [kept for some tools](accounts.md#who-may-use-an-account):
`--for codex` answers for Codex.

In the panel, **Accounts › Order & fallbacks** draws the same answer. Pick a tool or a model, and it
shows each account in turn, why it is there, which ones are resting and until when, and what happens
when they are all out. Drag an account, or use its arrows, to change the order. Under "Use one, then
the next" you can put it anywhere. Under the other strategies pluxy orders the accounts itself, and
you can say which one is always first or comes last. **Then use** your API key adds the fallback
chain for that model.

The panel checks the order every 15 seconds while the page is visible. If a check fails, the clock
beside the answer marks the last order it could read. Choose **Try again** to check before you
change the order.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../assets/screens/order-dark.webp">
  <img alt="The Order &amp; fallbacks tab shows why pluxy tries Work before Home for claude-demo-sonnet and keeps the paid API key aside." src="../assets/screens/order-light.webp" width="100%">
</picture>

## Strategies

The strategy decides which free account goes first:

| Strategy | In the panel | What it does |
| --- | --- | --- |
| `soonest-reset` | Use the one with most to spare | Default. Uses the account with the most quota left for the time until it resets, so less goes unused, and avoids one about to hit its 5-hour limit. Accounts with no usage reading (most API keys) take turns after those with one. |
| `round-robin` | Spread evenly | Each request goes to the next account in turn. |
| `fill-first` | Use one, then the next | Uses the first account until it runs out, then the next. |
| `least-active` | Use the least busy | Sends each request to the account serving the fewest requests now. |
| `weighted` | Spread by weight | Takes turns in proportion to each account's `weight`. |

```bash
pluxy strategy list
pluxy settings set routing.strategy=round-robin
```

Packages can add strategies, named `<package>/<strategy>`. When a package's strategy fails or is too
slow, that request is routed with `soonest-reset`.

## Conversations stay on one account

pluxy keeps each conversation on the account it started on, so the provider's prompt cache keeps
working. It recognises a conversation by the session ID the tool sends (Claude Code, Codex, OpenCode,
Kilo Code and others do), or, for a tool that sends none, by the start of the conversation.
Subagents that send their parent's session ID share its account. When the account runs out, the
conversation moves once and stays where it moved, except that one a fallback chain moved from a
subscription to an API key goes back once the subscription has quota again.

A conversation keeps its account for an hour after its last request
(`routing.session_affinity.ttl_ms`). Turn this off with
`pluxy settings set routing.session_affinity.enabled=false`.

### Pin a session to one account

To send every request of a session to one account, pin it:

```bash
pluxy session pin "$CLAUDE_CODE_SESSION_ID" <account>
pluxy session pins
pluxy session unpin "$CLAUDE_CODE_SESSION_ID"
```

While pinned, the session's requests for models the account serves go only to that account, and fail
instead of moving while it cannot serve. A request for a model the account does not serve routes as
usual. A pin ends when you unpin it, when the account is removed, when core restarts, or after the
session has been quiet for `routing.session_affinity.ttl_ms`. An agent can pin its own session with
the `pin_session` [agent tool](coding-tools.md#give-an-agent-pluxys-tools).

After `/clear`, Claude Code has a new session ID, and the agent tools it started earlier still hold the
old one. Tell the agent to pass its current `$CLAUDE_CODE_SESSION_ID` to `pin_session`.

## Fallback chains

In **Accounts › Order & fallbacks**, choose **Then use another model**. Keep the requested model
first, pick the model to try next, then choose **Save**. The order above shows when pluxy would
move to that step. Use **Change the fallback** to edit the steps.

A fallback chain lists what to try, in order, for a model name. Each step names a model and,
optionally, a provider, a kind of access and accounts:

```bash
pluxy chain set claude-sonnet-4-6 claude-sonnet-4-6 claude-sonnet-4-6+api_key
pluxy chain list
pluxy chain remove claude-sonnet-4-6
```

This chain tries the subscription accounts first, then any API-key account, including ones you add
later. A step is `model[@provider][+kind][:account,account]`:

| Step | Uses |
| --- | --- |
| `gpt-5` | The accounts that would serve `gpt-5` without a chain. |
| `gpt-5@pluxy/openai-compatible` | That provider's accounts. |
| `claude-opus-4-7+api_key` | Every API-key account that serves the model. |
| `gemini-2.5-pro:work,home` | Only the accounts `work` and `home`. |
| `llama3:8b@` | A model whose name holds a colon: end it with `@`. |

A request moves to the next step when every account of a step is out, blocked or failed. A chain has
at most 8 steps.

## Model names

- An account's `models` and `model_alias` rename models: clients ask for the alias, the upstream gets
  its own name. `fork` serves both names.
- `prefix` makes clients ask for `<prefix>/<model>`, to choose one account's copy of a model.
- Several `models` entries of one account with the same alias and different upstream models make a
  **model pool**: requests take turns over them, and a member that fails is skipped.
- A model name may end in a thinking level, such as `gpt-5(high)` or `claude-sonnet-4-6(8192)`.
- Model names match in any letter case.

The details are in [config.md](../reference/config.md#accounts). Packages can also add virtual
models, whose router picks a real model for each request; `pluxy model list` marks them `virtual`.

## When an account fails

On a linked computer, pluxy can wait for your home to renew a sign-in. The request keeps its
place in the fallback chain. Waiting uses no try, but sending the request with the new sign-in
counts toward the same `routing.max_attempts` limit. If the provider refuses the new sign-in too,
pluxy stops trying that account for this request.

- **Rate limits and used-up quota**: the account rests until the time the provider gave, then serves
  again. pluxy reads each account's usage regularly, so a reset is noticed.
- **Server errors and timeouts**: the account rests for a moment, from 1 second to 1 minute,
  doubling. After 5 failures in a row at one provider's server (`routing.pause_provider_after`),
  pluxy pauses that provider for 5 seconds, then lets one request through to test it. Each test that
  fails doubles the pause, up to 5 minutes.
  Overview then says that the provider is failing, since when, and whether others work. There you can send
  its requests to another provider's model until it recovers. The same from a terminal is
  `pluxy outage list`, then `pluxy outage stand-in <provider> <model>`. It ends by itself when the
  provider answers again; `pluxy outage end <provider>` ends it now. A model whose accounts are paid API
  keys says **paid per use** before you choose it, and one you chose on a subscription never moves to an
  API key by itself. Accounts kept for other tools, and a key's own limits, count for it too.
- **No answer**: after a request that times out without a reply, the account goes last for a minute, and
  for up to 5 minutes if it happens again. Until it answers, pluxy uses it only for requests no other
  account can take. This comes before priority and the order of a fallback chain, so requests may go to
  a chain's next model meanwhile. It does not apply when you set `routing.transient_error_cooldown_ms`.
- **No answer from a paid account**: the provider may still run the request and charge for it, so pluxy
  never sends it to a second paid account. A subscription or a server without a key, such as Ollama or
  LM Studio, may still answer it. If none can, the request fails with `paid_timeout`, and whether to send
  it again is up to you. API keys are paid accounts, and so is a subscription with `spend_paid_usage` on
  unless pluxy can see room in its plan. A server without a key is paid only when you gave its model a
  price in [`models.prices`](../reference/config.md#models).
- **No connection**, such as when your network drops: when a connection fails at once, the account
  rests for 2 seconds at a time and the provider is not paused, so requests work again soon after
  your network is back.
- **A model the account does not have**: pluxy sends that model to other accounts for 12 hours, and the
  account goes on serving its other models. `pluxy account test <id> --model <model>` asks again sooner.
- **One model's own limit**, such as Claude's weekly limit of one model: the account list shows when it
  resets. pluxy keeps trying the model until then, since credit you add can open it sooner.
- **A refused sign-in or key**: after three refusals in a row, the account is taken out and tried
  again after 30 minutes, then less and less often. A new sign-in or key brings it back at once.

`pluxy account list` shows each account's state and the fix. `pluxy account clear <id>` ends its
rest at once. Time your computer sleeps counts toward every wait.

When every account for a model is out of quota, the request fails with the time quota comes back.
With `routing.quota_response_mode=retryable`, the client gets a plain 429 with `Retry-After`
instead, which tells it to retry. When the accounts wait because the provider failed, the client gets a
503 with the provider's last error.

pluxy does not spend paid extra usage once a plan's limits are used up, unless you allow it per
account; see [Paid usage](accounts.md#paid-usage).

## Ask for one account

A request with the `X-Pluxy-Account` header (an account ID or public ID) goes only to that account.
`pluxy route <model> --account <id>` shows what it would do.

## Response headers

Replies carry `X-Pluxy-*` headers that name the account and model that served them, and errors
carry a `pluxy` member explaining what routing tried ([client-api.md](../reference/client-api.md#reply-headers-and-errors)).
`pluxy settings set routing.explain=false` leaves them out.
