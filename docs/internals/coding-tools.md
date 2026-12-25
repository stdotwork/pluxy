# Coding-tool setup

How `pluxy tool connect` points a coding tool at core, and puts it back. The user guide is
[user/coding-tools.md](../user/coding-tools.md). Core's side is `internal/core/setup_connect.go`; each
tool has an add-on in [`coding-tools/`](../../coding-tools/README.md) that reads and writes its files.

pluxy edits another program's files only when asked. When core's port changes, the tools still set up
for the old address are listed, and the person updates them (`pluxy tool connect --all`).

## What an add-on does

- It writes the address, a client key made for the tool and the starting models. Every other setting
  stays as written, except one that would send another credential.
- It keeps a copy of the original in `state/tool-data/<add-on ID>/`, and disconnect puts it back: the
  whole file when nobody changed it since, else each changed setting. Core records each connect in
  `state/tools/<id>.json`. A connect that stopped part way is undone the same way. When the tool's
  files are gone, disconnect has nothing to put back and only drops the record. When only the agent
  tools cannot be taken out, it puts the settings back and keeps a record of the agent tools alone.
- It keeps files readable by their owner only, and follows a file or folder that is a link (refused on
  Windows).
- Agent tools go in as a command and never a secret: the absolute path of core's program with
  `mcp --config <core's config file>`. The desktop app moves that path with each update, so core
  checks the entries at start and moves any that point at an old path.

## Files and folders

Each tool's folder is where the tool itself looks. `internal/toolenv` reads the variables that move
it from the `tools.env` setting first and core's environment second, and each add-on repeats the same
rule for its own tool, so a change to one must be made in both.

| Tool | Files | Moved by |
| --- | --- | --- |
| Claude Code | `~/.claude/settings.json`; the MCP server in `~/.claude.json` | `CLAUDE_CONFIG_DIR` |
| Codex | `~/.codex/config.toml`, `auth.json` | `CODEX_HOME` |
| OpenCode | `~/.config/opencode/opencode.jsonc` (or `.json`) | `XDG_CONFIG_HOME` |
| Pi | `~/.pi/agent/`: `pluxy.json`, `settings.json`, `pluxy-models.json`, `pluxy-provider/`, `mcp.json` | `PI_CODING_AGENT_DIR` |
| Oh My Pi | `~/.omp/agent/`: `models.yml`, `config.yml` | `OMP_PROFILE` or `PI_PROFILE`, `PI_CODING_AGENT_DIR`, `PI_CONFIG_DIR` |
| Claude Desktop | `claude_desktop_config.json` and a gateway profile (`~/.config/Claude-3p` on Linux) | |
| Grok Build | `~/.grok/config.toml` | `GROK_HOME` |
| Hermes Agent | `~/.hermes/config.yaml`, or the active profile's | `HERMES_HOME` |
| Gemini CLI | `~/.gemini/.env`, `settings.json`, and a policy file for agent tools | `GEMINI_CLI_HOME` (`.gemini` inside it) |
| Aider | `~/.aider.conf.yml` | |
| Crush | `~/.config/crush/crush.json` | `CRUSH_GLOBAL_CONFIG`, `XDG_CONFIG_HOME` |
| Kilo CLI | `~/.config/kilo/kilo.jsonc` (or `.json`) | `XDG_CONFIG_HOME` |

## The starting model

Connect refuses a model pluxy does not serve, since a tool started on one fails every request. The
aliases a tool resolves itself, such as Claude Code's `opus`, are allowed. Without `--model`, a tool
keeps the models it has while core serves them; otherwise core picks:

1. the most capable model made for the tool, from the tool's own provider first (Claude Code and Claude
   Desktop from `pluxy/claude`, Codex from `pluxy/codex`, Grok Build from `pluxy/xai`, Gemini CLI from
   `pluxy/gemini`), because every tool sees the whole pool and the first matching name could be another
   provider's;
2. else the most capable chat model, by the words in its name (`opus`, `pro`, `max` before none,
   before `mini`, `flash`, `haiku`) and then its version. A tool with no provider of its own takes it
   from the provider most accounts serve.

## Tools with a trap

- **Claude Code.** A file not yet pointed at pluxy gets Claude Code's own models, each replaced by the
  nearest served tier. The tiers are Opus, Sonnet, Haiku and Fable; an empty Fable tier takes a served
  Fable model, if there is one. Connecting again replaces the models core no longer serves, and an alias
  such as `opus` in a tier, because Claude Code sends a tier's model as written. Served models
  whose names hold neither `claude` nor `anthropic` are listed in its `/model` picker
  (`modelPicker`), which would leave them out otherwise. Its MCP servers are in `~/.claude.json`,
  which Claude Code rewrites while it runs, so the add-on takes Claude Code's lock file first.
- **Codex** keeps its built-in provider, so earlier conversations stay listed: connect sets
  `openai_base_url` and switches `auth.json` to API-key mode, leaving the ChatGPT sign-in in the file
  unused. It refuses a config with `cli_auth_credentials_store = "keyring"`.
- **Gemini CLI** gets `modelConfigs.customOverrides` that send its helpers' fixed models (classifier,
  web search, compression) to a served model. It reads `~/.gemini/.env` only in folders it trusts, and
  asks for a sign-in elsewhere.
- **Claude Desktop** takes only Claude model names. With no rows of its own, it gets up to 16 served
  Claude models.
- **OpenCode, Kilo CLI and Grok Build** list every served model (at most 256) with its context window,
  reasoning levels and attachments, since they know nothing about a custom provider's models.
- **Pi** cannot ask before a tool runs, so it runs every agent tool, also the ones that change
  something.

`internal/agenttools` says which agent tools only read. Connect allows those in the tool's own
permission settings; the others still ask.
