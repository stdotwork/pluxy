# Feature map

What a pluxy user does, and how to drive each with `pv`.

| Feature | Covers |
| --- | --- |
| [First start](first-start.md) | `pluxy init`, `pluxy serve`, first-run setup, switching from CLIProxyAPI |
| [Client API](client-api.md) | A coding tool's request in each API format, with streaming and errors |
| [Accounts](accounts.md) | Adding, naming, testing and turning off accounts; quota; accounts taken out after refusals; sign-ins from another computer |
| [Routing](routing.md) | Which account a request would reach, and why |
| [Requests, usage and logs](activity.md) | What a request leaves behind |
| [Tools](tools.md) | Connecting coding tools, and giving outside tools pluxy's quota |
| [Extensions](extensions.md) | Installing, trust, updates, commands, UI pieces and the author's dev loop |
| [First-party packages](first-party.md) | Keep the prompt cache warm, Quota alerts, quota-only accounts |
| [Home](home.md) | The first page of the panel and the app |
| [Shell](shell.md) | Navigation, Settings and the command palette |
| [Devices](devices.md) | A home and the computers linked to it |
| [Desktop app](desktop-app.md) | The app itself |

Every recipe starts from a run with `pv build` done, a fresh core of the kind it names, and
`pv doctor` printing `doctor: OK`. Recipes that add accounts or requests change what later recipes
see.

In the panel, find things by ARIA role and accessible name first. Page-specific selectors belong in
`journeys/`.

When you cannot drive an entry point, report the command you tried and what was missing. Do not count
it as covered by another path.
