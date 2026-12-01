# Product direction

This is what pluxy is meant to become: the product direction that work on pluxy follows. It is not a
description of the code; [architecture.md](../architecture.md) describes pluxy as it is today. Where
this page names a product, screen or feature, it is an example of a direction, not a closed list or a
spec to copy.

## What pluxy is

pluxy sits between a person's coding tools (Claude Code, Codex, OpenCode, Pi, T3 Code and the like)
and the AI accounts they pay for. Subscriptions and API keys go into one pool, every tool points at
pluxy, and pluxy picks the account for each request, moves on when one runs out, and shows quota and
usage across all of them. It pools Claude and Codex subscriptions for use in their own clients.

It does the job of CLIProxyAPI, EasyCLIProxyAPI and the CLIProxyAPI Management Center, rebuilt from
the ground up with better routing logic, a better UI and a better architecture. It is built the way
the Pi coding agent is built: a tiny core, and everything else an extension a person adds when they
want it, without a restart. Nothing runs until it is installed, so the running footprint grows only
with what a person chooses.

Three things matter most: speed and a small footprint, measured; a setup that someone who knows
nothing about routers can get working; and room to shape it, through extensions and themes, for
people who want to.

## Who it is for

- People who run many coding agents on several AI subscriptions and want them pooled, with quota
  visible at a glance.
- People who cannot or will not use a command line: the app and the panel must get them to a working
  setup, mostly by detecting what is there and asking them to confirm.
- People who care about performance, who get nothing they did not ask for, and people who like to
  customise, who get extensions and themes.

## The first job

The first full product covers:

1. What CLIProxyAPI, EasyCLIProxyAPI and the Management Center do, as features, labels and settings
   a former user recognises, but not their look. Features that are not worth it are left out.
2. The best of what CLIProxyAPI's larger plugins, forks and companion tools add or fix: smarter
   routing, quota display, logging and the like.
3. Smart ideas from any other reference that belong in the base.

Later, not now: LiteLLM-style teams, keys, budgets and admin management, and richer logs. Any
project can still be mined for single ideas at any time.

Providers are supported fully, through extensions. The base providers are Claude, Codex, Gemini,
OpenAI-compatible APIs, xAI and Antigravity, and each gets every feature it offers: complete
translation, image, video and speech endpoints, compaction and quota. Kimi, Meta and Devin keep
working as they do. More providers come once the base ones are complete. Model lists are pulled
from the providers, not hardcoded.

## What is core and what is an extension

The test: if someone who knows nothing would be worse off without a feature (paying more, waiting
longer, or hitting failures they do not understand), it is core and on by default. If it is
something a person would choose to add, it is an extension.

Core:

- The client APIs (OpenAI, Anthropic, Gemini, Codex) and correct translation between their formats,
  streaming included.
- One routing and retry engine with account states:
  - session affinity, so a conversation stays on one account and its prompt cache is not wasted;
  - correct cooldowns: an early quota reset brings an account back early, and one bad model or key
    does not freeze its siblings; cooling is on by default;
  - never hanging on a silent upstream: retry elsewhere before the first byte, with a cap on retries
    per provider;
  - taking a failing account out and bringing it back;
  - spending first the account whose quota resets soonest.
- The only default fallback is the same model on another account of the same provider with the same
  kind of access: subscriptions fall back only to subscriptions, API keys only to API keys, never one
  to the other. pluxy never turns on paid credits or overflow billing itself. People build their own
  chains to cross providers or kinds, such as API keys after subscriptions.
- When every account is out, telling the client when quota comes back, so a tool can pause and
  retry; this is a setting.
- Accounts, sign-ins and their safe storage: atomic writes, and a token refresh cut off halfway never
  loses a login.
- Client keys, and usage and spend records that survive restarts.
- The extension manager, and the one management API that the CLI, the panel and the app all use.
- Codex WebSockets on by default when the account offers them, unless that costs something.

Extensions:

- Providers. Nobody can use pluxy without one, so setup installs the ones a person needs from what
  it detects. An extension is never something a beginner has to go and find.
- Extra routing strategies, and hooks on requests, replies and streams.
- Token savers and tool-output compression; keeping a prompt cache warm; starting a usage window
  early.
- Quota alerts; spotting a swapped or degraded model; stripping secrets from requests.
- Prometheus metrics and tracing; proxy pools; per-key limits and billing (later).
- Quota readers and most quota displays, including a quota-only extension: connect accounts just to
  see all their quota in one place.
