# Agent usage (`pluxy/agent-usage`)

The usage hub: an optional native tool that keeps the one store of agents' token usage on this
computer (a SQLite `usage.db`) and serves the desktop app's Agent usage page. It reads no agent's
files itself: usage parsers, each a package of its own, read them and send the hub rows through the
host's jobs, delivered to its `ingest` operation as kind `pluxy/agent-usage/usage`, schemas 1 and 2.

- `src/main.rs`: the operations; `src/sync.rs`: syncs; `src/store.rs`: the store; `src/report.rs`:
  reports; `src/tests.rs`: its tests.
- `pluxy-extension.json`: the manifest; `pages/`: the page (plain HTML and ES modules; `pages/view.js`
  works out every text and number). `desktop/tests/agent-usage-page.test.ts` tests the page.
- The parsers share the library `pluxy-usage` (`../lib/usage`).

Build and test from `coding-tools/`:

```bash
cargo test --locked -p agent-usage
cargo build --release --locked -p agent-usage
```
