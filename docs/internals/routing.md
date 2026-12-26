# Routing

How core chooses an account for a request, when it tries another, and what keeps a conversation on
one account. The code is in `internal/route`; `Router.Generate` in `route.go` is the entry point.
[How pluxy routes requests](../user/routing.md) is the user's view, and the
[config reference](../reference/config.md#routing) has the settings.

## Pools

A model name is served by one pool: one provider, and one kind of credential within it.

- The provider is that of the model's highest-`priority` account.
- The kind is the account's `credential.kind` (`oauth` for a sign-in, `api_key`, or an extension's
  own, such as Gemini's `service_account`): the kind of the provider's highest-priority account. At
  equal priority a sign-in or an extension's own kind comes before an API key.

Without a fallback chain, a request falls back only to another account in the same pool. This is
the point of pools: a subscription that runs out of quota never moves a request to an API key that
bills per token. A call that a provider declares only its API keys serve, such as an upload to
OpenAI's or Anthropic's files, leaves its sign-ins out before the pool is chosen (`keepToServers` in
`internal/server/bindings.go`).

Fallback chains are the only way to cross providers, and a chain step that names a `kind` or
accounts is the only way to cross kinds. A chain has at most 8 steps (`MaxChainSteps` in
`chain.go`). A request that names no model, such as Codex's search, may go to any provider, but to
one kind of each.

A request also carries who sent it: its client key and the tools that key belongs to (`Caller` in
`access.go`). An account is a candidate only when the account's `only_for` or `not_for` and the key's own
list both allow it. An account kept for others stays in its pool like one that is turned off, so a rule
never moves a request from a subscription to an API key; the plan and the error name it as
`kept_for_others`. An account outside the key's own list is not there at all for that key, so nothing it
gets names it. A request without a key may not use an account with `only_for`; an extension's own call may
when it names the account.

An account marked `quota_only`, and every account of a quota reader, is never a candidate. Quota
reads and account checks still reach it.

Within the pool, only the free accounts of the highest priority are candidates, and the strategy picks
among them. `soonest-reset`, the default, looks at the longest window that applies to the model (a
model's own counts before a shared one of the same length) and picks the account with the most left
for the time until it resets. It multiplies that by what is left of the windows of a day or less, so
a new conversation does not start on an account about to hit its 5-hour limit and move, losing its
prompt cache. A window that has not started counts as full, with its whole length to go. Resets in the
same hour count as equal, equal accounts take turns, and accounts with no reading come after those
with one.

The reset alone is not enough: `TestAWeekSpendsPlansBeforePaidKeys` plays a week of coding tools on two
computers against plans with 5-hour and weekly limits, and there it paid for more key use than taking
turns, because it filled one account's 5-hour window while the others idled.

## Paid usage is held back

Once an account's plan limits for a model are used up, routing leaves the account out until they
reset, unless the account's `spend_paid_usage` is on (`paidusage.go`). It is off by default.

The paid overflow this holds back is Codex credits and spend limits, xAI's pay-as-you-go and prepaid
balance, and Claude's Extra Usage. These providers bill automatically once the plan runs out, so a
provider that keeps serving is one that keeps charging. When every account for a model is held, the
client gets a usage-limit reply with the reset time. The hold rests on what each provider reports
(usage readings, and for Claude and Codex the headers of every reply), so an account with no reading
yet is not held.

The request that first shows the plan is used up may already have been billed. xAI may also bill for
about a minute until its balance is read again.

## When a request moves to another account

A request moves to another account, or to the next step of its chain, only when the upstream cannot
have run it, or timed out before its first reply byte. Extensions mark this through `Retryable` and
the scope of the error they return (`sdk/statuserror.go`):

- A 503 or 529 (an overloaded upstream) is safe to retry on every provider.
- A rate limit or used-up quota moves on, and blocks the account or model until its reset.
  Codex treats `usage_limit_reached` in either `code` or `type` as a quota limit on both HTTP
  and streams. Reset times can also come from `detail`. For a Claude model-only limit, pluxy
  uses `Retry-After` if the model reset is missing, expired or too far away to trust.
- A refusal is sorted by its error code and words, since one status covers many cases (`llm.RefusalOf` in
  `sdk/llm/refusals.go`). A refusal of what this request needs, such as a 402 that asks for fewer
  `max_tokens` or a 429 for a long context, tries another account and blocks nothing. A policy refusal
  ends the request.
- A 404 for a model the account does not have moves on, and that model stays off the account for 12
  hours. Any other 404 is about something the request names. It may move too, but it only puts the
  account last for that model for up to a minute (`yield.go`).
- A timeout before the first reply byte is safe to retry: at most twice per upstream, then the
  request goes to the next chain step, and at most four times in all (`pause.go`).
- A provider may still run and charge for a request that timed out, so it is never paid for twice
  (`paytwice.go`). Once it has timed out on a paid account, only accounts covered by a plan and servers
  without a key may take it, for the rest of the request: no other paid account, no other pool member,
  and no second try on the same one. A timeout on a plan or a server without a key may still move to a
  paid account. When nothing allowed answers, it ends as `paid_timeout`, which tells the client not to
  retry. Only an `oauth` credential counts as covered by a plan. With `spend_paid_usage` on it counts only while a usage reading shows room in its plan.
  A server without a key has the credential kind `none` and no key in its headers. It counts as paid when
  `models.prices` gives its model a price above zero. Token counts and lookups cost nothing and still
  move on.
- How long that is depends on what giving up would gain (`headerWaitMS` in `internal/host/proxy.go`): a
  minute when another account can take the request, 3 when the silence may be the model thinking, 5
  when nothing else can take it. A minute for all cut good requests, sent them twice and, with one
  account, never let them finish. Gemini, for one, sends no headers until it has thought.
- A 200 stream whose first event is an error is handled as the same HTTP status would be.
  `sdk.RelayStream` and the Codex extension hold a stream's start and keep-alive events until the
  first content, so such an error comes first and the client sees nothing twice.
- A model request whose connection failed is sent once more by the SDK, inside one attempt and on the
  same account, only when the upstream cannot have run the first send
  ([Dropped connections](../reference/protocol.md#dropped-connections)). So after a change of network
  the conversation keeps its prompt cache and the account is not rested. When that send cannot
  connect either, the request may move on. Once it has connected, a failure without an answer does
  not move the request to another account. An answer such as a 429 or 503 still does.
- A model request whose connection was lost when the upstream may have run it (`connection_lost`)
  ends there: no other account, stand-in or pool member gets it, so it is never paid for twice. A
  token count, which costs nothing, still moves on. So does a request to a server without a key, unless
  its model has a price, and its error then says nothing about paying twice.
- Any other 5xx is not retried, because the upstream may have run the request and billed for it.
- A 401 on a sign-in account first renews the credential and retries once.
- A prompt over the model's context window fails that request alone and blocks nothing.

Once any byte of the reply has reached the client, nothing moves; the reply ends with the error.

A stream with no reply after 50 seconds is sent its 200 and keep-alives (`keepStreamOpen`). They are
not part of the reply, so the request can still move. Claude Code 2.1 ends and resends a request that
gets no byte for 5 minutes, and many proxies end one after 1. The 50 seconds are there because the
client loses the status and headers of an error that comes later. Codex 0.180 waits for headers
without a limit, but after them it ends a stream with no event for 5 minutes and does not count
comments, so it gets events. It also ignores an `error` event, so its streams end with
`response.failed`. Its WebSocket has the same limit from the start of a turn, so a quiet turn there gets
`{"type":"keepalive"}` every 15 seconds.

A WebSocket to OpenAI has no sign of its own that the network under it is gone, so during a turn the
`codex` extension pings after 10 to 20 seconds without a byte and ends the turn when no answer comes for
another 20. Otherwise a turn cut in the middle would wait 5 minutes for the idle limit, where an
HTTP/2 stream is ended after 30 seconds by its own pings. An unanswered ping counts only once the same
host has answered one in the quiet of a turn: the pong came, and the turn stayed quiet for another 10
seconds. A server that leaves pings alone while a model thinks, and answers them between frames or
between turns, would otherwise lose every long turn. No ping goes out while the request may still be
uploading (allowed for at 32 KiB a second), while the client has not taken the last event or, to a host
that has not proven itself, before the first frame of the answer.

A provider whose upstream keeps failing (5xx, overloads, timeouts, unreachable) is paused after
`routing.pause_provider_after` failures in a row across the accounts that send to it. After 5 seconds a
single trial request goes through; each trial that fails doubles the pause, up to 5 minutes. The first
pause is short because most stalls are: a long one would keep refusing requests after the provider,
or the user's own network, is back. One
request makes at most `routing.max_provider_attempts` attempts that fail at a provider's upstream.

Requests cut by one dropped connection count toward the pause like one request, not one each, or a
single network blip would pause a healthy provider under many agents. The window for this is 3
seconds (`incidentWindow`): a longer one delays the pause of a provider that never answers, whose
requests time out one after another, and a shorter one splits a drop that connections notice over
several seconds. The cost is that a provider that fails most requests, but not all, is paused late or
never, because any answer resets the count.

A connection that fails within 300 ms (`neverConnected` in `pause.go`) is usually the user's own
network being down, not the provider failing. It blocks the account for 2 seconds each time and is
left out of the pause count, so requests work again within about 2 seconds of the network returning. A
connection that takes longer to fail counts like any other failure: trying it every 2 seconds would
keep delaying requests that another account can answer.

### Accounts that do not answer

After a timeout with no reply, the account rests for a minute, and for up to 5 when the request that
tries it next times out too (`rest.go`). A resting account is used only when no other can take the
request, ahead of priority and the order of a chain. Without this, every new request would first wait out
`header_ms` on the same silent account. Any answer ends the rest. A `transient_error_cooldown_ms` above 0
replaces it.

## Blocks and bans

Cooldowns and blocks are per account, per model or per endpoint. Blocks with more than 30 seconds
left are saved in `state/routing.json` and read back at start; endpoint blocks are not saved.

After three refusals in a row (401, 402, 403, or a provider saying it closed the account), routing
takes an account out (`takeout.go`) and records why. It comes back with a new sign-in or key, `pluxy
account enable`, or when a scheduled try finds it works (`bancheck.go`): after 30 minutes for a refused
sign-in or key, then 1, 2, 4 and every 8 hours; after an hour for a closed account, then less and less
often, up to daily. Core brings back only what it took out. A usage reading that shows room ends a
quota block early.

A used-up limit that may open early, such as Claude's weekly limit of one model, is not blocked until its
reset (`limit_resets_at`). Core shows the reset and tries again after short waits, because credit the
person buys would otherwise go unused for days.

Measure what is left of a block with `route.TimeLeft`, not `time.Until`: Go's monotonic clock can stand
still while the computer sleeps, and a block would then last that much longer.

## Session affinity

Session affinity keeps a conversation on one account, per client key and model, for an hour after
its last request. Providers cache prompts per account, so a conversation that moves pays for its
whole context again.

The session key comes from the first session header or body field the request carries (`sessionKey`
in `internal/server/route.go` lists them). A request with none, which already carries a reply, gets
a key derived from the start of the conversation (`conversation.go`). A conversation with no binding
of its own, or whose bound account cannot serve, tries the account of its parent session, then of
a conversation it continues; the first that can serve wins. The bound account is used while it can
serve; otherwise the conversation moves and is bound where it was served.

A conversation that a chain moved to an API key goes back as soon as an account that is not billed per
token, in an earlier step, can serve. Staying would keep its cache and keep paying for up to an hour
after its last request. Other fallbacks stay where they are.

## Session pins

Affinity keeps a conversation where routing first put it; nobody chooses the account. A pin lets the
person, or an agent for them, choose it (`pins.go`).

- While a session is pinned, each of its requests for a model the account serves goes to that account
  alone, as a request naming it in `X-Pluxy-Account` would. An agent gets what that header gives
  without setting headers on its own tool's requests.
- A request for a model the account does not serve, such as a subagent on another provider, routes as
  usual, so a pin never breaks a session. So does every request while routing cannot see the account
  at all.
- While the account cannot serve a model it does serve, the request fails rather than moves, and the
  error names the pin. A pin that quietly moved would not be a pin.
- A sub-session that names a pinned parent follows the parent's pin unless it has its own.

A pin is routing state, not config. It is kept in memory beside the affinity bindings, at most
10 000, and it ends with an unpin, when its account is removed, when core restarts, or when the
session has been idle for `routing.session_affinity.ttl_ms`, so it never outlasts what affinity would
keep. The agent tools `pin_session` and `unpin_session` find the calling session from what the coding
tool gives its MCP server.

## Model pools

An account's `models` may give one name several upstream models (`pool.go`). Each routing target is
one account and upstream model, so blocks, cooldowns and session bindings are per member. Requests
rotate through the members, and after a retry-safe failure the request tries the same account's next
free member before choosing another account.

## Resources bound to an account

An upstream keeps some things for one account: files, uploads, batches, stored responses, videos and
Gemini's resources. `internal/resources` remembers which account holds each, learned from the replies
that name them, and saves the bindings in `state/bindings.json` (at most 10 000; the least recently
used go first).

- A call on a known resource goes to its account alone. When that account is off or signed out, the
  call fails and the binding stays. When the account is gone, or routing sends it nothing, core
  forgets the binding.
- A call on an unknown resource asks each account in turn, of every credential kind, among the
  providers that serve the endpoint format. An account without it answers a retryable, credential-scoped
  `unsupported`, which is not held against the account.
- A model request that names a known file, cache or previous response goes to its account too. A Gemini
  request that names a cache or file goes only to providers that serve the Gemini API itself, known or
  not: another provider might answer without it.
- A call that creates something sets `route.Request.Once`: core tries again, on any account, only after
  an error that shows the upstream did not run it, so nothing is made twice. None of these providers
  takes an idempotency key, so core also answers a repeated video create itself, by the client's own
  key (`internal/server/createonce.go`).

A Responses request that names `previous_response_id` goes only to an account that can continue a
stored response (`sdk.Extension.StoredResponses`). Any other account refuses it before calling its
upstream, and when none can serve it the client is told to send the whole conversation. Answering only
the new turn would look like success while losing the conversation.

## Explaining a route

`GET /route` (`Router.Plan` in `explain.go`) answers what a request would do without sending one. It
calls the request path's own functions for name matching, targets, the free-now check and the pick,
so a rule changed for requests changes the plan with it. `TestPlanIsTheOrderARequestTries` runs both
side by side. A package's strategy or virtual model is asked only with a preview call, which counts
nothing and keeps no state.
