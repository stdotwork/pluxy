# Panel journeys

Run one with `pv panel journeys/<name>.journey.ts`. It drives headless Chromium with the Playwright in
`ui/` (`bunx playwright install chromium` there, once) and leaves screenshots and ARIA snapshots in
`$PV_RUN/evidence/panel/<name>/`.

| Variable | Effect |
| --- | --- |
| `PV_SCHEME=dark` | Dark mode |
| `PV_WIDTH=<px>` | The window's width; 1280 by default |
| `PV_CHROMIUM=<path>` | A Chromium to use instead of the one Playwright installs |
| `PV_LABEL=<text>` | Added to the evidence folder's name, to keep two runs of a journey |
| `PV_ACCOUNT`, `PV_MODEL` | The account or model, in the journeys that take one |

| Journey | Core | Proves |
| --- | --- | --- |
| `accounts` | `pv up` | The Accounts page lists what core has |
| `accounts-triage` | `pv up -pool` | State filters, sort, and the fix each state offers |
| `add-account` | `pv up` | An account added and named in the panel |
| `all-pages` | `pv up -pool -store -pieces` | Every route, link, palette entry and shortcut opens without an error. Takes about ten minutes |
| `cache-keeper` | [First-party packages](../features/first-party.md) | The "Chats kept warm" card, with no prompt text |
| `commands` | `pv up -commands` | Running and stopping an extension's command |
| `device-health` | `pv up-linked` with one failed request from device-1 | Check a borrowed sign-in from home and open the failed request |
| `device-groups` | `pv up-linked 3` | Create a group, choose its accounts and tool keys and dissolve it, checking the choices through the CLI |
| `guest` | `pv up` | Give a guest access to one fake provider, check another is hidden, then end access |
| `devices` | `pv up-linked` | A home's Devices map, a device's details (`PV_DEVICE` names one), and its usage |
| `extensions-live` | `pv up` | The list follows changes made elsewhere |
| `extensions-look` | `pv up -store -pieces` | Screenshots of the store; changes nothing |
| `extensions-store` | `pv up -store -pieces` | Installing, updating, rolling back and removing |
| `home` | `pv up -pool` or `pv up -first-run` | The populated or the empty Home |
| `local-sign-in`, `remote-sign-in`, `login-proxy` | [`login-lab`](../features/accounts.md) | Browser sign-ins on this computer, from another one, and through a proxy |
| `outside-tools` | `pv up -tools claude,codex` | T3 Code connected to pluxy's quota |
| `package-requests` | [First-party packages](../features/first-party.md) | Requests names the package that made a request |
| `pieces` | `pv up -pieces` | Extension cards, and one with bad data |
| `pieces-consent` | `pv build --bundled --unstamped`, `pv up-bare`, an account | Consent before installing an unverified suggestion |
| `pieces-slots` | `pv up` | What each place for pieces shows |
| `quota-alerts` | `pv up -pool` with the package | Quota notifications |
| `quota-history` | `pv up -pool` | The quota chart on an account |
| `quota-only` | `pv up -pool`, `work-max` set quota-only | The account stays out of totals |
| `reply-quota` | `pv up` | A reply moves an account's quota |
| `request-cost` | `pv up` | A request's cost and time to first token |
| `requests` | `pv up` | Requests that worked and failed, by trace ID |
| `requests-usage` | `pv up -pool` | Filters, costs, breakdowns and history |
| `root-address` | `pv up` | Core's bare address opens the panel |
| `routing-preview` | `pv up` | The picture of the order sends nothing |
| `settings` | `pv up -demo` | Search by meaning, what was changed, Reset and Undo |
| `settings-cas` | `pv up -demo` | A setting changed elsewhere while the page is open |
| `settings-vocabulary` | `pv up -demo`, settings below | The words Settings uses |
| `setup` | `pv up -first-run` | First-run setup |
| `setup-bare` | `pv build --bundled`, `pv up-bare` | Setup with the real picks |
| `setup-cpa` | `pv up -first-run -cpa` | Switching from CLIProxyAPI |
| `shell` | `pv up` | Navigation, Settings, palette, resizing |
| `takeout` | [Accounts](../features/accounts.md) | Accounts taken out after refusals |
| `tools` | `pv up -tools claude,codex` | Connecting and disconnecting a tool |
| `tools-codex-addon` | [Tools](../features/tools.md) | The bundled Codex add-on |
| `tools-none` | `pv up -tools none` | No tools found |
| `window-starts` | [First-party packages](../features/first-party.md) | "Usage window starts" on an account |

`settings-vocabulary` needs:

```bash
pv cli settings -- settings set routing.max_wait_ms=45000 routing.quota_refresh_ms=600000 \
  routing.explain=false usage.max_events=500
```

## Write one

Copy a short journey. Its default export takes a `Journey` ([lib.ts](lib.ts)):

- `step(label, action)` runs a user action, waits for animations and saves the evidence. `softStep`
  records a failure and carries on.
- `core.mgmt`, `core.cli` and `core.chat` read core's side, so each step can compare the page with what
  core holds.
- `note(line)` writes to `journey.log`, beside console errors and failed requests.

Find elements by role and accessible name, then by `data-part`. `ui/e2e/` shows how the repository's
own browser tests find the same elements.
