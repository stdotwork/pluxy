# Home

The first page of the panel and the app: whether everything is serving, the accounts that need the
person, the quota left, recent requests and why some failed, and cards from extensions.

| Core | Journey |
| --- | --- |
| `pv up -pool` | `home`: the populated page and its links |
| `pv up -first-run` | `home`: the empty page and where its account tiles lead |
| `pv up -pieces` | `pieces`: cards from extensions, on Home and elsewhere ([extensions](extensions.md)) |

Compare the page with `GET /accounts`, `GET /accounts/<id>/quota`, `GET /usage?since=...` and
`GET /usage/events?failed=true`.

Look at the page at 390 px too: `PV_WIDTH=390`.

## Notes

- A tooltip can cover a card when the pointer rests on the page. Move it away first:
  `page.mouse.move(2, 2)`.
- The fake accounts' quota resets are years away, so a plain `pv up` core shows no reset times.
- A `-pool` core's week is written as usage totals, so the failure reasons cover fewer requests than
  the totals count.
