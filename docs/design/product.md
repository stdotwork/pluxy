# Product direction

This is what pluxy is meant to become, and the direction work on pluxy follows. It does not
describe the code; [architecture.md](../architecture.md) describes pluxy as it is today. It is not
a feature list either: it says what pluxy is for and the principles that decide what goes in. Any
product, feature or screen named here is an example, never the whole scope or a spec to copy. Work
out what a good, working product needs, including what this page does not name. Choices made on the
way, with their reasons, are in [decisions.md](decisions.md).

## What pluxy is

pluxy sits between a person's coding tools (Claude Code, Codex, OpenCode, Pi, T3 Code and the like)
and the AI accounts they pay for. Subscriptions and API keys go into one pool, every tool points at
pluxy, and pluxy picks the account for each request, moves on when one runs out, and shows quota
and usage across all of them. A subscription keeps working in its provider's own coding tool, and
can serve the others too.

The goal is a working product that does this whole job well, not a copy of another one.
CLIProxyAPI, its desktop app EasyCLIProxyAPI, their forks and plugins, and other routers and
products are references: take what they do well, do it properly (by each provider's own docs, not
by repeating another tool's workarounds), and leave out what is not worth it. pluxy doing its own job well comes
before making it easy to move a CLIProxyAPI setup across.

It is built the way the Pi coding agent is built: a small core, and everything else an extension a
person adds when they want it, without a restart. Nothing runs until it is installed, so what runs
grows only with what a person chooses.

What matters most:

- Speed and a small footprint, measured.
- A setup that someone who knows nothing about proxies can get working, mostly by pluxy detecting
  what is there and asking them to confirm.
- Room to shape it, through extensions and themes, for people who want to.
- Easy for agents to drive as well as for people.

## Providers

Providers are extensions. Four come first and are supported fully: Claude, Codex, Antigravity and
xAI. Fully means that what the provider offers its users works through pluxy, correctly by the
provider's own docs, with its quota shown. Beyond those four, pluxy supports as many providers and
endpoints as it can support well without much effort; the others it has today keep working. Model
lists come from the providers, not from lists kept in pluxy.

## Core or extension

The test: if someone who knows nothing would be worse off without a feature (paying more, waiting
longer, or hitting failures they do not understand), it is in core and on by default. If it is
something a person would choose to add, it is an extension.

Core is what must work fast and without fault: for example the client APIs and correct translation
between them, choosing an account and retrying, keeping a conversation on one account so its prompt
cache is reused, cooling accounts down and bringing them back correctly, never hanging on an
upstream that has gone quiet, telling a client when quota comes back, keeping sign-ins safe, client
keys, usage records, the extension manager, and the one management API that the CLI, the panel and
the app all use.

The only fallback pluxy makes on its own is the same model on another account of the same provider
with the same kind of access: subscriptions fall back to subscriptions, API keys to API keys. pluxy
never turns on paid credits or overflow billing by itself. People who want to cross providers or
kinds of access build their own fallback chains.

Everything else is an extension: providers, routing strategies, hooks on requests and replies,
quota readers and displays, alerts, token savers, metrics, most of the UI beyond the shell, and
whatever else people think of. The extension API is broad, as Pi's is. Nobody can use pluxy without
a provider, so setup installs the ones a person needs from what it detects: an extension is never
something a beginner has to go and find.

Getting extensions is as easy as in Pi: by name from a registry, from a git link, a folder or a
file, and by browsing a list in the app and the panel, with trust tiers that say who vouches for a
package. Others may build extensions pluxy does not vouch for; cloaking (making one client pose as
another) and rewriting words to get past a content filter are never listed as verified.

## The parts

- **Core**: its own program, with a CLI made mainly for agents and scripts.
- **Extensions**: separate programs, so one that breaks cannot take core down. They install and
  unload without a restart.
- **Web panel**: for a core running headless or in a container. It controls the core and the
  machine it runs on.
- **Desktop app**: runs a core on its own machine or connects to one elsewhere, and sets up coding
  tools. It is the panel plus the local machine; nothing is built twice. The app and the panel share
  one UI kit and its themes.
- **Home and devices**: one core, usually on a server, can hold the sign-ins and settings, and the
  cores on a person's other computers link to it and send their traffic straight to the providers,
  so it does not all go through one connection.
- Reaching a remote core is easy, for example through built-in Tailscale control.
- Go for core and extensions, Tauri for the app. Linux comes first, then Windows; macOS later.

## Using it

The first launch asks one thing at a time, starting with whether to run a core on this machine or
connect to one elsewhere; options appear only after the choice that needs them. Setup, in the app,
the panel and the CLI alike, mostly detects what is there (coding tools, existing sign-ins, a
CLIProxyAPI setup) and offers what fits. Almost nothing is installed by default; setup offers the
common things to tick.

Day to day, coding tools talk to pluxy, and a person mostly opens the app or the panel to look:
each account at a glance (provider, plan, quota left and when it resets), and more on demand, such
as what was used by which tool and account, and why something failed. From there they add an
account, connect a tool or install an extension.

## Look and feel

- A polished app, not a website or an admin console: clear, cohesive and good-looking. T3 Code and
  Linear are the bar for flow, cohesion and taste.
- Every page starts from what it must tell the person, where and how, and takes its ideas from
  references rather than guesses. References come from anywhere, and can lend a principle or a
  style, not only a component.
- As much of the UI as possible is driven by themes, with a themes feature like T3 Code's so themes
  can be ported. Light and dark follow the system.
- Where a direction is unclear, build two or three really different versions behind a switcher, so
  one can be picked at review.

## How the work is done

- Every piece starts by finding the best existing answers: other projects, the providers' docs,
  studies.
- A piece is done only when someone has used it in the running app, panel or CLI, and each flow is
  worked over until it feels natural, not just until it works.
- The fastest path that is good, consistent and reliable; refactor rather than defend a first try.
- No real API keys in tests.
- Not now: LiteLLM-style teams, budgets and admin management. Any project can still lend single
  ideas at any time.
- A licence for the repository root is not decided; do not add one.
