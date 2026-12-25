# Routing

A person asks which accounts a model would reach, in what order, and why the others are left out,
without sending a request. Guide: [routing](../../../../docs/user/routing.md).

Entry points: `pluxy route <model> [--account <id>] [--json]`, `GET /v0/management/route?model=<m>`,
and "Where would a request go?" at the top of Accounts > Order & fallbacks.

## Set up accounts that differ

On a fresh `pv up`:

```bash
for id in acc-a acc-b acc-c acc-excl acc-cool; do
  pv run add-$id -- sh -c "echo made-up-$id | pluxy account add test/alpha --method api_key --id $id --label $id"
done
pv cli set -- account set acc-a priority=10
pv cli set -- account set acc-b priority=10
pv cli set -- account set acc-c priority=5
pv cli set -- account set acc-excl 'excluded_models=["fake-*"]'
pv cli set -- account set acc-cool 'models=[{"name":"rate-limited","alias":"fake-model"}]' priority=10
```

A request for `fake-model` with the header `X-Pluxy-Account: acc-cool` returns 429 and starts that
account's cooldown.

## Check

- `pv cli route -- route fake-model` lists `acc-a` and `acc-b`, then `acc-c`, and gives a reason for
  each account left out. `--account acc-c` answers for that account alone.
- Exit codes: 5 for an unknown model or account, 2 without a model, 4 with a wrong key. The API
  answers 400 without `model` and 404 for an unknown `account`.
- Asking sends nothing: `pluxy usage events` is the same before and after.
- A real request goes to the first account listed. Compare its `X-Pluxy-Account` with a route read
  just before it.
- Panel: `PV_ACCOUNT=acc-c pv panel journeys/routing-preview.journey.ts` takes the preview at two
  widths in light and dark, with and without the account picked.

## Notes

- A model is served from one provider and one kind of access at a time, the ones with the highest
  priority. That is why `local-1` is left out here.
- The fake accounts' quota resets are years away. Set
  `pluxy settings set routing.strategy=round-robin` to see accounts take turns.
