# Checking request costs

The examples use US dollars and the provider pages checked on 26 December 2026. Counts in the
calculation column are thousands of tokens. A model’s current catalogue entry can change these
figures. The price saved on an earlier request stays with it.

| Request | Calculation | USD |
| --- | --- | ---: |
| [Claude Sonnet 4.6](https://platform.claude.com/docs/en/about-claude/pricing), mixed cache writes and searches | (4 × 3 + 10 × 0.30 + 4 × 3.75 + 2 × 6 + 1 × 15) / 1000 + 2 × 0.01 | 0.077 |
| Claude Sonnet 4.6, batch | (10 × 3 + 1 × 15) / 2000 | 0.0225 |
| [GPT-6.2 Sol](https://developers.openai.com/api/docs/pricing), 300k input including 100k cached | (200 × 4 + 100 × 0.20 + 10 × 15) / 1000 | 0.97 |
| GPT-6.2 Sol, priority | (5 × 2 + 5 × 0.10 + 1 × 10) × 2 / 1000 | 0.041 |
| [GPT Image 1](https://developers.openai.com/api/docs/models/gpt-image-1), text and image input | (0.2 × 5 + 1 × 10 + 1 × 40) / 1000 | 0.051 |
| [GPT Audio](https://developers.openai.com/api/docs/models/gpt-audio), text and audio in both directions | (1 × 2.50 + 1 × 32 + 0.5 × 10 + 1.5 × 64) / 1000 | 0.1355 |
| [GPT-5.4](https://developers.openai.com/api/docs/models/gpt-5.4), web and file search | (1 × 2.50 + 0.5 × 15) / 1000 + 0.01 + 0.0025 | 0.0225 |
| [Grok 4.7](https://docs.x.ai/developers/pricing), exactly 200k input | (200 × 4 + 1 × 12) / 1000 | 0.812 |
| Grok 4.7, web search and code execution | (1 × 2 + 0.5 × 6) / 1000 + 2 × 0.005 | 0.015 |
| [Gemini 3.8 Flash](https://ai.google.dev/gemini-api/docs/pricing), also [Vertex](https://cloud.google.com/vertex-ai/generative-ai/pricing) | (10 × 0.75 + 2 × 3.75) / 1000 | 0.015 |
| [Muse Wonder 1.0](https://dev.meta.ai/products/meta-model-api) | (10 × 4 + 2 × 0.20 + 1 × 20) / 1000 | 0.0604 |
| [Kimi K2.7 Code](https://platform.kimi.ai/docs/pricing/chat) | (10 × 0.95 + 2 × 0.19 + 1 × 4) / 1000 | 0.01388 |

For [Gemini 3.8 Flash](https://ai.google.dev/gemini-api/docs/pricing#gemini-3.8-flash), the
$0.015 example costs $0.0075 on Batch or Flex and $0.027 on Priority. For
[Grok 4.7](https://docs.x.ai/developers/pricing), the batch discount is 20% and priority doubles
the standard token rate. A response can confirm a different tier from the one requested.
A tier dropped during translation does not add a premium.

Run `go test ./internal/catalogue ./internal/usage -run 'Vendor|ServiceTier|Receipt'` to compare with the calculations.
The tests use a local catalogue and synthetic receipts. [Devin plans](https://docs.devin.ai/desktop/models)
can charge in different units. A session token alone does not establish a dollar price. A model
without a usable rate stays unpriced unless the provider reports the cost or you enter a rate.

## Scope of estimates

The provider’s reported total wins. Otherwise the engine uses the recorded token counts and
the provider’s service tier where available, falling back to the requested tier. For the models
above it can use separate audio and image token counts, search and code tool calls in the final
response, and the Claude server tool count. Batch rates need a receipt identifying batch usage.
Submitting an asynchronous batch does not report the eventual token usage.

Some providers omit a breakdown, including tools executed on their servers. Charges for storage,
elapsed container time, credits, regional prices and organisation discounts can be absent.
Do not use token estimates as an invoice. Unsupported combinations of service tiers, tool calls
or separately charged audio tokens can leave the cost unknown. Prices entered manually describe
token rates, without a provider’s service tiers or tool fees.
