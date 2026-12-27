# Home

Overview shows which accounts are ready, what needs attention, hourly requests, quota and
recent activity. With no accounts, it offers sign-in links and shows how requests will travel.

| Core | Journey |
| --- | --- |
| `pv up -pool` | `home`: the populated page and its links |
| `pv up -first-run` | `home`: the empty page and where its account tiles lead |
| `pv up -pieces` | `pieces`: cards from extensions, on Overview and elsewhere ([extensions](extensions.md)) |

- On the pool, follow the ready and waiting counts to Accounts. In **Today**, use the arrow
  keys to choose an hour with requests and press Enter. Check the time range on Requests.
  Use **Show the numbers** to compare the chart with `GET /usage` with `bucket=1h&split=key`
  since yesterday. On a phone, expand **Tokens and costs**.
- Compare **Lowest quota left** with `GET /accounts/<id>/quota`. **All limits** reveals the
  other windows and accounts without fetching quota again.
- With `pv up-linked 3`, send [requests from a device](devices.md). Compare the counts with
  `GET /devices/traffic`. A computer name opens Devices, and its request count opens
  Requests for that computer since the time shown. Check **Latest requests** against
  `GET /usage/events`, including requests without a tool name.

## Notes

- A tooltip can cover a card when the pointer rests on the page. Move it away first:
  `page.mouse.move(2, 2)`.
- The fake accounts' quota resets are years away, so a plain `pv up` core shows no reset times.
- A `-pool` core's week is written as usage totals, so the latest requests are fewer than the
  totals count.
