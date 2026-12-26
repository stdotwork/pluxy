# Coding tools

This Cargo workspace holds the native add-ons for coding tools and the libraries they share. The
desktop app runs them on demand, and core runs the setup add-ons when it connects a tool. Each runs
as its own program over private pipes; neither the app nor core links the workspace into its binary.

- **Setup:** `claude-code`, `claude-desktop`, `codex`, `opencode`, `omp-setup`, `grok-setup`,
  `hermes-setup`, `pi-setup`, `gemini-setup`, `aider-setup`, `crush-setup`, `kilo-setup`. Each writes
  its tool's settings on connect and puts them back on disconnect.
- **Sessions, launch, usage and WSL:** `execution`, `codex-sessions`, `agent-usage`
  ([README](agent-usage/README.md)), the `usage-*` parsers and `wsl`.
- **Shared libraries** in `lib/`: `files`, `program`, `transactions`, `usage`, `sqlite-ro`,
  `pi-sessions`, `secret` and `setup` (what every setup add-on can share).

`claude-code`, `codex`, `opencode`, `pi-setup`, `gemini-setup` and `kilo-setup` also add pluxy's MCP
server to their tool and pre-approve its read-only tools (`agent-tools-apply`,
`agent-tools-clear`).

Each add-on finds its tool's settings folder by the same rule as core's `internal/toolenv`: change
both together.

Each add-on's manifest is its `pluxy-extension.json`. The contract between the app and an add-on is
defined by the app's native side ([`../desktop/app-host/README.md`](../desktop/app-host/README.md)).

From this folder (`make tools` at the repository root runs the same checks):

```bash
cargo fmt --check && cargo clippy --locked --all-targets -- -D warnings && cargo test --locked
cargo build --release --locked -p <crate>
```
