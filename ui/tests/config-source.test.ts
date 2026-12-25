import { expect, test } from "bun:test";
import {
  codeLines,
  codeSpans,
  findAccount,
  HIDDEN,
  hideSecrets,
  prettyJson,
  shownContent,
} from "../kit/pages/configSource.helpers";

const at = (content: string, id: string) => {
  const found = findAccount(content, id);
  return found && content.slice(found.start, found.end);
};

test("findAccount finds the id of an account in the JSON core writes on one line", () => {
  const content =
    '{"listen":"127.0.0.1:0","extension":{"accounts":[{"id":"local-1","credential":{"kind":"api_key","api_key":"pluxy-redacted-1"}}]},' +
    '"extensions":{"test/alpha":{"accounts":[{"id":"alpha-1","models":["m"]},{"id":"alpha-2","models":["m"]}]}}}';
  expect(findAccount(content, "alpha-1")).toEqual({
    start: content.indexOf('"alpha-1"') + 1,
    end: content.indexOf('"alpha-1"') + 1 + "alpha-1".length,
  });
  expect(at(content, "alpha-2")).toBe("alpha-2");
  expect(findAccount(content, "alpha-2")?.start).toBe(content.indexOf('"alpha-2"') + 1);
  expect(at(content, "local-1")).toBe("local-1");
});

test("findAccount finds the id in indented JSON and in YAML, quoted or not", () => {
  const json = JSON.stringify(
    { extensions: { "a/b": { accounts: [{ id: "one" }, { id: "two" }] } } },
    null,
    2,
  );
  expect(findAccount(json, "two")?.start).toBe(json.indexOf('"two"') + 1);

  const yaml = [
    "extensions:",
    "  pluxy/codex:",
    "    accounts:",
    "      - id: plain # a comment",
    "        credential:",
    "          kind: api_key",
    '      - id: "double"',
    "      - id: 'single'",
    "      - {id: flow, models: [m]}",
    "      -",
    "        priority: 1",
    "        id: later",
    "",
  ].join("\n");
  for (const [id, before] of [
    ["plain", "- id: "],
    ["double", '- id: "'],
    ["single", "- id: '"],
    ["flow", "{id: "],
    ["later", "        id: "],
  ] as const) {
    const start = yaml.indexOf(before + id) + before.length;
    expect(findAccount(yaml, id)).toEqual({ start, end: start + id.length });
  }
});

test("findAccount skips a commented-out entry", () => {
  expect(findAccount("accounts:\n  # - id: old\n", "old")).toBeUndefined();
  const both = "accounts:\n  # - id: old\n  - id: old # was: id: old\n";
  const start = both.indexOf("- id: old #") + "- id: ".length;
  expect(findAccount(both, "old")).toEqual({ start, end: start + 3 });
  const quoted = '{"note":"a #b","id":"x"}';
  expect(at(quoted, "x")).toBe("x");
});

test("findAccount takes the whole id, the id key and exactly one place", () => {
  const content = '{"accounts":[{"id":"alpha-10"},{"id":"alpha-1x"},{"name":"alpha-1"},{"id":"axb"}]}';
  expect(findAccount(content, "alpha-1")).toBeUndefined();
  expect(at(content, "alpha-10")).toBe("alpha-10");
  expect(findAccount(content, "a.b")).toBeUndefined();
  expect(findAccount(content, "missing")).toBeUndefined();
  expect(findAccount('{"a":[{"id":"x"}],"b":[{"id":"x"}]}', "x")).toBeUndefined();
});

test("findAccount finds nothing for an account of a provider section, whose id the file does not hold", () => {
  const yaml = [
    "claude-api-key:",
    "  - api-key: pluxy-redacted-1",
    "    prefix: team",
    "openai-compatibility:",
    "  - name: openrouter",
    "    base-url: https://openrouter.ai/api/v1",
    "",
  ].join("\n");
  expect(findAccount(yaml, "claude-api-key-1")).toBeUndefined();
  expect(findAccount(yaml, "openrouter")).toBeUndefined();
});

