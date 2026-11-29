# extension-pages

Holds `pluxy-page.js`, the browser module an extension's page loads to connect to the panel and the
desktop app over the extension page message channel. The host side of that channel is
`../kit/extensions/channel.ts`, with `../kit/extensions/page.tsx` and `site.ts`; core serves the pages
from `../../internal/pages`.

From `next/ui/`:

```bash
bun test tests/extensions.test.ts
```
