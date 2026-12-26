# Show quota while you work

The [Python 3 script](status.py) shows the smallest share left across each account's windows.
With several accounts it shows the range, for example **Codex 0–72% left**. This reflects the
last readings, including accounts that may need attention. The token count covers all providers
on this core since midnight UTC. The script sends no prompts, paths or session data to core.

1. Copy `status.py` to `~/.local/bin/pluxy-status` and make it executable with
   `chmod +x ~/.local/bin/pluxy-status`.
2. In Tools → Outside tools, copy the address and make a quota key for this display.
   Or run `pluxy outside-tool` and `pluxy key quota add --label status`.
3. Create `~/.config/pluxy-status` privately (`mkdir -p ~/.config && touch ~/.config/pluxy-status && chmod 600 ~/.config/pluxy-status`).
   Put the address on line one, including `/v0/quota`, and just the key on line two.
   Use HTTPS off this computer.
4. Run `~/.local/bin/pluxy-status`. If you see HTTP 401, check the key. Remove that key in
   Tools to stop access.

Use absolute paths in the examples below.

## Claude Code

Add this to `~/.claude/settings.json`. Claude passes session information on stdin, which the
script ignores.

```json
{"statusLine":{"type":"command","command":"/home/me/.local/bin/pluxy-status claude"}}
```

## Codex

In versions with MCP status line providers, add the server and set the option in the existing
`[tui]` table in `~/.codex/config.toml`. Restart Codex. The server only needs the quota key above.
Set `status_line_provider = "default"` to restore Codex's built-in display.

```toml
[mcp_servers.pluxy-status]
command = "/home/me/.local/bin/pluxy-status"
args = ["codex"]

[tui]
status_line_provider = { server = "pluxy-status", tool = "quota" }
```

## Waybar

Add `custom/pluxy` to `modules-right` and define it at the top level of the config.

```json
"custom/pluxy": { "exec": "/home/me/.local/bin/pluxy-status", "interval": 30 }
```

## macOS menu bar

Install SwiftBar. Save the following as `pluxy.30s.sh` in its plugins folder and make that
file executable. Use the full path from `command -v python3` if Python is outside SwiftBar's PATH.

```sh
#!/bin/sh
exec /usr/bin/python3 "$HOME/.local/bin/pluxy-status"
```
