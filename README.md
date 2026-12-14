<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/banner-dark.svg">
  <source media="(prefers-color-scheme: light)" srcset="docs/assets/banner-light.svg">
  <img alt="pluxy" src="docs/assets/banner-dark.svg" width="100%">
</picture>

pluxy (plug + proxy) sits between your coding tools and the AI accounts you pay for. You put your
subscriptions (such as Claude, ChatGPT, Grok or Google's Antigravity) and API keys into one pool,
point every coding tool (Claude Code, Codex, OpenCode, Pi and the like) at pluxy, and pluxy picks an
account for each request. It serves the OpenAI, Anthropic, Gemini and Codex APIs, translates between
them, moves on to another account when one runs out, and records usage and quota across all of them.

It is built the way the Pi coding agent is built: a small, fast core, and everything else an
extension you add when you want it. A new pluxy has no providers installed; you add the ones you
use. It can also take over a CLIProxyAPI setup, accounts and settings included.

pluxy has three parts: **core**, a Go program with the `pluxy` command, made mainly for agents and
scripts; a **web panel** that core serves, for a core on a machine without a screen; and a
**desktop app** that runs a core on its own computer or connects to one elsewhere.

## Where it stands

A fresh checkout builds and serves requests through pooled accounts; there is no release yet.
Provider extensions cover Claude, Codex, Antigravity, xAI, Gemini, Kimi, Meta Muse, Devin and any
OpenAI-compatible API. Extensions can also add request rules and hooks, routing strategies, quota
readers, cards and charts for the panel and the app, commands and themes, and pluxy comes with a
few, such as Secret guard, Quota alerts and Keep the prompt cache warm. The web panel and the
desktop app share one interface, starting with a guided setup.
[docs/design/product.md](docs/design/product.md) says where pluxy is going;
[docs/architecture.md](docs/architecture.md) describes the code as it is.

## Install on Linux

From a release (none is published yet), `install.sh` installs core for your user in
`~/.local/share/pluxy-core`, linked as `~/.local/bin/pluxy`, with no toolchain and no `sudo`. It
checks the download's signature and SHA-256 first, changes no shell file, and `pluxy uninstall`
removes what it placed. The desktop app comes as an AppImage, a `.deb` and an `.rpm`.
[docs/install.md](docs/install.md) has the options and the steps.

## Quick start

This builds pluxy from source and sends one request through it. You need
[Git](https://git-scm.com/downloads), [Go](https://go.dev/dl/) 1.26.12 or newer,
[Bun](https://bun.sh) 1.4.3 and [Rust](https://rustup.rs) 1.89 or newer (for the coding-tool
add-ons). The commands are for a Linux or macOS shell; CI tests pluxy
on Linux and Windows, and not on macOS at the moment.

Build core with the panel inside it, with the provider extensions and coding-tool add-ons packed
beside it:

```bash
git clone https://github.com/stdotwork/pluxy.git pluxy-src
cd pluxy-src/next
go generate ./internal/panel
go run ./cmd/pluxy-pack -out ~/pluxy -core
```

Start it. The first start writes `config.json` in pluxy's home (`~/.local/share/pluxy` on Linux,
`~/Library/Application Support/pluxy` on macOS, `%LOCALAPPDATA%\pluxy` on Windows; `PLUXY_HOME` names another), listening on
`127.0.0.1:7589`, or the next free port when 7589 is taken. The file holds a new client key and the
management key, shown once on the terminal with the address of the web panel, which you sign in to with it. `./pluxy serve -port <n>`
picks another port. Leave it running and use a second terminal for the rest.

```bash
cd ~/pluxy
./pluxy serve
```

Install a provider and add an account. `./pluxy ext available` lists the providers and
`./pluxy account methods` lists how each one signs in. For an OpenAI-compatible API:

```bash
./pluxy ext install pluxy/openai-compatible
./pluxy account add pluxy/openai-compatible --input base_url=https://api.example.com/v1
./pluxy account test <account-id>
```

`account add` asks for the API key on standard input. Then print what to put in a coding tool's
settings (`codex`, `opencode`, `pi` and `omp` work too; `./pluxy tool connect claude-code` writes
the file for you, and does the same for `opencode`, `pi`, `omp`, `codex`, `hermes`, `grok-build`,
`claude-desktop`, `gemini-cli`, `aider`, `crush` and `kilo`):

```bash
./pluxy tool show claude-code
```

Send a request with the client key from `config.json`, and see it counted:

```bash
./pluxy model list
curl http://127.0.0.1:7589/v1/chat/completions \
  -H "Authorization: Bearer <client-key>" \
  -H "Content-Type: application/json" \
  -d '{"model": "<model-id>", "messages": [{"role": "user", "content": "Say hello"}]}'
./pluxy usage
```

To keep pluxy running without a terminal on Linux, macOS or Windows, stop the `./pluxy serve` above (Ctrl-C) and
install it as your background service, which starts at boot (on macOS and Windows, when you sign in) and comes back if it stops:

```bash
./pluxy service install
./pluxy service status
```

`./pluxy help` lists every command; [docs/cli.md](docs/cli.md) is the reference.

## Read more

- [docs/README.md](docs/README.md): every doc.
- [AGENTS.md](AGENTS.md): how to build, test and change pluxy.

## Credits and license

pluxy began as forks of router-for-me's [CLIProxyAPI](https://github.com/router-for-me/CLIProxyAPI)
core, [EasyCLIProxyAPI](https://github.com/router-for-me/EasyCLIProxyAPI) desktop app and
[Cli-Proxy-API-Management-Center](https://github.com/router-for-me/Cli-Proxy-API-Management-Center)
web panel, which pluxy has since replaced and which are no longer in this repository. Their MIT
notices, the Pi adapter's in `next/app-tools/pi-setup/adapter/`, and the files `next/` keeps or
adapts from them are in [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md). The root license is not
decided yet.
