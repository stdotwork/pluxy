# Usage, costs and logs

pluxy records every request it serves: the model, the account, the client key, tokens, time to first
token, cost and, for a failed request, the error the client got. The web panel shows the same
records on its Usage and Requests pages.

## See totals

```bash
pluxy usage
pluxy usage --by account --since 7d
pluxy usage --by key --model claude-sonnet-4-6
```

`--by` breaks the totals down by `model` (the default), `account`, `key`, `provider` or `device`.
`--since` takes an RFC 3339 time or a duration such as `24h` or `7d`. `--until` takes an RFC 3339
time. While pluxy keeps individual requests, the totals include requests at or after the start
and before the end. The same rule applies to `since` and `until` in the management API.

Once [individual records expire](#how-long-records-are-kept), pluxy keeps hourly totals.
For those days, a range that covers part of a UTC hour counts the whole hour. For example,
a start time of 10:30 UTC also counts requests from 10:00 to 10:30 UTC.

In the panel, **Usage** answers who used what, when and what it cost:

- Pick a day, 7, 30 or 90 days, and what to count: requests, tokens, **Paid per use**
  (including API keys and paid extra usage), **Covered by plans** (what your subscriptions
  would have cost at API prices, not billed), or failures. The chart breaks it down by tool,
  account, model, provider or computer.
- The dashed line is the time before, on the same weekdays: the week before for 7 days, 5 weeks
  earlier for 30 and 13 weeks earlier for 90. **What changed most** ranks the largest moves against it.
  Both appear once pluxy has kept usage for that long; `usage.keep_days` below sets how long it keeps.
- Click a name to show only that tool, account, model, provider or computer.
- **Will it last until reset?** shows [estimates](accounts.md) for accounts in the results, with
  limits likely to run out first at the top. Each estimate uses the account’s recent pace across
  all tools, even when you filter by tool. Select a limit to see its history in Accounts.
- Select a day or part of its column to open Requests for the same time range.
- Select a cell in **When you work** to open Requests for that hour of the week.

**Today** on Overview, **Day** in Usage and **Today** in Requests start at local midnight.
For example, in Kolkata a request at 00:15 appears in the first column, from 00:00 to 00:30.
The last column runs from 23:30 to midnight. Older versions of core and days with only hourly
totals can include a whole UTC hour at either end.

The 7, 30 and 90 day charts in **Usage** and the daily chart in **Requests** group requests
by local date. Select a column to open the requests for that date. If only hourly totals remain
for an hour that crosses midnight, the chart marks the dates as approximate. It counts that hour
once, on the date it started or on the first date in the range.

Older cores group whole UTC hours. In Kolkata a column can run from 00:30 to 00:30 the next
day, so a request at 00:15 appears in the previous column. Select a column to see its time
range in **Requests**.

**When you work** always groups UTC hours. In Kolkata, selecting Sunday 23:30–00:30 opens
that interval each week, including the first half hour of Monday.

When the clocks change, a cell can include hours with different local start times. On Lord Howe
Island, for example, the first Friday cell covers 00:30–01:30 in winter and 00:00–01:00 in summer.
Select it to see the requests counted in both periods. With an older core, a cell marked “About”
opens the local hour shown, so the requests can differ. Requests only shows individual records
that pluxy still keeps. Imported history and requests still being saved can also affect the count.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../assets/screens/usage-dark.webp">
  <img alt="Usage compares seven days of requests by tool with the previous week and separates pay-per-use costs from usage covered by plans." src="../assets/screens/usage-light.webp" width="100%">
</picture>

Amounts marked `≈` are estimates. A count such as **2 unpriced** beside an amount means
two requests are missing from that cost. They still count toward requests and tokens.
If either period has missing prices, pluxy skips the comparison for that cost. For example,
an account that cost $11 last week and has only unpriced requests this week won’t show
a 100% drop. You can still compare accounts with complete prices.
A hollow circle marks missing prices. Focus a marked day in the chart or an hour in
**When you work** to see how many requests are missing from that estimate.

## Check which accounts cost the most

In **Usage**, clear any account filter and choose **Paid per use**. **Estimated charges by account**
ranks accounts by cost and shows each one’s share of the total. Choose **Show all** to see more
than the first three. Only known prices count. Usage covered by plans stays separate.

To find an account with no known prices, go to **Paid and included**. Choose **Show all**
if there are more than five accounts.

Select an account to open **Requests** for the same period and filters. You’ll see only requests
pluxy still keeps. Imported totals can appear even when there are no individual requests to show.

## Check usage by computer

On a linked computer, **Usage** and **Requests** show the history saved there. Choose **See
what home received** to open the same page on your home, filtered to that computer.
**Usage** keeps the period and measure. Other filters and searches stay on the linked computer.
The browser opens a new tab. The desktop app switches to your home after sign-in.
While your home is offline, reports can arrive later. If the link is online but you
can’t open home history from this panel, check the home address in **Devices**.

On your [home](devices.md#usage), choose **Computer** above the chart to compare computers.
Choose **Filter by computer** to find one, even if it hasn’t reported any requests.
**This computer** shows requests handled by your home.

To start with one account, open **Accounts**, choose the account and select a row under
**Requests by computer**. **Usage** keeps both filters. Choose **Tool** to see which client
keys the tools used. Several tools can share a key. Request and token counts alone
can’t tell you how much of a provider’s quota each computer used.

A linked computer can still serve requests while it’s offline. If it was last seen before the
end of the period, its usage may be delayed. Select its name in the notice to check the connection.
With a tool, account, model or provider filter, the notice only includes computers with matching
records. The notice clears when the computer reconnects. Totals update as its records arrive.

## Check yesterday’s costs

Choose **Yesterday’s costs** on Overview or Usage. From Usage, this keeps your filters,
so you can check one computer, guest or account. You’ll see the model with the largest increase
in paid costs and the hour with the most spending. If spending fell or prices are missing,
pluxy shows the model with the largest known cost instead. If any API prices are missing
for that day, pluxy leaves out the peak hour. Choose **See the model’s requests**
to inspect the requests for that day. Subscription estimates stay separate.

## Spend limits

In **Usage**, choose **Add limit**. Select a client key to cover paid requests made with that key,
or an API account to cover requests from every tool using it. Enter a US dollar amount and choose
**Daily** or **Monthly**. You can set both for the same key or account.

- **Warn** sends an [alert](settings.md#alerts) and lets requests continue.
- **Stop** also leaves that account or key out of new paid requests. A subscription or another
  eligible account can still serve them. If the limit prevents pluxy from serving a request, the
  tool gets HTTP 429 with `spend_limit`.

Choose **Save limit**. The amount starts with priced requests still in the current period’s history.
Daily limits reset at midnight UTC and monthly limits at midnight UTC on the first of the month.
The reset time on the page is local. Edit the limit to change the amount or switch to **Warn**.

### What Stop reserves

pluxy sets aside an estimate before sending a paid request. It checks both the account and the
client key. In **Usage** or `pluxy spending`, **reserved** is money held for requests that have
not settled. Each new request must fit after those holds and the recorded spend. When a reply
reports usage, the recorded cost replaces the hold. A cancellation releases it. If a successful
request never reports usage, or a device never gets to send its record, the estimate stays held
until reset.

For example, with $0.20 left, only two requests estimated at $0.10 each can start together.
If they cost $0.002 each, $0.196 is available afterwards. If both cost $0.12, you go $0.04
over. For requests started under the same limit, the overrun can be as large as the sum of
the amounts by which actual costs exceed their reservations. There’s no fixed dollar maximum
when a provider can charge for work it didn’t describe in advance.

The estimate allows one input token per byte of the request and the requested maximum output
per candidate, or 4,096 output tokens if omitted. pluxy uses the highest applicable cache rate.
Web searches reserve the specified maximum number of calls or one if unspecified. Repeated
tool calls, extra context from the provider and longer replies can cost more. Set an explicit
output limit for tighter control. Stop refuses a paid request without a known model or tier
price or when usage recording is off.

Set a shared limit on the [home](devices.md). Once the rule has synced, the device needs the
home’s approval before starting a covered request. Update all computers together and use the
same prices on each one. Older devices and requests already underway when you add a limit
can still incur charges without a reservation.

Run `pluxy spending` to check what each limit has left and when it resets. For scripts,
`pluxy spending --json` includes the revision needed to [replace the limits](../reference/management-api.md#spend-limits).

## What requests cost

In **Accounts**, open an account and look under **Models it serves**. Each model lists the
input and output prices per million tokens, any separate rates and the source, or why there’s no
price. For a local model you know is free, set both prices to zero.

A cost reported by the provider takes precedence. Otherwise pluxy uses a price you set, then the
models.dev catalogue, refreshed once a day, and every hour while a model you use has no price there yet.
An OpenAI-compatible endpoint may charge a different price from OpenAI for the same name, so it
needs a reported cost or your own rates.

Open a request or run `pluxy why` to see whether the provider reported the cost or pluxy
estimated it from the rates. Totals can include both. In the panel, ≈ marks an estimate.
A question mark beside a cost means at least one request has no recorded cost source.
Older linked computers may send the amount without its source.

- **Cost** (`COST` in a pipe) includes API keys, Vertex service accounts and paid extra usage when the provider’s quota reading shows the plan has run out.
- **Covered** (`SUB AT API PRICES`) is what requests on subscriptions would have cost at the provider's API prices.
  Your subscription did not charge it.
- `no known price` or `no price` means pluxy has no price for the model.

Open a request for the applied rates. For example, a Claude Sonnet 4.6 request with 4,000
ordinary input tokens, 10,000 cache reads, 4,000 five-minute writes, 2,000 one-hour writes,
1,000 output tokens and two web searches costs an estimated $0.077. The [provider
rates](https://platform.claude.com/docs/en/about-claude/pricing) give $0.012 + $0.003 +
$0.015 + $0.012 + $0.015 + $0.020. The 2,000 long writes are part of the 6,000 writes.

The [pricing checks](../internals/pricing.md) list the other examples and where an estimate
can be incomplete.

To price a model the catalogue does not know, such as one on an OpenAI-compatible service, set your
own price in US dollars per million tokens. It applies to requests recorded from then on.

```bash
pluxy settings set models.prices='{"my-model": {"input": 2, "output": 8}}'
```

[config.md](../reference/config.md#models) lists the price fields.

## Find a request

```bash
pluxy requests                 # what runs now, and the last few
pluxy history --last 20
pluxy why                      # the last one that failed
pluxy why 414                  # one of them, by its number in the list
pluxy why claude-sonnet-5-5    # the last one for a model
pluxy usage events --error-code rate_limit --since 1h
pluxy history --trace 20261109061500-3f9a0c2e5b7d4e18
```

`pluxy why` says which accounts a request tried and how each ended, why pluxy chose the one that
answered, which accounts it left out, and what to do about a failure.

To find the same request on another computer, copy its full trace ID and run
`pluxy history --trace <id>` there. Request numbers can differ between computers.
If several WebSocket turns share the ID, `pluxy why <id>` explains the newest turn.

In a pipe, each row of `usage events` (`history` for short) has the request's trace ID (`TRACE`), the same ID that replies carry in a header and that
the panel shows. A failed request shows the error the client was sent and, when the client was told
to wait, when to try again.

**Requests** in the panel starts with what runs now: the tool, the model, what the request waits on and
for how long, with **Cancel** beside it. The dot turns amber when a request has waited 20 seconds for its
first word, or when nothing has come from the provider for 30.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../assets/screens/requests-dark.webp">
  <img alt="The Requests page, filtered to gemini-demo-pro, shows answered and failed requests by day and a timeout in the list below." src="../assets/screens/requests-light.webp" width="100%">
</picture>

Below that, narrow the list to **Failed** or **Slow** requests (20 seconds or longer until the first word),
to today, 7 or 30 days, or to one tool, computer, account, model or provider. The chart shows the same
requests over time: press a day to see its hours, and an hour to see only its requests. **Failed** groups
the failures by cause, and says what to do about each. The arrow keys or `J` and `K` move through the
list, and `Enter` opens a request beside it.

Open a request to see which accounts pluxy tried and why it chose the last one. When pluxy recorded
the timings, the bars show where each attempt fell within the request and when the first word arrived.
Your home can show the number of attempts on another computer without the individual results.

If a different model answered, check the fallback step in **Requests** or `pluxy why`. A step
can use a model alias. Compare the name on that step with the upstream model and the model
the provider reported. Older requests may have only the step number.

If a Chat Completions request succeeded but your tool showed no answer, check the same details.
For replies it can identify, pluxy says whether the assistant returned nothing or only reasoning.
The provider may still count tokens. This check stores no reply text and triggers no retry.

Choose **Nearby requests** to see what else ran on the same computer in the five minutes before and
after the request. The list includes successes even if you filtered by **Failed**. Times with a minus
sign are earlier than **Original**, and times with a plus sign are later. A later success may be a
different task. Choose **Back to original request** to restore the details, filters and search.

If you see **Model not served**, open **Tools** → **Models** on the computer that handled the request.
Its list can differ from your home’s. In **Requests** on your home, choose **View in Devices** to
check which accounts you share with that computer now. If a group includes several computers, open
an individual request first. The accounts available when it ran may have changed.

Open **Requests** → **All requests** and paste the full trace ID into **Search requests**.
Choose **Find in all requests** or press **Enter** to search the history this computer keeps,
even outside your filters. The newest match opens. If several turns share the ID, close the
details to see the list. Choose **Refresh** to check for newer turns. **Back to search**
restores your filters. Other searches cover only the requests already loaded. Choose
**Show older** to search more of them.

<img alt="A trace ID has no matches in the loaded requests. Find in all requests searches the saved history." src="../assets/screens/find-trace.webp" width="390">

For a [linked computer](devices.md#usage), copy the ID from your home and search on the computer
that handled the request. Its logs stay there. On older versions without **Find in all requests**,
clear other filters and use **Show older** until the request appears or the list ends.

The request details show what happened even if there’s no log file. By default, pluxy keeps logs
for the 10 most recent failures at an account. Successful requests and requests refused
before pluxy tried an account, such as an unknown model, normally have no file.

Choose **Check for a log** to look for a file. If the file is missing, **Back to request**
returns to the same turn. You can also paste the trace ID in **Request logs** and choose
**Open**, or run `pluxy log request <trace>`. If a manual lookup finds no file, choose
**Find request** to open the request history.

To save logs for future requests, turn on **Log every request** before sending them.

```bash
pluxy settings set logs.request_log=true
```

A request log holds the prompt and the reply, so it can contain anything you sent. pluxy removes
the keys and tokens it knows of before writing it.

## Watch live

Overview in the panel says how many accounts are ready, what each AI service has left and when it resets, and
marks the accounts answering right now. The list at the bottom says what each request is doing: waiting on a provider and for how long,
being answered by an account, or gone quiet.

```bash
pluxy events --type request.finished
pluxy request list
```

`pluxy events` prints each event as it happens (requests starting and finishing, accounts changing
state, quota readings, config changes) until Ctrl-C. `pluxy request list` shows the requests core is
serving now, and `pluxy request cancel <trace>` stops one. `uploading 45%` means the request is still
going out over your internet connection. When that takes more than 10 seconds, pluxy says that your
upload link is full, in the list, in `pluxy status` and as a notification: such requests are slow,
but pluxy does not give them up while they move. `waiting` means the provider has not started
its reply, and `quiet 40s` that nothing has come from it for that long. A provider that stays quiet before
its reply is given up after a minute when another account can take the request, or after 3 when it is
one that answers only once it has thought, such as Gemini. When no other account can, pluxy waits 5
minutes. That includes a paid account with only other paid accounts beside it
([no answer from a paid account](routing.md#when-an-account-fails)). Large requests get up to a few
minutes more. `routing.timeouts.header_ms` sets one limit for all.

## Core's log

Core logs to standard error. To also keep it in a file, `logs/main.log` beside the config:

```bash
pluxy settings set logs.to_file=true
pluxy logs                     # the last 50 lines
pluxy logs -f                  # and new ones as they come
pluxy logs --problems          # only errors and warnings
```

While pluxy is not running, `pluxy logs` reads the last lines from the file.

`pluxy log errors` lists the error logs. Under the [background service](background-service.md),
core's output also goes to the service's log.

## How long records are kept

| Setting | Default | What it keeps |
| --- | --- | --- |
| `usage.keep_days` | `90` | Days of individual requests on disk. `0` keeps them all. |
| `usage.max_events` | `10000` | Requests kept in memory, where the newest are read fastest. Older ones are read from disk. |
| `usage.max_age_ms` | 24 hours | How long a request stays in memory. |
| `logs.error_logs_max_files` | `10` | Error logs kept. |
| `logs.max_total_size_mb` | `0` | Most space all log files may take; `0` is no cap. |

`usage.enabled=false` stops recording usage.

### When the disk is full

pluxy keeps serving requests when it cannot write its files. `pluxy status` and `pluxy glance` then name
the folder and the reason. Changes to settings and accounts are refused, a sign-in that still works is not
renewed until the new one can be saved, and up to 20,000 usage records wait in memory. Once there is room
again, pluxy saves them by itself. Records still waiting when pluxy stops are lost.

## Export and move usage

On **Requests**, **Save as spreadsheet** exports up to 10,000 of the most recent matching requests.
For all the history pluxy keeps, open **Usage**, expand **Save or add history** and choose
**Save history**. If you see **Download requested**, check your browser’s downloads to make
sure the file finished saving.

```bash
pluxy usage export > usage.csv
pluxy usage export --format jsonl > usage.jsonl
pluxy usage import usage.jsonl
```

The CSV has the same columns as **Save as spreadsheet** on Requests. The JSON lines file holds every kept record with every
field, for moving usage history to another core; importing it again skips the records core already
has.

## Following events from a script

```sh
pluxy events --json --ready --limit 2 --type request.finished --fields type,data.id,data.model,data.status,lost
```

Wait for the first line with `"type":"ready"` before starting work. Core has subscribed at that
point. Each subsequent line is one finished request. The command exits successfully after two.
Omit `--limit` to keep listening. Without `--ready`, JSON output starts at the first change.

`--fields` selects names from each [event](../reference/management-api.md#events) as it arrives.
The ready line always arrives whole when requested. Other events omit missing fields and give
`{}` if none matched. Include `lost` to detect gaps. When it appears or the stream ends, read
the state again. A request's trace ID is `data.id`, distinct from the event's own `id`.
