# Connect a coding tool

pluxy points a coding tool at core by writing the tool's own settings file: the address, a client
key made for that tool, and the models it starts with. pluxy keeps a copy of the file and puts it
back when you disconnect. You need at least one working [account](accounts.md) first.

[`pluxy setup`](install.md#set-up-pluxy) connects every tool it finds. To connect one yourself:

```bash
pluxy tool list
pluxy tool connect claude-code
pluxy tool test claude-code
```

In the panel or desktop app, open **Tools**. Find your tool and check which file **Connect** will
change. Select the tool's name first if you want to choose its model or whether to add agent tools.
Choose **Connect**, then restart the tool so it reads its new settings. **Undo** takes back a
connection or disconnection you just made.

If your tool isn't listed, choose [**Manual setup**](#if-your-tool-is-missing-from-tools).
**Manage keys** takes you straight to the keys on the same page.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../assets/screens/tools-dark.webp">
  <img alt="Claude Code is connected. Codex and OpenCode have Connect buttons. Below them, Manual setup shows the base URL and three keys with their values hidden." src="../assets/screens/tools-light.webp" width="100%">
</picture>

Choose **Test** or run `pluxy tool test <tool>` to send one short request with the tool's saved key
and model. Then send a message from the tool itself. Its row shows the model it starts with,
the account that answered last and the number of requests in the last 24 hours.

**Connected · Test failed** means the tool points at pluxy but the test didn't get an answer.
Read the reason below the row. If no working account serves the model, you have two choices.

- To keep the model, choose **Check accounts**. If you use accounts from another computer,
  ask whoever runs [your home](devices.md#choose-accounts-for-one-computer) to check which accounts
  they share with this computer in **Devices**.
- To switch, select **Choose another model**, pick a model and click **Connect again**.
  In a terminal, use `pluxy model list` and check a candidate with `pluxy route <model> --for <tool>`.
  Then run `pluxy tool connect <tool> --model <model>`.
  Restart the tool so it reads the new settings.

Run **Test** again to check the change.

Codex 0.157 and later keep a server running in the background with the sign-in it started with. After
you connect or disconnect Codex, run `codex app-server daemon restart`. This can interrupt Codex work in
progress.

## Supported tools

| ID | Tool | Agent tools |
| --- | --- | --- |
| `claude-code` | Claude Code | yes |
| `codex` | Codex CLI | yes |
| `opencode` | OpenCode | yes |
| `pi` | Pi | yes |
| `omp` | Oh My Pi | no |
| `claude-desktop` | Claude Desktop | no |
| `grok-build` | Grok Build | no |
| `hermes` | Hermes Agent | no |
| `gemini-cli` | Gemini CLI | yes |
| `aider` | Aider | no |
| `crush` | Crush | no |
| `kilo` | Kilo CLI | yes |

Each tool is connected by an add-on package that comes with pluxy; `pluxy tool connect` installs it
when needed. `pluxy tool list` shows where each tool's settings file is. T3 Code runs the tools
above, so it uses pluxy through them; pluxy can also [show it your quota](#show-quota-in-t3-code).

## Choose the model

pluxy picks the model a tool starts with: one from the tool's own provider when you have an account
there (Claude for Claude Code, Codex for Codex), otherwise the most capable model your accounts serve.
To choose:

```bash
pluxy model list
pluxy tool connect codex --model <model>
```

Claude Code also takes its own aliases (`opus`, `sonnet`, `haiku`) and the `[1m]` suffix. Claude
Desktop takes only Claude model names; for another model, give it a Claude name with a
[model alias](routing.md#model-names). Connecting Claude Code again replaces any model your accounts
no longer serve, and any alias set as the model of one of its tiers.

Codex reads its models from `pluxy-model-catalog.json` in its folder, which pluxy fills with what
ChatGPT says about each model your account has. When OpenAI adds a model, run
`pluxy tool connect codex` again to list it at once. That renews the other models too and keeps what you
changed in the desktop app. Codex offers image generation in its newest models only when it is signed
in to ChatGPT itself.

Connecting Grok Build also picks the model its web search uses, when an account can search the web, and
a small model of the same provider for its session titles. It keeps your own choice of either.

OpenCode and Kilo CLI reach Claude models over Anthropic's API and GPT models over OpenAI's Responses
API, so thinking and its effort levels work as they do without pluxy.

Claude Code compacts a conversation when its context window fills up. The first connect sets that window
to 1M tokens, or to the shortest window among the other providers' models it uses, and never below 200K.
Claude Code itself stops at a Claude model's own window. Connecting again keeps the window you have. A
tool connected by a pluxy that always wrote 200K gets the right window with its next update.

## When pluxy itself is updated

A new pluxy may write better settings than the one that connected a tool. After an update it compares
the two and brings each connected tool up to date by itself, as long as it wrote every value it would
change and you have not changed any of them since. It waits while a tool is writing its file and until
every account has said which models it has. The tool reads the new settings the next time it starts.

If you did change one of those settings, or a model you chose is no longer served, pluxy leaves the
file alone and offers the update: `pluxy tool list` says `yes, update waiting`. The Tools page says in
plain words what would change, with **Update** and **Keep mine**. It says once when pluxy updated a tool
by itself, and the tool's own page keeps **Undo**.

```bash
pluxy tool update claude-code
pluxy tool update claude-code --yes
pluxy tool update claude-code --keep
pluxy tool update claude-code --undo
```

The first shows what would change, or what the last update changed. `--yes` makes the changes,
`--keep` leaves your settings and stops the offer until the next pluxy, and `--undo` puts the settings
back as they were before the last update, with your later edits kept. Pi's plugin from pluxy follows
pluxy and is not put back. `--undo` works until you connect the tool again or the next update. After an undo, a
newer pluxy offers its update and waits for you.

## After changing pluxy's address

pluxy listens on port 7589, or the next free one at its first start, and keeps that port. When you
change it, update every connected tool at once:

```bash
pluxy settings set listen=127.0.0.1:8000
pluxy tool connect --all
```

This includes T3 Code's quota source. Programs on other computers need the new address by hand.

## When an edit breaks a tool

On **Tools**, choose **Review settings** to see which file and address pluxy would use.
If the row says **Points at another address** and you want to use this pluxy, choose
**Connect again**. For a tool marked **Managed outside pluxy**, change its model or disconnect
it where you set it up.

pluxy looks at the settings file of each tool it connected. If an edit left the file unreadable, or took
pluxy out of it, Overview shows the tool under "Needs you". For a file it cannot read, find the missing comma
or quote in the file it names, then choose **Check again**. For a tool that no longer uses pluxy, choose
**Connect again**, or disconnect the tool if you meant it.

## Disconnect a tool

```bash
pluxy tool disconnect codex
```

This puts the settings file back as it was, removes the client key and the add-on, and takes out
the agent tools. If the tool's folder is gone, only pluxy's side is removed. If a file that holds the
agent tools cannot be changed, such as a damaged `~/.claude.json`, the rest is still put back, and the
command says which file it is and how to take them out.

## Set up a tool by hand

For a tool on another computer, or one pluxy does not connect, print the settings to paste:

```bash
pluxy tool show opencode
```

When only part of those settings are in place, or they name another address, `pluxy tool list` shows the
tool as `partly or elsewhere`. `pluxy tool connect` completes them.

### If your tool is missing from Tools

Your tool must let you change its server address. Save its current settings first.

1. Open **Tools** and choose **Manual setup**. Select the API your tool uses. For an
   OpenAI-compatible tool, choose **OpenAI**. Copy **Base URL** into your tool, including
   the ending `/v1` if shown.
2. Under **Keys**, choose **New key**, enter the tool's name and choose **Make key**.
   If you already have a key for this tool, choose **Show key** beside its name instead.
   Choose **Copy**, paste the key into the tool's **API key** field, then choose **Close** in pluxy.
   Keep the key private. It lets the tool use your accounts.
3. If the tool asks for a **Model**, open **Setup guide** and copy the model name.
   The guide also shows examples for the API you selected.
4. Send a message in your tool. Open **Requests** in pluxy and look for the name you gave the key.

For example, in a Continue configuration, set `provider` to `openai` and paste those three values
into `apiBase`, `apiKey` and `model`. To disconnect, put the old settings back by hand.

From a terminal, `pluxy key add` makes a client key and `pluxy model list` shows model names.
See the [API addresses](../reference/client-api.md). For a tool on another computer, core must
be [reachable from there](remote-access.md).

## When core runs as a service

A tool's settings folder can be moved by an environment variable, such as `CODEX_HOME` or
`CLAUDE_CONFIG_DIR`. A core started by a service manager does not see your shell's variables, so
tell it where they point:

```bash
pluxy settings set tools.env='{"CODEX_HOME":"/home/you/.codex-work"}'
```

[config.md](../reference/config.md#tools) lists the variables pluxy reads.

If you run OpenCode or Kilo CLI from a VS Code terminal, check that the `CONFIG` column of
`pluxy tool list` is the global config for your user. A project's own settings can override it.

## Give an agent pluxy's tools

`pluxy mcp` is an MCP server that lets a coding agent ask pluxy how much quota is left, why a
request failed, which model to use and which account a request would go to.

- Ask “Which model has room right now?” `recommend_model` checks up to 12 chat routes, comparing
  the first account on each by its tightest remaining limit. Give a provider ID or one model name
  to narrow it down. Check `partial` for a longer catalogue. The comparison uses the session when
  known, without client key restrictions. It makes no claims about price or model quality.
- Ask “Will this model last 45 minutes?” Pass `minutes: 45` with the model. The estimate uses
  rising usage over at least five minutes of the last two hours on the first account. It compares
  readings within each window, with the latest at most 15 minutes old. A reset during the task,
  flat usage or missing data can make the outlook unknown. A high risk includes the estimated
  time that a limit runs out at the recent pace. Other accounts may still serve the request.
- Ask “Why did my request for this model fail in the last five minutes?” `last_failure` and
  `recent_requests` accept the requested `model` name, `since` (such as `5m`), `account` and
  `provider` IDs. Leave account and provider out if routing itself failed. Without filters,
  results cover the whole core. Check the time and label before assuming a request was yours.
  A null `failure` means no matching failure was recorded. Use `request_detail` with the ID
  for individual attempts.

Turn on [Alerts](settings.md#alerts) to receive warnings while a local `pluxy mcp` session is
open. pluxy sends [MCP log messages](https://modelcontextprotocol.io/specification/2025-11-25/server/utilities/logging)
at the warning level. Your coding tool decides where to display them. If it hides warnings or
connects over HTTP, ask it to check `status` for active alerts.

Local tools read by default. To also allow changing a tool's starting model, pinning or unpinning
a session and pausing accounts, explicitly start `pluxy mcp --allow-changes` with management access.
Only give this to a trusted tool. A paused account stops serving all tools until you enable it in
Accounts or run `pluxy account enable <id>`. An already paused account keeps its existing timer.
`pause_account` takes just the account ID. Use the CLI for a timed pause.
MCP rejects unknown arguments so an unsupported option cannot silently change the action.

`pluxy tool connect` adds it to Claude Code, Codex, OpenCode, Pi, Gemini CLI and Kilo CLI, with the
read-only tools allowed to run without asking (Pi has no such setting, so it runs every tool). The
tool's files hold only the command, no key. To turn it off or on again:

```bash
pluxy tool agent-tools claude-code off
pluxy tool agent-tools claude-code on
```

To add it to another tool, give it `pluxy mcp` as a stdio MCP server:

```bash
claude mcp add pluxy -- pluxy mcp
codex mcp add pluxy -- pluxy mcp
```

### An agent on another computer

An agent on another computer, or in a sandbox that cannot run `pluxy`, reaches the read-only tools
over HTTP at core's `/mcp`, with an agent key. An agent key opens nothing else. Core must be
[reachable from that computer](remote-access.md).

```bash
pluxy key agent add --label laptop
```

To let an agent pause any account, make a separate key with
`pluxy key agent add --allow-pause --label operator`. This adds only `pause_account`.
Check access with `pluxy key agent list`. Remove the key with `pluxy key agent remove <id>`.

Then, on the agent's computer, with core's address as that computer reaches it:

```bash
claude mcp add --transport http pluxy http://192.168.1.20:7589/mcp --header "Authorization: Bearer <agent key>"
codex mcp add pluxy --url http://192.168.1.20:7589/mcp --bearer-token-env-var MCP_AGENT_KEY
```

Codex reads the key from `MCP_AGENT_KEY` in the environment it starts in. For T3 Code, add the
server to `~/.t3/userdata/settings.json`:

```json
{
  "mcpServers": {
    "pluxy": {
      "url": "http://192.168.1.20:7589/mcp",
      "headers": { "Authorization": "Bearer ${MCP_AGENT_KEY}" }
    }
  }
}
```

Other tools take the address as a streamable HTTP server with the header
`Authorization: Bearer <agent key>`.

## Show quota while you work

Use the [Claude Code, Codex, Waybar and macOS examples](../../examples/statusline/README.md)
to see what's left and today's token count. Each display needs only a quota key. Scripts can
[poll or follow changes live](../reference/client-api.md#todays-usage-and-live-changes).

## Show quota in T3 Code

T3 Code can show pluxy's quota. On core's computer:

```bash
pluxy outside-tool connect t3code
```

This writes a quota source with a quota key into T3 Code's settings and adds `pluxy mcp` as its MCP
server, so the agents T3 Code runs can use pluxy's tools. A session that is already open picks it up
when it starts again. `pluxy outside-tool disconnect t3code` takes both out.

For T3 Code on another computer, open **Settings › Providers › Usage providers › Add HTTP source**
in T3 Code. In pluxy, open **Tools › Show quota in another app**. Under **Another app**, copy the
address into T3 Code. Choose **New quota key**, name it and choose **Make key**. Copy the key into
T3 Code, then choose **Close** in pluxy.

From a terminal, use `pluxy outside-tool` for the address and `pluxy key quota add` for the key.

## Use Codex's existing sign-in

If Codex is signed in to ChatGPT on core's computer, pluxy can take over that sign-in, so only pluxy
renews it and Codex keeps its earlier conversations:

```bash
pluxy setup use-sign-in codex
```

On a computer linked to a home, the sign-in then
[goes to your home](devices.md#accounts-you-add-on-a-device) unless you add `--only-here`. If Codex
signs in to another account while the command runs, pluxy keeps the first account, leaves Codex's file
alone and says how to go on.

Do not run `codex login` on a Codex that pluxy connected: it replaces pluxy's key with your ChatGPT
token, which pluxy refuses. `pluxy tool connect codex` puts the key back.

## Use Claude Code Mode beside pluxy

Claude Code's experimental Code Mode
[does not work through a gateway](https://code.claude.com/docs/en/code-mode#requirements) such as
pluxy. Run it in a session of its own that signs in to Claude directly. Those requests use your
subscription outside pluxy's accounts and usage, and `claude` still goes through pluxy.

**Do not use the launcher below if your organization requires a gateway, or if a project relies on
permission rules or hooks in its own settings.** It starts Claude Code with `--setting-sources user`,
which leaves project and local settings out. Managed settings still apply.

You need Bash on Linux, macOS or WSL, and the native Claude Code CLI at a version and model that
[Code Mode supports](https://code.claude.com/docs/en/code-mode#requirements). Save
[the launcher](../../examples/claude-code-mode) as `~/claude-code-mode`. In a fresh terminal, from your
project:

```bash
chmod +x ~/claude-code-mode
~/claude-code-mode
```

1. On the first run, sign in with your Claude subscription. The session keeps its settings, plugins and
   history in `~/.claude-code-mode`.
2. Confirm Code Mode when Claude Code asks. If it takes effect on restart, quit and run the launcher
   again.
3. Before you send a prompt, check that the banner says Code Mode is on and `/status` shows your
   subscription. If it shows a gateway or an API key, exit.

If the `claude` on your `PATH` is a wrapper that sets a gateway, pass the full path of the real program:
`~/claude-code-mode /usr/bin/claude`.

## Use Codex Cloud beside pluxy

Codex Cloud runs on OpenAI's servers and takes only a ChatGPT sign-in, so a Codex connected to pluxy
stops with `This account is not supported by the cloud conversation preview`. Give Cloud a second
Codex folder, `~/.codex-cloud`, with its own sign-in. Cloud tasks then use your ChatGPT plan
directly, outside pluxy's accounts and usage.

You need Bash on Linux, macOS or WSL, and a Codex CLI with `--cloud`. Save
[the launcher](../../examples/codex-cloud) as `~/codex-cloud` and sign in once (on a computer
without a browser, add `--device-auth`):

```bash
chmod +x ~/codex-cloud
~/codex-cloud login
```

Then, from a checkout of your project:

```bash
~/codex-cloud
~/codex-cloud exec "<task>"
~/codex-cloud exec resume <thread-id> "<message>"
```

These open a Cloud session, run one task, and send a follow-up to it (`exec --json` prints the
thread ID). `codex` still goes through pluxy, and both can run at once.

If you see `--cloud cannot enforce the local config override`, the `codex` that ran is a wrapper
that adds its own `-c` setting. Set `CODEX_CLOUD_CLI` to the path of the real program.
