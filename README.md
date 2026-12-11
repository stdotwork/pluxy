<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/banner-dark.svg">
  <source media="(prefers-color-scheme: light)" srcset="docs/assets/banner-light.svg">
  <img alt="pluxy" src="docs/assets/banner-dark.svg" width="100%">
</picture>

pluxy (plug + proxy) sits between your coding tools and the AI accounts you pay for. You put your
subscriptions (such as Claude, ChatGPT or Kimi) and API keys into one pool, point every coding tool
(Claude Code, Codex, OpenCode, Pi and the like) at pluxy, and pluxy picks an account for each
request. It serves the OpenAI, Anthropic, Gemini and Codex APIs, translates between them, moves on
to another account when one runs out, and records usage and quota across all of them.

It does what CLIProxyAPI and its desktop app EasyCLIProxyAPI do, rebuilt the way the Pi coding
agent is built: a small, fast core, and everything else an extension you add when you want it. A new
pluxy has no providers installed; you add the ones you use.

pluxy has three parts: **core**, a Go program with the `pluxy` command, made mainly for agents and
scripts; a **web panel** that core serves, for a core on a machine without a screen; and a
**desktop app** that runs a core on its own computer or connects to one elsewhere.

## Where it stands

Core and the provider extensions work: a fresh checkout builds, serves OpenAI- and Anthropic-style
requests (streamed or not) through a pooled account, counts usage, and imports a CLIProxyAPI setup.
Extensions can only be providers so far: Claude, Codex, Gemini, xAI, Antigravity, Kimi, Meta Muse,
Devin and any OpenAI-compatible API. The web panel and the desktop app share one interface: a guided
setup, then Home, Accounts, Usage, Requests, Tools, Extensions and Settings. There is no release yet.
[docs/design/product.md](docs/design/product.md) says where pluxy is going;
[docs/architecture.md](docs/architecture.md) describes the code as it is.

## Quick start

This builds pluxy from source and sends one request through it. You need
[Git](https://git-scm.com/downloads), [Go](https://go.dev/dl/) 1.26.12 or newer and
[Bun](https://bun.sh) 1.4.3. The commands are for Linux and macOS.

Build core with the panel inside it, and the provider extensions beside it:

```bash
git clone https://github.com/stdotwork/pluxy.git pluxy-src
cd pluxy-src/next
go generate ./internal/panel
go run ./cmd/pluxy-pack -out ~/pluxy
go build -o ~/pluxy/pluxy ./cmd/pluxy
```

Start it. The first start writes `config.json` in pluxy's home (`~/.local/share/pluxy` on Linux,
`~/Library/Application Support/pluxy` on macOS; `PLUXY_HOME` names another), listening on
`127.0.0.1:8317`, or a free port when 8317 is taken. The file holds a new client key and the
management key. Leave it running and use a second terminal for the rest.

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
settings (`codex`, `opencode`, `pi` and `omp` work too; `./pluxy client connect claude-code` writes
the file for you):

```bash
./pluxy client show claude-code
```

Send a request with the client key from `config.json`, and see it counted:

```bash
./pluxy model list
curl http://127.0.0.1:8317/v1/chat/completions \
  -H "Authorization: Bearer <client-key>" \
  -H "Content-Type: application/json" \
  -d '{"model": "<model-id>", "messages": [{"role": "user", "content": "Say hello"}]}'
./pluxy usage
```

To keep pluxy running without a terminal on Linux or Windows, stop the `./pluxy serve` above (Ctrl-C) and
install it as your background service, which starts at boot (on Windows, when you sign in) and comes back if it stops:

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