test("hideSecrets hides keys and passwords typed into a config.yaml, and leaves placeholders and other settings", () => {
  const placeholder = "pluxy-redacted-0123456789abcdef01234567";
  const yaml = [
    "management-key: brand-new-1234567890",
    "client-keys:",
    "  - sk-abc123456789",
    `  - ${placeholder}`,
    "requests:",
    "  proxy-url: http://u:p4ss@proxy.example:3128",
    "claude-api-key:",
    '  - api-key: "sk-ant-xyz"',
    "    base-url: https://api.example.com",
    "    prefix: team",
    "observability:",
    "  logs:",
    "    request-log: true",
    "",
  ].join("\n");
  expect(hideSecrets(yaml, "yaml")).toEqual([
    `management-key: ${HIDDEN}\n`,
    "client-keys:\n",
    `  - ${HIDDEN}\n`,
    `  - ${placeholder}\n`,
    "requests:\n",
    `  proxy-url: http://${HIDDEN}@proxy.example:3128\n`,
    "claude-api-key:\n",
    `  - api-key: "${HIDDEN}"\n`,
    "    base-url: https://api.example.com\n",
    "    prefix: team\n",
    "observability:\n",
    "  logs:\n",
    "    request-log: true\n",
  ]);
});

test("hideSecrets hides each secret value in the JSON core writes on one line", () => {
  const json =
    '{"management_key":"brand-new-1234567890","client_keys":["sk-1aaaaaaaa",{"key":"sk-2bbbbbbbb"}],"logs":{"to_file":true}}';
  expect(hideSecrets(json, "json")).toEqual([
    `{"management_key":"${HIDDEN}","client_keys":["${HIDDEN}",{"key":"${HIDDEN}"}],"logs":{"to_file":true}}`,
  ]);
});

const PLACEHOLDER = "pluxy-redacted-0123456789abcdef01234567";

test("prettyJson indents a one-line file by two and changes nothing but whitespace", () => {
  const content =
    `{"listen":"127.0.0.1:8317","limit":12345678901234567890,"ratio":1.50,"empty":{},"none":[],` +
    `"text":"a, b: {c} [d] \\"e\\"","keys":["${PLACEHOLDER}"],"on":true,"off":false,"gone":null}`;
  const pretty = prettyJson(content);
  expect(pretty).toBe(
    [
      "{",
      '  "listen": "127.0.0.1:8317",',
      '  "limit": 12345678901234567890,',
      '  "ratio": 1.50,',
      '  "empty": {},',
      '  "none": [],',
      '  "text": "a, b: {c} [d] \\"e\\"",',
      '  "keys": [',
      `    "${PLACEHOLDER}"`,
      "  ],",
      '  "on": true,',
      '  "off": false,',
      '  "gone": null',
      "}",
      "",
    ].join("\n"),
  );
  expect(JSON.parse(pretty ?? "")).toEqual(JSON.parse(content));
  expect(pretty?.replace(/\s/g, "")).toBe(content.replace(/\s/g, ""));
});

test("prettyJson gives up on anything it cannot reformat without changing what the file says", () => {
  for (const bad of [
    '{"a":1',
    '{"a":1}}',
    '{"a":"b',
    '{"a":"b\nc"}',
    '{"a":1 2}',
    '{"a":/* x */1}',
    "",
    "  ",
  ]) {
    expect(prettyJson(bad)).toBeUndefined();
  }
});

test("shownContent indents only a JSON file that is all on one line", () => {
  const oneLine = '{"a":{"b":[1,2]}}';
  expect(shownContent(oneLine, "json")).toBe('{\n  "a": {\n    "b": [\n      1,\n      2\n    ]\n  }\n}\n');
  expect(shownContent(`${oneLine}\n`, "json")).toBe(shownContent(oneLine, "json"));
  expect(shownContent('{\n"a":1}', "json")).toBeUndefined();
  expect(shownContent('{\n  "a": 1\n}\n', "json")).toBeUndefined();
  expect(shownContent("{}\n", "json")).toBeUndefined();
  expect(shownContent("a: {b: 1}", "yaml")).toBeUndefined();
  expect(shownContent("{oops", "json")).toBeUndefined();
});