- Most UI beyond the shell.

## The parts

- **Core**: the engine above, small, with a CLI made mainly for agents and scripts. Core is its own
  program; the app installs, runs or connects to it.
- **Extensions**: separate programs, so one that breaks cannot take core down. They install and
  unload without a restart.
- **Web panel**: for a core running headless or in a container. It controls the core and the machine
  it runs on.
- **Desktop app**: runs anywhere. It either installs and runs a core on the same machine, or connects
  to a core on another machine. It also sets up coding tools on its own machine, and, when connected
  to a remote core, on that core's machine through core's pages, as the panel does. The app is the
  panel plus the local machine; nothing is built twice.
- The app and the panel share one UI kit: the same themes, and the same placement where they share
  pages. Both are for people and still easy for agents to drive.
- Built-in Tailscale control that makes reaching a remote core easy.
- The stack is Go for core and extensions, and Tauri for the app.

## The main flows

**First launch.** The app first asks one thing: run a core on this machine, or connect to a remote
one. Running locally installs and connects a core with nothing more to answer. Connecting to a
remote core then asks for its address and management key. Options appear only after the choice
that needs them; a first screen never shows everything at once.

**Setup.** In the app, the panel and the CLI alike, setup mostly detects and asks for a few clicks:
it notices installed coding tools and existing sign-ins and offers what fits. Installing is like an
operating system installer: almost nothing is installed by default, and setup offers the most
common things people run through a router, about ten, to tick.

**Day to day.** Coding tools talk to pluxy and it spreads their work; a person mostly opens the app or
panel to look. At a glance they see each account as a provider logo and plan, with whatever details
fit, and more on demand: quota left and when it resets, what was used by which tool and account, and
why something failed. From there they add an account, connect a tool, or install an extension.

## Extensions and packages

- An extension can be a provider, a routing strategy or request, reply or stream hook, a UI piece (a
  page, a Home card, a quota display, a chart), a CLI command, or a theme. Several can ship as one
  package. Packages carry extensions, themes and pages, not skills or prompts.
- The extension API is as broad as Pi's: hooks, routing extensions shaped like Pi's virtual models,
  CLI commands, event listeners and pages, with a fast development loop.
- The UI follows the same rule: nothing is loaded until installed. The UI can show common extension
  kinds (routing strategies, quota displays) greyed out with an install button, so they are easy to
  find.
- Getting extensions works the way Pi does it first: install by name from a registry, from a git
  link, from a folder, or by dropping in a package file; try one for a single run before installing;
  and browse a list inside the app and the panel. There is an official signed registry plus plain
  GitHub sources, with trust tiers (verified and unverified). How Pi, Obsidian, VS Code and Modrinth
  do this is studied before it is built.
- Cloaking (making one client pose as another) and rewriting words to pass a content filter may be
  built by others as extensions, but pluxy never lists them as verified.

## Look and feel

- A clear, good-looking, cohesive UI that feels like an app, not a website. T3 Code and Linear are
  the bar for flow, cohesion and taste.
- Every page starts from what it must tell the person, where, and how, and takes its ideas from
  references rather than guesses. References come from anywhere: other routers and their forks,
  other products, screenshots and videos. A reference can lend a principle or an animation style,
  not only a component.
- CLIProxyAPI's and EasyCLIProxyAPI's features, labels and settings stay recognisable; their layout
  does not. LiteLLM may lend single ideas, not its admin-console feel.
- As much of the UI as possible is driven by themes, with a themes feature like T3 Code's so themes
  can be ported. Light and dark follow the system.
- Plans look different by tier: the highest plans look the richest, free looks grey, and themes
  control it.
- Where a direction is unclear, build two or three really different versions behind a switcher, so
  one can be picked at review.

## How the work is done

- Every piece starts by finding the best existing answers before building.
- A piece is done only when someone has used it in the running app or panel, and each flow is worked
  over until it feels natural, not just until it works.
- The fastest path that is good, consistent and reliable; refactor rather than defend a first try.
- No real API keys in tests.

## Not now

- LiteLLM-style teams, keys and admin management, and richer logs.
- An MCP endpoint; issue triage like T3 Code's; more providers beyond the first four; UI languages
  other than English.
- A licence for the repository root is not decided; do not add one.
