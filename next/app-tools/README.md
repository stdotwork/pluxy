# app-tools

Native programs that pluxy's desktop app runs on demand, and the shared libraries they use. This
folder is a Cargo workspace of its own (its own `Cargo.lock`) and is never linked into the app.

- Setup tools: `claude-code`, `codex`, `claude-desktop`, `opencode`, `omp-setup`, `grok-setup`, `hermes-setup`, `pi-setup`, `gemini-setup`, `aider-setup`, `crush-setup`, `kilo-setup`.
- Session, launch, usage and WSL tools: `execution`, `codex-sessions`, `agent-usage` ([README](agent-usage/README.md)), `usage-*`, `wsl`.
- `usage-hermes` reads Hermes Agent's `state.db` in `HERMES_HOME` (a leading `~` is the home folder) or `~/.hermes` (`hermes` under `LOCALAPPDATA` on Windows; `HERMES_DATA_DIR_SUFFIX`, when it is a short name, is added to that folder's name), and each live profile's `profiles/<name>/state.db`.
- Shared libraries in `lib/`: `files`, `program`, `transactions`, `usage`, `sqlite-ro`, `pi-sessions`, `secret`, `setup`.

`claude-code`, `codex`, `opencode`, `pi-setup`, `gemini-setup` and `kilo-setup` also add an MCP server to their tool, and let the tools of it that core
lists run without asking (`agent-tools-apply`, `agent-tools-clear`); `lib/setup` holds the part every
setup tool can share.

Each tool's manifest is its `pluxy-extension.json`. The contract between the app and a tool is
defined by the app's native side (see [`../app/app-host/README.md`](../app/app-host/README.md)).

From this folder (`make tools` in `next/` runs the same checks):

```bash
cargo fmt --check && cargo clippy --locked --all-targets -- -D warnings && cargo test --locked
cargo build --release --locked -p <crate>
```
