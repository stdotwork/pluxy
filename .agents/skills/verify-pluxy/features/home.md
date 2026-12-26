# Home

The first page of the panel and the app: what needs the person, a live map of tools, computers and AI
services, today's figures against yesterday, every account with its quota, the latest requests, and
cards from extensions.

| Core | Journey |
| --- | --- |
| `pv up -pool` | `home`: the populated page and its links |
| `pv up -first-run` | `home`: the empty page and where its account tiles lead |
| `pv up -pieces` | `pieces`: cards from extensions, on Overview and elsewhere ([extensions](extensions.md)) |

Compare the page with `GET /accounts`, `GET /accounts/<id>/quota`, `GET /requests` and `GET /usage`:
the map uses `flows=true` since midnight, the figures `bucket=1h&split=key` since yesterday.

Look at the page at 390 px too: `PV_WIDTH=390`.

## Notes

- A tooltip can cover a card when the pointer rests on the page. Move it away first:
  `page.mouse.move(2, 2)`.
- The fake accounts' quota resets are years away, so a plain `pv up` core shows no reset times.
- A `-pool` core's week is written as usage totals, so the latest requests are fewer than the
  totals count.
