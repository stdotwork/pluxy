import { expect, test } from "bun:test";
import { renderToString } from "preact-render-to-string";
import type { UsageEvent } from "../kit/api/usageEvents";
import { baseUrlFor, Limits, ProviderMark, RequestRow, seriesOf } from "../kit/parts";
import type { Windows } from "../kit/parts/hooks";

const NOW = Date.parse("2026-11-27T12:00:00Z");

test("a known provider has its mark, any other its initial in a colour that stays with its ID", () => {
  const claude = renderToString(<ProviderMark extension="pluxy/claude" />);
  expect(claude).toContain('data-provider="claude"');
  expect(claude).toContain("<svg");
  expect(claude).toContain('aria-hidden="true"');
  const other = renderToString(<ProviderMark extension="demo/aurora" />);
  expect(other).toContain(">A</span>");
  expect(other).toContain(`data-series="${seriesOf("aurora")}"`);
  expect(seriesOf("aurora")).toBe(seriesOf("aurora"));
  expect(renderToString(<ProviderMark extension="pluxy/codex" named />)).toContain(
    'role="img" aria-label="Codex"',
  );
});

test("a provider that reports no limits says so by name", () => {
  const none: Windows = { state: "none", limits: [] };
  expect(renderToString(<Limits windows={none} account="a" provider="xAI" />)).toContain(
    "Not reported by xAI",
  );
});

test("the compact request row says on which try a backup answered, and a failure as a word", () => {
  const event = (extra: Partial<UsageEvent>): UsageEvent =>
    ({
      seq: 1,
      id: "t1",
      timestamp: new Date(NOW).toISOString(),
      model: "opus-5",
      provider: "pluxy/claude",
      account: "acc",
      failed: false,
      latency_ms: 900,
      ...extra,
    }) as UsageEvent;
  const second = renderToString(
    <RequestRow
      compact
      event={event({
        tried: [
          { account: "a", provider: "pluxy/claude", result: "rate_limited" },
          { account: "b", provider: "pluxy/claude", result: "ok" },
        ],
      } as Partial<UsageEvent>)}
    />,
  );
  expect(second).toContain(">2nd<");
  expect(second).toContain('data-provider="claude"');
  const plain = renderToString(<RequestRow compact event={event({})} />);
  expect(plain).not.toContain("request-chip");
});

test("each API a tool speaks takes its base URL from pluxy's address", () => {
  expect(baseUrlFor("http://127.0.0.1:8317", "openai")).toBe("http://127.0.0.1:8317/v1");
  expect(baseUrlFor("http://127.0.0.1:8317/", "claude")).toBe("http://127.0.0.1:8317");
  expect(baseUrlFor("http://127.0.0.1:8317", "gemini")).toBe("http://127.0.0.1:8317");
});
