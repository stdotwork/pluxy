// Bun emits two legacy copies of :is() rules. Browsers that understand @layer
// support :is(). Keep type selectors where :-webkit-any can be more specific.
export function dedupeSelectors(css: string): string {
  const pair = /(?<=[{}])([^{}]*:-webkit-any\([^{}]*)(\{[^{}]*\})([^{}]*:-moz-any\([^{}]*)\2/g;
  return css.replace(pair, (both: string, webkit: string, body: string, moz: string, at: number) => {
    if (/:-webkit-any\((?!\.|\[|:lang\(|:hover\b|:disabled\b)/.test(webkit)) return both;
    const standard = webkit.replaceAll(":-webkit-any(", ":is(");
    return standard === moz.replaceAll(":-moz-any(", ":is(") &&
      css.startsWith(standard + body, at + both.length)
      ? ""
      : both;
  });
}
