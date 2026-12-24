<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/banner-dark.svg">
  <source media="(prefers-color-scheme: light)" srcset="docs/assets/banner-light.svg">
  <img alt="pluxy" src="docs/assets/banner-dark.svg" width="100%">
</picture>

pluxy (plug + proxy) connects your coding tools to your AI subscriptions and API keys. Point Claude Code,
Codex, OpenCode, Pi or another tool at pluxy once. It picks an account for each request,
keeps a conversation on the same account when it can, and shows which account handled each
request and how much quota is left.

If a subscription runs out, pluxy can try another subscription for the same provider and model.
It only switches to a paid API key if you [set up that fallback](docs/cli.md#routing-and-models).

**There is no published release yet.** [Build from source](#quick-start) to try pluxy now.
The [installation guide](docs/install.md) covers release downloads, updates and removal.

## Quick start

These steps build the proxy (core) with its web panel, providers and coding-tool add-ons.
For the desktop app with its own core, follow the [local build guide](desktop/README.md#the-local-build).

### Build and start core

In a Linux or macOS terminal, use [Git](https://git-scm.com/downloads),
[Go](https://go.dev/dl/) 1.26.12 or newer, [Bun](https://bun.sh) 1.4.3
and [Rust](https://rustup.rs) 1.90 or newer.

```bash
git clone https://github.com/stdotwork/pluxy.git pluxy-src
cd pluxy-src
go generate ./internal/panel
go run ./cmd/pluxy-pack -out ~/pluxy -core
cd ~/pluxy
./pluxy serve
```

Leave this terminal open. On first start, pluxy listens on `127.0.0.1:7589` or the next
free port. To choose the port yourself, use `./pluxy serve -port <n>` on first start.

Open the panel address printed in the terminal and sign in with the **management key**
shown there once. The [config file](docs/config.md#a-first-config) keeps only its hash.
If you lost the key or redirected the output, [make a new key](docs/cli.md#pluxy-key-rotate-management).

### Connect a coding tool

In **Setup**, install the provider you use, sign in or enter its API key, then choose the
coding tool to connect. pluxy can also [bring over a CLIProxyAPI setup](docs/management-api.md#switch-from-cliproxyapi).
If you prefer the terminal, run `cd ~/pluxy` and `./pluxy setup` in a second terminal.

Providers come with the build. Setup installs only the ones you choose. You can use Claude,
Codex, Antigravity, xAI, Gemini, Kimi, Meta Muse, Devin and OpenAI-compatible APIs.

### Check the connection

In a second terminal, have pluxy send a small request using the tool's settings. This example
uses Claude Code. For Codex, replace `claude-code` with `codex`. The request uses your account's quota.

```bash
cd ~/pluxy
./pluxy tool test claude-code
./pluxy usage
```

The test prints the model, account and reply. You can also
[send a request with curl](docs/first-request.md) without changing a coding tool's settings.

Press Ctrl-C in the first terminal to stop core. To run it in the background instead,
stop it first, then run `./pluxy service install` and `./pluxy service status` from
`~/pluxy`. See [background services](docs/cli.md#background-service) for when it starts
on each system.

## What else can I do?

- [Connect or disconnect a tool](docs/cli.md#setup-and-coding-tools), [add another account](docs/cli.md#accounts) or [check usage](docs/cli.md#usage).
- [Use Claude Code Mode with a subscription](docs/cli.md#use-claude-code-mode-with-a-subscription) while ordinary sessions stay on pluxy.
- [Link several computers](docs/link.md) or connect the [desktop app](desktop/README.md) to a remote core.
- Use the OpenAI, Anthropic, Gemini and Codex APIs. pluxy translates requests between them.
- [Build an extension](docs/extensions.md) to add a provider, routing strategy, request hook, command or theme.

See [all documentation](docs/README.md), [how pluxy works](docs/architecture.md) and
[how to build, test and contribute](AGENTS.md).

## Credits and license

pluxy began as forks of router-for-me's [CLIProxyAPI](https://github.com/router-for-me/CLIProxyAPI)
core, [EasyCLIProxyAPI](https://github.com/router-for-me/EasyCLIProxyAPI) desktop app and
[Cli-Proxy-API-Management-Center](https://github.com/router-for-me/Cli-Proxy-API-Management-Center)
web panel, which pluxy has since replaced and which are no longer in this repository. Their MIT
notices, the Pi adapter's in `coding-tools/pi-setup/adapter/`, and the files pluxy keeps or
adapts from them are in [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md). The root license is not
decided yet.
