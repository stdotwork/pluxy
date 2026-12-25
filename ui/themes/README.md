# themes

The built-in themes of pluxy's web panel and desktop app:

| File | Theme |
| --- | --- |
| `default.json` | `pluxy/default` |
| `atelier.json` | `pluxy/atelier`: the brand's ink, parchment and gold |
| `midnight.json` | `pluxy/midnight`: cool blue-grey with an indigo accent |
| `paper.json` | `pluxy/paper` |
| `terminal.json` | `pluxy/terminal` |

The theme format (tokens, layout options, hooks, custom CSS) is defined by
`../kit/theme/contract.ts` and checked by `../kit/theme/validate.ts`. A package can ship themes of
its own ([extensions.md](../../docs/develop/extensions.md)).

From `ui/`:

```bash
bun test tests/theme.test.ts
```
