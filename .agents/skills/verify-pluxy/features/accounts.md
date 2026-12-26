# Accounts

A user sees the accounts pluxy can route to, adds one, names it, tests it and turns it off and on.
Guide: [accounts](../../../../docs/user/accounts.md).

## Add, test, turn off

On a fresh `pv up`:

| Do | Expect |
| --- | --- |
| `pv cli list -- account list` | `local-1`, `alpha-1`, `alpha-2`; health `ok`, source `config` |
| `pv cli methods -- account methods` | `test/alpha` offers `browser`, `device`, `settings` and `api_key` |
| `pv run add -- sh -c 'echo made-up-key \| pluxy account add test/alpha --method api_key --id work --label Work'` | `account Work (work) added`. A key given with `--input` is refused: it is read from standard input only |
| `pv cli test -- account test work` | `ok: ...` with the model and the time it took |
| `pv cli off -- account disable work`, then `account list` | Health `disabled`; `account enable work` brings it back |

Panel:

- `accounts` finds every seeded account on the Accounts page.
- `add-account` adds one through the panel and names it, then reads it back from core.
- `accounts-triage` on `pv up -pool` uses the state filters, the sort and the fix each state offers.
- `pv build --bundled` with `pv up-bare` shows "Add an account" installing a missing AI service first.

An account's row carries `data-status`: `serving`, `cooling`, `exhausted`, `signed_out`,
`key_refused`, `closed`, `unreadable`, `service_stopped`, `off`, `kept_aside`, `quota_only` or
`unchecked`. `pv up -demo` has most of them.

## Tags across providers

On `pv up -pool`, use **Select** to pick Main and Work, then **Tags…** to add Project Atlas.
Reload and choose Project Atlas under **All tags**. **Select › Select shown › Turn off** should
turn off only Main and Work. Check with `pv cli tagged -- account list --tag "Project Atlas"`
and `pv cli off -- account list --health disabled`. Team seat was already off.
With **Hide names** on, check the rows and the open tag filter for the tag name.

## An account taken out after refusals

Three refusals in a row take an account out. Core tries it again on a timer, and a new key brings it
back at once. A request the provider rejects for its content counts for nothing.

This needs a real provider and an upstream that refuses on demand:

```bash
pv build --bundled
export PLUXY_TEST_CHECK_INTERVAL_MS=10000    # retries within seconds instead of minutes
pv up-bare
mkdir "$PV_RUN/upstream"
fake-upstream.py "$PV_RUN/upstream" & echo $! >"$PV_RUN/upstream/pid"
if timeout 10 sh -c 'until [ -s "$PV_RUN/upstream/port" ]; do sleep 0.1; done'; then
  port="$(cat "$PV_RUN/upstream/port")"
  pv cli install -- setup apply --pick pluxy/openai-compatible
  for id in alpha beta; do
    pv run add-$id -- sh -c "echo made-up-$id | pluxy account add pluxy/openai-compatible --id $id --input base_url=http://127.0.0.1:$port/v1"
  done
  pv cli done -- setup done
else
  echo "the fake upstream did not start: fix that before going on" >&2
  false
fi
```

The upstream serves `fake-gpt`. The header `X-Pluxy-Account: alpha` sends a request to that account.

1. `touch "$PV_RUN/upstream/refuse-made-up-alpha"`, then one request: 401. `account list` still shows
   `ok`, with "failed once" under WHY.
2. Two more requests: `needs_login`, "failed 3 times in a row", a retry time, and the command that
   enters a new key. The next pinned request gets 503 `account_signed_out`.
3. The file `broke-made-up-beta` and three requests to `beta`: `banned`.
4. `pv panel journeys/takeout.journey.ts` checks both accounts in the panel.
5. Rename the `refuse-` file and wait for the retry time: the next request answers and `alpha` is `ok`.
6. A request with `max_tokens` 999999 returns 400 and changes no account's health.

Stop the upstream with the PID you saved.

## No secrets in error text

With the same upstream, write a mode such as `echo-key` or `echo-bearer` into
`$PV_RUN/upstream/mode` (`fake-upstream.py` without arguments lists them). Its errors then repeat the
request's key and a made-up token. Search the client's reply, `account list --json`, `log show`, the
request logs and `state/routing.json` for them: core shows `[redacted]` instead.

## Quota

- On a 390 px phone with `pv up -pool`, search Accounts for **Main**. Tap **Check quota** on
  its row. Only Main’s quota should be read and the search should stay in place. **Refresh**
  at the top reads all accounts, including those hidden by the search.
- When one check fails, **Sort › Oldest quota first** brings its service to the top. The row and
  its Overview tile show when pluxy last read the quota. Check it again to clear the warning.
- `reply-quota` on `pv up` adds an account whose replies carry quota, and checks that the reading
  moves with each reply and that the panel does not ask the provider for it.
- `quota-history` on `pv up -pool` installs Quota history and reads its ranges. Compare with
  `pv cli history -- account quota-history work-max --since 30d`.

Readings survive a restart: `pv down`, then `pv up-bare` in the same run.

## Sign-ins from another computer, and sign-in proxies

A browser sign-in started from another computer finishes by pasting the address the browser ended on.
`login-lab` runs a bare core that both 127.0.0.1 (this computer) and 10.9.9.1 (another computer) can
reach. It needs `pv build --bundled` and no core running:

```bash
login-lab bash -c '
  pv panel journeys/local-sign-in.journey.ts
  PV_CORE=remote pv panel journeys/remote-sign-in.journey.ts
  PV_CORE=remote pv panel journeys/login-proxy.journey.ts
  cat "$PV_LOGIN_PROXY_LOG"'
```

The proxy's log must show the token request of the last journey. To make a provider's callback port
busy, hold it in the same command first, such as `python3 -m http.server --bind 127.0.0.1 54545 &`.

To point a provider with its own sign-in servers at a fake outside the lab, start core with
`PLUXY_TEST_LOGIN_HOSTS=1` and give the account its settings through `POST /accounts`. Without that
variable, the settings that move the sign-in addresses are ignored.

## Notes

- The seeded accounts are in the config file, so they take no label.
- An account added to `test/alpha` serves every model the fake provider lists.
