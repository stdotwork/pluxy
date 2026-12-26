# Extensions

Everything pluxy does beyond its core comes in packages: providers, coding-tool add-ons, themes,
rules that check requests, routing strategies, cards on the panel's pages and commands. You install
the ones you want, while pluxy runs.

```bash
pluxy ext available                 # what you can install
pluxy ext install pluxy/quota-alerts
pluxy ext list                      # what is installed, and its state
```

**Extensions** in the panel groups them by what they do for you. Each one you have shows where it
appears and whether it works, with a switch to turn it off. Its version and the memory it uses are
on its own page. The
ones you can add are below them with **Install** and who vouches for them. Press one for what it adds,
what it can see and do, its settings, updates and **Remove**. Providers are covered in [Accounts](accounts.md) and
coding-tool add-ons in [Connect a coding tool](coding-tools.md). To make a package of your own, see
[Write an extension](../develop/extensions.md).

## Packages that come with pluxy

Besides the providers:

| Package | What it does |
| --- | --- |
| Secret guard (`pluxy/secret-guard`) | Removes API keys and access tokens from requests before they leave your computer |
| Top models today (`pluxy/daily-summary`) | Home ranks your five most requested models since midnight. Pick one to see its failed requests, or all its requests if none failed |
| Quota by provider (`pluxy/quota-pool`) | Home shows the average quota used by accounts with readings for each provider and limit, plus the next reset. Open Accounts to refresh readings |
| Reply speed (`pluxy/reply-speed`) | Usage charts how long successful replies took to start over the last 24 hours. The median is the middle wait and 95% of waits were at or below the 95th percentile each hour |
| Quota alerts (`pluxy/quota-alerts`) | Tells you when an account's limit is running low, used up and back |
| Quota history (`pluxy/quota-history`) | Charts on each account's page how its limits filled and reset over the last 30 days |
| Keep the prompt cache warm (`pluxy/cache-keeper`) | Keeps Claude chats' prompt cache from running out while you are away ([below](#keep-the-prompt-cache-warm)) |
| Ollama Cloud (`pluxy/ollama-quota`), Z.ai (`pluxy/zai-quota`) | Show the quota of an Ollama Cloud or Z.ai GLM Coding Plan account. They serve no requests |

Install these cards from **Extensions**. Top models today and Reply speed use only the recent
requests pluxy still holds in memory. An early request may have dropped out even when it still
counts in Usage totals. The day starts at midnight on the computer running pluxy. Missing token
counts and missing start times are left out. Quota by provider runs no program.

Setup suggests Secret guard and Keep the prompt cache warm. Packages that come with pluxy are updated
together with it.

## Install from elsewhere

In **Extensions**, choose **Add** beside search. Pick **Link**, **Folder** on the computer
running pluxy, or **File** to upload an archive from this computer. Choose **Try it** to
keep it only until pluxy stops, or **Install** to keep it.

```bash
pluxy ext install acme/themes                                        # a configured registry
pluxy ext install acme/themes@1.0.0                                  # one release of it
pluxy ext install https://example.com/pluxy/index.json acme/themes   # a registry, once
pluxy ext install github:acme/pluxy-themes@v1.0.0                    # a GitHub release
pluxy ext install git+https://git.example.com/acme/themes.git#v1.0.0 # a git repository
pluxy ext install ./acme-themes                                      # a folder
pluxy ext install ./acme-themes-1.0.0.tar.gz                         # a package file
```

