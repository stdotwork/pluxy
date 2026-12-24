# themes

The built-in theme files for pluxy's web panel and desktop app: `default.json` (`pluxy/default`),
`atelier.json` (`pluxy/atelier`, the brand's ink, parchment and gold), `midnight.json`
(`pluxy/midnight`, cool blue-grey with an indigo accent), `paper.json` (`pluxy/paper`) and
`terminal.json` (`pluxy/terminal`). The theme format (tokens,
layout options, hooks, custom CSS) is defined by `../kit/theme/contract.ts` and checked by
`../kit/theme/validate.ts`.

From `ui/`:

```bash
bun test tests/theme.test.ts
```
