# Requests, usage and logs

After a request, a user finds it in the list of requests, in the usage totals and in core's log.
Guide: [usage and logs](../../../../docs/user/usage.md).

| Entry point | Shows |
| --- | --- |
| `pluxy usage [--by model\|account\|key\|provider]` | Totals |
| `pluxy events --json --ready --limit 1 --type request.finished --fields type,data.id,lost` | Wait for ready before sending a request, then match its trace ID and check exit 0 |
| `pluxy history --trace <id>` | Copy the full `X-CPA-TRACE-ID` from a reply. Compare the matching requests with `pluxy why <id>`, which explains the newest one. |
| `pluxy usage events` | One row per request: model, account, key, status, tries, cost |
| `pluxy log show`, `pluxy log errors`, `pluxy log request <trace>` | Core's log, recent failures at an account and one request's log |
| Panel: Requests | Each request, with a detail pane that tells how it was routed |
| Panel: Usage | Totals, charts, a breakdown, and saving or adding history |
| Panel: Usage > Filter by computer | On a [home](devices.md), select a computer even before it reports usage. A delay notice links to the offline computer. |
| Panel: Requests > All requests > Search requests | Paste a full trace ID and choose **Find in all requests** to search beyond the loaded rows and filters. **Check for a log** looks for a separate file on that computer. |
| Panel: Requests > Request logs | Enter a trace ID and choose **Open**. If no log is found, **Find request** opens the history with a copyable trace. |
| Panel: Requests > pluxy's log | Core’s log |
| Panel: Settings > History & logs | What is kept, and for how long |

## Journeys

- `requests` on `pv up` sends a request that works and one that fails, finds both by trace ID, opens
  the detail pane and filters to the failed one.
- `requests-usage` on `pv up -pool` covers failure reasons, a subscription's cost, an extension's
  request, cached tokens, the paid total, the breakdown, and saving history and adding it back.
- `request-cost` on `pv up` covers the time to first token and the cost of a request, and a model with
  no price.

## Notes

- With the seeded accounts, `server-error` fails before routing with a 404. List it on an account to
  get an upstream error ([SKILL.md](../SKILL.md)).
- Similar requests in a row are drawn as one line with a count. Open it to reach each request.
- The CLI and the panel show local time. Trace IDs start with UTC time.
- A bare core logs to standard error only, until logging to a file is on.
