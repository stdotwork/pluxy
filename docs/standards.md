# Contribution standards

[AGENTS.md](../AGENTS.md) has the repository layout, [build and test commands](../AGENTS.md#build-and-test)
and [PR rules](../AGENTS.md#how-changes-flow).

## Comments

Use names, types and tests to show what the code does. Existing comments often predate these
rules. In code you add or change, in any language and in workflow files, keep a comment only
if it meets one of these conditions.

- It is a licence header.
- It explains behaviour a dependency, platform, vendor or protocol forces on pluxy, when pluxy
  cannot change that behaviour and the code alone cannot explain why.
- It suppresses a lint rule that is wrong for that line, pedantic or purely stylistic.
  Remove any suppression of a correctness or safety rule and fix the code.
- It defines a public API's contract in a doc comment.
- It links to an issue or RFC for a constraint the code cannot express.

Remove narration, section banners, commented-out code and pointers to docs. If a workaround
in pluxy's own code needs an explanation, change the code so it no longer needs one.
Delete a comment if you are unsure it qualifies.

Keep lines that tools read, including `//go:build`, `//go:generate`, `//go:embed`, a generated
file's `// Code generated ... DO NOT EDIT.` line and `// prettier-ignore`. These are directives
or markers outside the comment rules.

The rules follow the
[no-comments skill](https://github.com/cursor/plugins/blob/main/pstack/skills/no-comments/SKILL.md)
and its [comment-sicko agent](https://github.com/cursor/plugins/blob/main/pstack/agents/comment-sicko.md).

## Documentation

[`TestDocs`](../cmd/pluxy/docs_test.go) checks that documented `pluxy` commands and flags,
`PLUXY_` variables, relative links, repository paths and quick-start commands exist. Document
every `PLUXY_` variable shipped code reads. The test checks this for Go code. Fix the doc,
or change the code if the doc is right. The test's allowlists may only shrink.

Record confirmed plans, decisions and major tradeoffs in [docs/design/](design/). Use
[product.md](design/product.md) for the product direction, [decisions.md](design/decisions.md)
for decisions along the way and [corpus.md](design/corpus.md) for what the corpus compares
pluxy with.