const kinds = (text: string, format: "json" | "yaml") =>
  codeSpans(text, format).map((s) => [text.slice(s.start, s.end), s.kind]);

test("codeSpans colours JSON keys, strings, numbers, literals, punctuation and hidden secrets", () => {
  expect(
    kinds(
      `{"port": 8317, "name": "x:y", "on": true, "key": "${PLACEHOLDER}", "n": -1.5e3, "z": null}`,
      "json",
    ),
  ).toEqual([
    ["{", "punctuation"],
    ['"port"', "key"],
    [":", "punctuation"],
    ["8317", "number"],
    [",", "punctuation"],
    ['"name"', "key"],
    [":", "punctuation"],
    ['"x:y"', "string"],
    [",", "punctuation"],
    ['"on"', "key"],
    [":", "punctuation"],
    ["true", "literal"],
    [",", "punctuation"],
    ['"key"', "key"],
    [":", "punctuation"],
    [`"${PLACEHOLDER}"`, "secret"],
    [",", "punctuation"],
    ['"n"', "key"],
    [":", "punctuation"],
    ["-1.5e3", "number"],
    [",", "punctuation"],
    ['"z"', "key"],
    [":", "punctuation"],
    ["null", "literal"],
    ["}", "punctuation"],
  ]);
  expect(kinds('{"a": "unterminated\n}', "json").at(3)).toEqual(['"unterminated', "string"]);
});

test("codeSpans colours YAML comments, keys, scalars, lists, block text and hidden secrets", () => {
  const yaml = [
    "# pluxy settings",
    "---",
    "listen: 127.0.0.1:8317 # where",
    "debug: false",
    "retries: 3",
    `api-keys:`,
    `  - "${PLACEHOLDER}"`,
    `  - ${PLACEHOLDER}`,
    "note: |",
    "  first: line",
    "  # not a comment",
    "flow: [a, 2]",
    "url: http://x#y",
  ].join("\n");
  expect(kinds(yaml, "yaml")).toEqual([
    ["# pluxy settings", "comment"],
    ["---", "punctuation"],
    ["listen", "key"],
    [":", "punctuation"],
    ["127.0.0.1:8317", "string"],
    ["# where", "comment"],
    ["debug", "key"],
    [":", "punctuation"],
    ["false", "literal"],
    ["retries", "key"],
    [":", "punctuation"],
    ["3", "number"],
    ["api-keys", "key"],
    [":", "punctuation"],
    ["-", "punctuation"],
    [`"${PLACEHOLDER}"`, "secret"],
    ["-", "punctuation"],
    [PLACEHOLDER, "secret"],
    ["note", "key"],
    [":", "punctuation"],
    ["|", "punctuation"],
    ["first: line", "string"],
    ["# not a comment", "string"],
    ["flow", "key"],
    [":", "punctuation"],
    ["[", "punctuation"],
    ["a", "string"],
    [",", "punctuation"],
    ["2", "number"],
    ["]", "punctuation"],
    ["url", "key"],
    [":", "punctuation"],
    ["http://x#y", "string"],
  ]);
});

test("codeLines splits the text into lines of pieces that keep every character, with find marks on top", () => {
  const text = '{\n  "a": 1\n}';
  const spans = codeSpans(text, "json");
  const lines = codeLines(text, spans, [
    { start: 5, end: 9, kind: "match" },
    { start: 9, end: 10, kind: "current" },
  ]);
  expect(lines.map((l) => l.map((p) => p.text).join(""))).toEqual(text.split("\n"));
  expect(lines[1]).toEqual([
    { text: "  " },
    { text: '"', kind: "key" },
    { text: 'a"', kind: "key", mark: "match" },
    { text: ":", kind: "punctuation", mark: "match" },
    { text: " ", mark: "match" },
    { text: "1", kind: "number", mark: "current" },
  ]);
  expect(codeLines("", [])).toEqual([[]]);
  expect(codeLines("a\n", [])).toEqual([[{ text: "a" }], []]);
});
