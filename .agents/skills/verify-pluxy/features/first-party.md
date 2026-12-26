# First-party packages

Packages that come with pluxy and do work of their own.

To install one on a `pv up` core, after `pv build --bundled`:

```bash
pv run install -- sh -c 'f="$(ls "$PV_RUN"/bin/bundled/pluxy-cache-keeper-*.tar.gz)"
  pluxy ext install "$f" --sha256 "$(sha256sum "$f" | cut -d" " -f1)"'
```

## Keep the prompt cache warm

`pluxy/cache-keeper` repeats a Claude chat that asked for the 1-hour prompt cache, so that the cache
does not expire. It leaves out chats with the 5-minute cache.

1. Set up a real provider with a fake upstream ([SKILL.md](../SKILL.md)). Also pick
   `pluxy/cache-keeper`, and add `--input wire_api=messages` to the account.
2. `pv cli minute -- ext settings pluxy/cache-keeper interval_minutes=1`
3. Send two chats to `/v1/messages`, each with its own `x-claude-code-session-id` header and a system
   block with `"cache_control": {"type": "ephemeral", "ttl": "1h"}` in one and no `ttl` in the other.
4. About 90 seconds later, `pluxy usage events` has a row with KEY `package pluxy/cache-keeper` and
   WHY `pinned`.
5. `cache-keeper` checks the "Chats kept warm" card on Overview: one chat, with no prompt text.
   `package-requests` checks that Requests names the package.

### Starting usage windows early

With `start_windows` on, the package sends one small request when an account's usage window resets.
On `pv up` with the package installed:

```bash
pv cli settings -- ext settings pluxy/cache-keeper start_windows=true start_hour=0 end_hour=0 \
  grace_seconds=0.5 hold_seconds=15 'window_choices={"extensions":{"test/alpha":{"model":"fake-model"}}}'
pv run account -- sh -c 'curl -sS -X POST "$PV_BASE/v0/management/accounts" -H "Authorization: Bearer $PV_KEY" -d "{
  \"id\":\"window-check\", \"extension\":\"test/alpha\", \"method\":\"api_key\", \"input\":{\"api_key\":\"made-up\"},
  \"models\":[\"fake-model\"], \"settings\":{\"five_hour_resets_at\":$(($(date +%s) + 75)),
  \"window_starts\":true, \"generate_log\":\"$PV_RUN/generate.log\"}}"'
pv cli quota -- account quota window-check
PV_ACCOUNT=window-check PV_LABEL=before pv panel journeys/window-starts.journey.ts
```

After the reset, the same journey with `PV_LABEL=after` shows `last start <time> with fake-model`, and
`usage events` has the package's request. `tests/e2e/windowstart_test.go` covers moving an old
`routing.ignition` setting into the package.

## Quota alerts

Install `quota-alerts` on `pv up -pool` and run `quota-alerts`: the notifications, and the "Running
low" card. It alerts once per window, so remove and install the package before a second run.

## Quota-only accounts

On `pv up -pool`, run `pv cli only -- account set work-max quota_only=true`, then `quota-only`.
`pluxy model list` and `pluxy route claude-demo-sonnet` leave the account out, and requests go to the
others.