To add a registry for good, list it under [`packages.registries`](../reference/config.md#packages).
`pluxy ext try <source>` installs a package only until pluxy stops, and `pluxy ext keep <id>` keeps it.

A package stays tied to the source it came from; `--replace` moves it to another. Folders and git
repositories are read on core's computer. A folder is copied, so later edits change nothing until you
install it again.

## Trust

`pluxy ext list` shows how far each package is vouched for:

- **Verified by \<name\>**: a key you trust signed its registry, and the registry marks the package as
  verified.
- **Comes with pluxy**: it is part of this build of pluxy.
- **Unverified**: anything else, including a registry signed by a key you do not trust, and every git
  repository, folder and package file.

An extension is not sandboxed. Its program runs as you and can read your files, including every
account's sign-in and the key that manages pluxy. So before installing an unverified package, pluxy
shows what it is and what it asks for, and asks you to agree.

Open **Check the SHA-256 checksum** before you agree. For a package file, compare all 64
characters with the checksum the author shared through a channel you trust. Cancel if they
differ. A match tells you the file is identical. You still need to trust the author.

A script or agent without a terminal agrees in two runs. The first installs nothing, exits 6 and shows
the package with its digest. If it is the package you meant, the second names that digest:

```bash
pluxy ext install ./my-package
pluxy ext install --sha256 <digest> ./my-package
```

If the package changed in between, its digest no longer matches and nothing is installed.

`pluxy ext keys add <name> <key>` trusts a publisher's key. The packages that a registry signed with it
marks `verified` or `pick` then show as verified, except those tagged `cloaking` or `filter-rewrite`.
The key changes nothing for the registry's other packages.

pluxy never starts a package whose files changed after you installed it.

## Updates

```bash
pluxy ext update --check       # list what is offered
pluxy ext update               # install every update offered
pluxy ext update acme/themes   # only this package
pluxy ext rollback acme/themes # back to the version before
pluxy ext pin acme/themes      # stay on this version
```

- pluxy checks for updates only when you ask. `pluxy settings set packages.update_check=true` checks
  once a day, and also turns off packages their registry has revoked. With `packages.auto_update` on
  too, it installs updates of verified packages by itself.
- A revoked package cannot be turned on again until you install a release that is not revoked, and
  pluxy does not go back to a revoked version.
- pluxy keeps one earlier version of each package. When a new version keeps crashing within 10 minutes
  of its install, pluxy goes back to the earlier one by itself, and `pluxy ext list` says why.
- Packages from git, a folder or a file are not checked. Install them again to update them.

## Settings

```bash
pluxy ext settings pluxy/quota-alerts
pluxy ext settings pluxy/quota-alerts low_percent=10
```

The panel shows a form for the same settings when you open the extension.

## Commands packages add

`pluxy ext commands` lists the commands that enabled packages add. Run one as `pluxy <name>`. It runs
on core's computer and cannot read standard input. Everything after the name goes to the command, so
put pluxy's own flags before it. When two packages add the same name, or pluxy has a command of that
name, use `pluxy ext run <package> <command>`.

## Turn off or remove

```bash
pluxy ext disable acme/themes   # pluxy ext enable turns it on again
pluxy ext remove acme/themes
```

Removing a package deletes its files, settings and data. A provider's accounts stay, and work again
once you install it again. Before you remove a coding tool's add-on, disconnect the tool.

## Keep the prompt cache warm

Anthropic drops a 1-hour prompt cache when nothing has read it for an hour, and the next message then
pays for the whole context again. `pluxy/cache-keeper` prevents that: while a chat's last message is
less than `keep_hours` old, it sends the chat's last request again every `interval_minutes`, asking for
one token of output, so the cache is read and its hour starts again.

It keeps only Claude chats that use the 1-hour cache, as Claude Code does on a subscription, and leaves
out subagents and chats with a fixed thinking budget. Its card on Overview lists the chats it keeps, without their prompts. The requests it
sends count toward your quota, and show in Usage under the package's name.

It can also start an account's next 5-hour usage window as soon as the last one resets, so the window
is running, and resets sooner, by the time you start work. Turn that on with `start_windows=true`.

| Setting | Default | What it does |
| --- | --- | --- |
| `keep_chats_warm` | `true` | Keep chats' prompt cache warm |
| `max_chats` | `4` | Chats kept at once, 1 to 32 |
| `keep_hours` | `2` | Hours after a chat's last message that it is kept, 0.25 to 24 |
| `interval_minutes` | `50` | Minutes between requests, 1 to 59 |
| `start_windows` | `false` | Start usage windows early |
| `start_hour`, `end_hour` | `7`, `22` | The local hours between which windows are started |
| `end_grace_minutes` | `30` | Minutes after `end_hour` a window may still start |
| `grace_seconds` | `3` | Wait after a window resets before starting the next |
| `retry_minutes`, `backoff_multiplier` | `5`, `3` | Wait after a failed start, multiplied for each further failure |
| `max_failures` | `3` | Failures in a row that pause a window until the next `start_hour` |
| `hold_seconds` | `60` | Wait after a start before checking that the window runs |
| `window_choices` | empty | Which accounts to start windows for, as JSON. Empty: every account with a 5-hour window |

`window_choices` takes
`{"extensions": {"pluxy/claude": {"model": "...", "windows": {"<window ID>": "<model>"}}}, "accounts": {"<account ID>": {"enabled": false, "model": "..."}}}`:
only the providers and accounts it names, an account's entry winning over its provider's.

## Ollama Cloud and Z.ai quota

These two packages only show quota. Add an account with the service's API key:

```bash
pluxy ext install pluxy/ollama-quota
pluxy account add pluxy/ollama-quota
```

To serve requests from the same service, add its key to `pluxy/openai-compatible` as well.
