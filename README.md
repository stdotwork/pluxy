<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/banner-dark.svg">
  <source media="(prefers-color-scheme: light)" srcset="docs/assets/banner-light.svg">
  <img alt="pluxy" src="docs/assets/banner-dark.svg" width="100%">
</picture>

pluxy (plug + proxy) connects your coding tools to your AI subscriptions and API keys. Point Claude
Code, Codex, OpenCode, Pi or another tool at pluxy once. It picks an account for each request,
keeps a conversation on the same account so its prompt cache is reused, moves on when an account
runs out, and shows the quota and usage of every account in one place.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/screens/home-dark.webp">
  <img alt="Overview shows which account needs a new sign-in, today’s requests and costs, remaining quota and recent requests." src="docs/assets/screens/home-light.webp" width="100%">
</picture>

When a subscription runs out, pluxy tries another subscription for the same provider and model. It
never switches to a paid API key or turns on paid credits unless you
[set up that fallback](docs/user/routing.md).

pluxy is a small core plus extensions. Providers, extra routing strategies, request hooks, quota
readers and themes are packages you install when you want them, without a restart. It comes with
a command-line tool, a web panel and a desktop app.

**There is no published release yet.** [Build from source](#quick-start) to try pluxy now.

## Quick start

These steps build core with its web panel, providers and coding-tool add-ons on Linux or macOS. To
build the desktop app with its own core instead, on Windows too, follow the
[local build guide](desktop/README.md#the-local-build).

### Build and start core

Install [Git](https://git-scm.com/downloads), [Go](https://go.dev/dl/) 1.26.12
or newer, [Bun](https://bun.sh) 1.4.3 and [Rust](https://rustup.rs) 1.90 or newer.

```bash
git clone https://github.com/stdotwork/pluxy.git pluxy-src
cd pluxy-src
go generate ./internal/panel
go run ./cmd/pluxy-pack -out ~/pluxy -core
cd ~/pluxy
./pluxy serve
```

Leave this terminal open. pluxy listens on `127.0.0.1:7589`, or the next free port. To choose the
port, start it the first time with `./pluxy serve -port <n>`.

In a second terminal, open the panel in your browser, signed in:

```bash
cd ~/pluxy
./pluxy panel
```

To sign in from another computer you need the **management key** that `pluxy serve` printed. It is
shown only once: the [config file](docs/reference/config.md#a-first-config) keeps only its hash. If you
lose it, `./pluxy key rotate-management --show-key` makes a new one.

### Connect a coding tool

In the panel's **Setup**, sign in to an AI account or enter its API key. If pluxy on another
computer already has your accounts, select **Use accounts from another computer** and
[link to your home](docs/user/devices.md#connect-a-second-computer). Once an account is ready,
select **Choose tools**, then **Connect** beside your coding tool.

From a terminal, run `./pluxy setup` in `~/pluxy` instead. Already
using CLIProxyAPI? pluxy can [bring your setup across](docs/user/switching-from-cliproxyapi.md).

Providers that come with pluxy: Claude, Codex, Antigravity, xAI, Gemini, Kimi, Meta Muse, Devin and
any OpenAI-compatible API. Setup installs only the ones you pick.

### Check the connection

In the panel, select **Check connection**. On the **Done** screen, pluxy tests the settings it
saved for your tool or asks you to send a message yourself. A test uses your account's quota.
If the panel shows an answer, you can skip the terminal test below.

To check the whole connection, restart your coding tool if it was open and send it a message.
[Codex may also need its background server restarted](docs/user/coding-tools.md#connect-a-coding-tool).

To test the saved settings from the second terminal, run these commands. For Codex, replace
`claude-code` with `codex`. For OpenCode, use `opencode`.

```bash
cd ~/pluxy
./pluxy tool test claude-code
./pluxy usage
```

The test prints the model, account and reply. To try a request without touching a tool's
settings, [send one with curl](docs/user/first-request.md).

Press Ctrl-C in the first terminal to stop core. To keep it running in the background, see
[background service](docs/user/background-service.md).

## Learn more

- [Connect coding tools](docs/user/coding-tools.md), [add accounts](docs/user/accounts.md) and
  [choose how requests are routed](docs/user/routing.md)
- [Check usage and failed requests](docs/user/usage.md)
- [Reach pluxy from other computers](docs/user/remote-access.md), or
  [link devices](docs/user/devices.md) that share your accounts
- [Use the desktop app](docs/user/desktop-app.md)
- [Install extensions](docs/user/extensions.md), or [write one](docs/develop/extensions.md)
- [Call the API](docs/reference/client-api.md) in OpenAI's, Anthropic's or Gemini's format, for any
  model

All documentation is indexed in [docs/README.md](docs/README.md). To work on pluxy, read
[CONTRIBUTING.md](CONTRIBUTING.md).

## Credits and licence

pluxy began as forks of router-for-me's [CLIProxyAPI](https://github.com/router-for-me/CLIProxyAPI)
core, [EasyCLIProxyAPI](https://github.com/router-for-me/EasyCLIProxyAPI) desktop app and
[Cli-Proxy-API-Management-Center](https://github.com/router-for-me/Cli-Proxy-API-Management-Center)
web panel, which pluxy has since replaced. Their MIT notices, and those of the other code pluxy
keeps or adapts, are in [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md). pluxy's own licence is
not decided yet.
