# Shell

The frame around every page in the panel and the app: the sidebar, extension pages, Settings, the
command palette and the keyboard shortcuts.

| Core | Journey |
| --- | --- |
| `pv up` | `shell`: every place, an extension page, Settings and its search, the palette, resizing, and the narrow layout |
| `pv up` | `root-address`: the bare address opens the panel |
| `pv up -demo` | `settings-cas`: a setting changed elsewhere while the page is open |
| `pv up -demo` | `settings-vocabulary`: the words Settings uses. It needs changed settings first ([journeys](../journeys/README.md)) |
| `pv up -pool -store -pieces` | `all-pages`: every route, sidebar entry, palette entry, shortcut and old address. It takes about ten minutes |

Check by hand at 390 px: the section picker in Settings opens with Enter, Escape closes it and returns
focus to it, and choosing a section moves focus to that section's heading.

In the app, open the switcher at the top of the sidebar. Check the address, restarting pluxy and
where pluxy runs ([desktop app](desktop-app.md)).

For **Access**, run `pv cli access -- network setup --print` and open the link locally.
Check **My phone** and **Another computer** with **Tailscale** missing. On an isolated
test network, open **Home network** for tools first and check management stays off.
Enable remote sign-in for the phone, scan the address, sign in from a second browser
on another device and check **Remote sign-in confirmed**. Turn both switches off again.
