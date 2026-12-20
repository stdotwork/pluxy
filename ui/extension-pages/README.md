# extension-pages

Holds `pluxy-page.js`, the browser module an extension's page loads to connect to the panel and the
desktop app over the extension page message channel. The host side of that channel is
`../kit/extensions/channel.ts`, with `../kit/extensions/page.tsx` and `site.ts`; core serves the pages
from `../../internal/pages`.

`connect()` applies the panel's theme and adds default styles for the page, its headings, controls and
tables. An extension can override these defaults with its own unlayered stylesheet. Pass
`connect({ applyTheme: false })` to manage styling yourself. The theme is still available on the
returned page object and through its `theme` event.

From `ui/`:

```bash
bun test tests/extensions.test.ts
```
