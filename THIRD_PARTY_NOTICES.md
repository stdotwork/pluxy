# Third-party notices

This repository once held, or still holds, code from the upstream projects below. Their licence
notices are kept here, each with the full text of the licence it came with. Where pluxy keeps a
file from a project, or adapts one, its section names the file and says how close the copy is:
*copied* is the same text; *adapted* is the same logic, structure or constants, changed in places or
moved to another file or language; *follows* is the same rules or behaviour written afresh.

## router-for-me/Cli-Proxy-API-Management-Center

The web panel formerly in `extensions/panel/`, from
<https://github.com/router-for-me/Cli-Proxy-API-Management-Center>. It was removed when the web
panel in `ui` replaced it. pluxy keeps no code from it. Licence text, as it was in
`extensions/panel/LICENSE`:

~~~text
MIT License

Copyright (c) 2026 Router-For.ME

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
~~~

## router-for-me/CLIProxyAPI

The proxy core formerly in `core/`, from <https://github.com/router-for-me/CLIProxyAPI>. It was
removed when the new core in pluxy replaced it. pluxy keeps from it:

- copied: `internal/legacy/testdata/config.example.yaml` (from `config.example.yaml`), byte for
  byte, and two hidden models of `extensions/codex/client_models.json` (from
  `internal/registry/models/codex_client_models.json`);
- adapted: the model lists of the antigravity, claude, codex, devin, gemini, kimi, meta and xai
  extensions, made from its model catalog in `internal/registry/` (`models.json` and
  `devin_models.json`);
- adapted: in `internal/scrub/scrub.go`, the patterns for a user and password in a URL, secret
  query parameters, cookie and authorization lines, bearer and basic values and `sk-` and `ghp_`
  keys, from the regular expressions of `sdk/cliproxy/auth/selector.go`, changed and extended; the
  256-character cut of an upstream error summary in `internal/route/sanitize.go` follows the
  same file;
- adapted: inputs of test cases in `internal/scrub/scrub_test.go`, with expected results of
  their own, from `TestExtractUpstreamErrorSummary_SanitizationAndTruncation` in
  `sdk/api/handlers/handlers_error_response_test.go` and
  `TestExtractUpstreamErrorSummary_AuthPackageDirectSanitization` in
  `sdk/cliproxy/auth/conductor_selection_cooldown_test.go`;
- adapted: the Codex `apply_patch` parameter schema and instruction text in
  `extensions/xai/patch.go` and `sdk/format/internal/clienttools/clienttools.go` are the
  constants of `internal/client/codex/apply-patch/tool.go` byte for byte, and the description each
  builds follows that file's `Description`;
- adapted: the table of old and v8 config key paths (`moves`) in `internal/legacy/config.go`,
  written out from `internal/config/config_v8.go`;
- follows: in `extensions/codex/request.go`, the raising of a small output budget to 16 follows
  `normalizeCodexOutputBudgetDoc` in `internal/runtime/executor/codex_executor_request.go`, and the
  prompt cache key from a Claude Code session and agent follows `ClaudeCodePromptCache` in
  `internal/runtime/executor/helps/claude_code_session.go`; both are written afresh, with no code copied;
- follows: the tool call pairing in `sdk/format/anthropicmessages/turns.go` (`pairToolCalls`,
  `pairRun`), from `repairClaudeToolPairing` in
  `internal/translator/claude/openai/responses/claude_openai-responses_request.go`: a tool call
  with no result gets an error result, a result that answers no call is sent as text, and results go
  first in their user turn. The error result's text is copied;
- adapted: the audio format and MIME type table of `sdk/format/internal/audioinput/audioinput.go`,
  from `openAIInputAudioMimeType` in
  `internal/translator/gemini/openai/chat-completions/gemini_openai_request.go`, and its inline
  audio data URL, which that translator builds in `geminiInlineDataPart`;
- follows: the reading of a Responses `input_audio` part in either spelling (flat `data` and
  `format`, or inside `input_audio`), from `responsesInputAudioToChatPart` in
  `internal/translator/openai/openai/responses/openai_openai-responses_request.go`;
- the replies recorded in the cases of `tests/corpus/` are what this core answered, and a few of
  them hold model lists from its catalog.

Licence text, as it was in `core/LICENSE`:

~~~text
MIT License

Copyright (c) 2025-2005.9 Luis Pater
Copyright (c) 2025.9-present Router-For.ME

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
~~~

## router-for-me/EasyCLIProxyAPI

The desktop app formerly in this repository, from <https://github.com/router-for-me/EasyCLIProxyAPI>.
It was removed when the desktop app in `desktop` replaced it. pluxy keeps from it, all in Rust or
TypeScript as the original:

- adapted: the session listing in `coding-tools/codex-sessions/src/reader.rs`, from
  `src-tauri/src/codex_sessions.rs`: database discovery, the queries on the `threads` and
  `automation_runs` tables, merging, the rollout and `session_index.jsonl` listing and the thread ID
  rules, with names changed. Its message text readers (`content_text`, `reasoning_text`, `is_tool`) are
  adapted from `src-tauri/src/codex_sessions/context.rs`. The read-only opener, the size limits, the
  detail paging, export and open are new;
- adapted: four tests of `coding-tools/codex-sessions/src/reader_tests.rs` (the ones whose names
  start `list_` or `listing_`), from the tests of `src-tauri/src/codex_sessions.rs`;
- adapted: `maskEmail`, `maskOpaque`, `maskIdentifier`, `identityVariants` and `escapeRegExp` in
  `ui/kit/privacy.ts`, from `src/services/privacyMask.ts`, with one more name form in
  `identityVariants` and a different URL credential pattern. The rest of the file is new;
- adapted: `counts`, `first`, `count`, `model_name`, `clean_model` and `timestamp` in
  `coding-tools/lib/usage/src/fields.rs`, from `sample_from_map`, `first_counter`, `as_counter`,
  `string_field`, `sanitize_model_name` and `extract_local_timestamp` in `src-tauri/src/agent_usage.rs`:
  the same field names and rules, without the `chrono` dependency;
- adapted: `event` in `coding-tools/usage-codex/src/rollout.rs`, from `extract_codex_usage` in
  `src-tauri/src/agent_usage.rs`.

Other app tools in `coding-tools/` follow the old app's rules for the files of the agents they set up
or read (for example `usage-claude`, `lib/pi-sessions` and `claude-desktop`): the rules are the
original's, the code is written afresh.

Licence text, as it was in the app's `LICENSE`:

~~~text
MIT License

Copyright (c) 2026 Router-For.ME

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
~~~

## router-for-me/pi-cliproxyapi-provider

The CLIProxyAPI provider extension for Pi, from
<https://github.com/router-for-me/pi-cliproxyapi-provider> (npm `@router-for-me/pi-cliproxyapi-provider`),
version 1.4.25. `coding-tools/pi-setup/adapter/` holds a reviewed and patched copy of it, with its
own `LICENSE` and `package.json`, which `pluxy/pi-setup` writes into a Pi agent folder as a local Pi
package. The old desktop app installed the original from npm; this repository carries the copy
instead. The copy goes by pluxy's names: the package `pluxy-pi-provider`, the provider `pluxy`,
the files `pluxy.json` and `pluxy-models.json`, the command `/pluxy-refresh` and the `PLUXY_PI_*`
variables. Licence text, as it is in `coding-tools/pi-setup/adapter/LICENSE`:

~~~text
MIT License

Copyright (c) 2026 Router-For.ME

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
~~~

## pingdotgg/t3code

The AI coding workspace app T3 Code, from <https://github.com/pingdotgg/t3code>, at commit
`2a411317d9b7341547e5acb3e9bceb7e6195c5a2`. `ui` loads T3 Code theme files unchanged using
constants and palette logic from it:

- copied: the 61 color role names (`T3_COLOR_ROLES`) and the 61 CSS custom property names
  (`APP_THEME_VARIABLES`) in `ui/kit/theme/t3.ts`, from `packages/shared/src/themePalettes.ts`
  and `apps/web/src/themePalette.ts`; and the example theme in
  `ui/tests/fixtures/t3-docs-nightfall.json`, from `docs/user/appearance.md`;
- adapted: `themeIdFromName` and `T3_ID_PATTERN` in `ui/kit/theme/t3.ts`, and
  `createVividThemeColors` with its color and contrast helpers in `ui/kit/theme/t3palette.ts`,
  from `apps/web/src/themePalette.ts` (replacing the `culori` dependency with a local parser for
  hex, `rgb()`/`rgba()` and `oklch()`, and omitting `getDefaultThemeColors`); and
  `ui/tests/fixtures/t3-grove-exported.json` from `GROVE_THEME` in
  `packages/shared/src/themePalettes.ts`;
- follows: the T3 Code theme file dialect and seed/variant rules in
  `ui/kit/theme/validate.ts`, following `parseThemeFile` in `apps/web/src/themePalette.ts`
  under pluxy's refusal and warning contract.

From commit `9ba28790648466118cb9039516172d8586232f15`, so that `ui` imports VS Code color
themes as T3 Code does:

- adapted: `ui/kit/theme/vscode.ts` from `apps/web/src/vscodeThemeImport.ts` (the mapping of
  workbench colors to the 61 roles, name and appearance rules and the pairing of light and dark
  themes; without syntax colors and `jsonc-parser`), with the `accent` and `input` colors of its
  standard themes from `packages/shared/src/themePalettes.ts`;
- adapted: `readableThemeColorOn` and `themeColorToHex` in `ui/kit/theme/t3palette.ts`, from
  `apps/web/src/themePalette.ts`.

Licence text, as it is in `LICENSE`:

~~~text
MIT License

Copyright (c) 2026 T3 Tools Inc.

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
~~~

## openai/codex

The Codex CLI, from <https://github.com/openai/codex> (commit
`39c29c3bb620f91e84a3bb266bb496dfb697c101`). pluxy keeps from it:

- copied: `codexSummarizationPrompt` and `codexSummaryPrefix` in
  `extensions/gemini/compact.go` and `extensions/openai-compatible/compact.go`, from
  `codex-rs/prompts/templates/compact/prompt.md` and
  `codex-rs/prompts/templates/compact/summary_prefix.md`;
- copied: the other models of `extensions/codex/client_models.json`, from the model list inside
  Codex 0.180.0.

Attribution from `NOTICE`:

~~~text
OpenAI Codex
Copyright 2025 OpenAI
~~~

Licence text, as it is in `LICENSE`:

~~~text
                                 Apache License
                           Version 2.0, January 2004
                        http://www.apache.org/licenses/

TERMS AND CONDITIONS FOR USE, REPRODUCTION, AND DISTRIBUTION

1.  Definitions.

    "License" shall mean the terms and conditions for use, reproduction,
    and distribution as defined by Sections 1 through 9 of this document.

    "Licensor" shall mean the copyright owner or entity authorized by
    the copyright owner that is granting the License.

    "Legal Entity" shall mean the union of the acting entity and all
    other entities that control, are controlled by, or are under common
    control with that entity. For the purposes of this definition,
    "control" means (i) the power, direct or indirect, to cause the
    direction or management of such entity, whether by contract or
    otherwise, or (ii) ownership of fifty percent (50%) or more of the
    outstanding shares, or (iii) beneficial ownership of such entity.

    "You" (or "Your") shall mean an individual or Legal Entity
    exercising permissions granted by this License.

    "Source" form shall mean the preferred form for making modifications,
    including but not limited to software source code, documentation
    source, and configuration files.

    "Object" form shall mean any form resulting from mechanical
    transformation or translation of a Source form, including but
    not limited to compiled object code, generated documentation,
    and conversions to other media types.

    "Work" shall mean the work of authorship, whether in Source or
    Object form, made available under the License, as indicated by a
    copyright notice that is included in or attached to the work
    (an example is provided in the Appendix below).

    "Derivative Works" shall mean any work, whether in Source or Object
    form, that is based on (or derived from) the Work and for which the
    editorial revisions, annotations, elaborations, or other modifications
    represent, as a whole, an original work of authorship. For the purposes
    of this License, Derivative Works shall not include works that remain
    separable from, or merely link (or bind by name) to the interfaces of,
    the Work and Derivative Works thereof.

    "Contribution" shall mean any work of authorship, including
    the original version of the Work and any modifications or additions
    to that Work or Derivative Works thereof, that is intentionally
    submitted to Licensor for inclusion in the Work by the copyright owner
    or by an individual or Legal Entity authorized to submit on behalf of
    the copyright owner. For the purposes of this definition, "submitted"
    means any form of electronic, verbal, or written communication sent
    to the Licensor or its representatives, including but not limited to
    communication on electronic mailing lists, source code control systems,
    and issue tracking systems that are managed by, or on behalf of, the
    Licensor for the purpose of discussing and improving the Work, but
    excluding communication that is conspicuously marked or otherwise
    designated in writing by the copyright owner as "Not a Contribution."

    "Contributor" shall mean Licensor and any individual or Legal Entity
    on behalf of whom a Contribution has been received by Licensor and
    subsequently incorporated within the Work.

2.  Grant of Copyright License. Subject to the terms and conditions of
    this License, each Contributor hereby grants to You a perpetual,
    worldwide, non-exclusive, no-charge, royalty-free, irrevocable
    copyright license to reproduce, prepare Derivative Works of,
    publicly display, publicly perform, sublicense, and distribute the
    Work and such Derivative Works in Source or Object form.

3.  Grant of Patent License. Subject to the terms and conditions of
    this License, each Contributor hereby grants to You a perpetual,
    worldwide, non-exclusive, no-charge, royalty-free, irrevocable
    (except as stated in this section) patent license to make, have made,
    use, offer to sell, sell, import, and otherwise transfer the Work,
    where such license applies only to those patent claims licensable
    by such Contributor that are necessarily infringed by their
    Contribution(s) alone or by combination of their Contribution(s)
    with the Work to which such Contribution(s) was submitted. If You
    institute patent litigation against any entity (including a
    cross-claim or counterclaim in a lawsuit) alleging that the Work
    or a Contribution incorporated within the Work constitutes direct
    or contributory patent infringement, then any patent licenses
    granted to You under this License for that Work shall terminate
    as of the date such litigation is filed.

4.  Redistribution. You may reproduce and distribute copies of the
    Work or Derivative Works thereof in any medium, with or without
    modifications, and in Source or Object form, provided that You
    meet the following conditions:

    (a) You must give any other recipients of the Work or
    Derivative Works a copy of this License; and

    (b) You must cause any modified files to carry prominent notices
    stating that You changed the files; and

    (c) You must retain, in the Source form of any Derivative Works
    that You distribute, all copyright, patent, trademark, and
    attribution notices from the Source form of the Work,
    excluding those notices that do not pertain to any part of
    the Derivative Works; and

    (d) If the Work includes a "NOTICE" text file as part of its
    distribution, then any Derivative Works that You distribute must
    include a readable copy of the attribution notices contained
    within such NOTICE file, excluding those notices that do not
    pertain to any part of the Derivative Works, in at least one
    of the following places: within a NOTICE text file distributed
    as part of the Derivative Works; within the Source form or
    documentation, if provided along with the Derivative Works; or,
    within a display generated by the Derivative Works, if and
    wherever such third-party notices normally appear. The contents
    of the NOTICE file are for informational purposes only and
    do not modify the License. You may add Your own attribution
    notices within Derivative Works that You distribute, alongside
    or as an addendum to the NOTICE text from the Work, provided
    that such additional attribution notices cannot be construed
    as modifying the License.

    You may add Your own copyright statement to Your modifications and
    may provide additional or different license terms and conditions
    for use, reproduction, or distribution of Your modifications, or
    for any such Derivative Works as a whole, provided Your use,
    reproduction, and distribution of the Work otherwise complies with
    the conditions stated in this License.

5.  Submission of Contributions. Unless You explicitly state otherwise,
    any Contribution intentionally submitted for inclusion in the Work
    by You to the Licensor shall be under the terms and conditions of
    this License, without any additional terms or conditions.
    Notwithstanding the above, nothing herein shall supersede or modify
    the terms of any separate license agreement you may have executed
    with Licensor regarding such Contributions.

6.  Trademarks. This License does not grant permission to use the trade
    names, trademarks, service marks, or product names of the Licensor,
    except as required for reasonable and customary use in describing the
    origin of the Work and reproducing the content of the NOTICE file.

7.  Disclaimer of Warranty. Unless required by applicable law or
    agreed to in writing, Licensor provides the Work (and each
    Contributor provides its Contributions) on an "AS IS" BASIS,
    WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or
    implied, including, without limitation, any warranties or conditions
    of TITLE, NON-INFRINGEMENT, MERCHANTABILITY, or FITNESS FOR A
    PARTICULAR PURPOSE. You are solely responsible for determining the
    appropriateness of using or redistributing the Work and assume any
    risks associated with Your exercise of permissions under this License.

8.  Limitation of Liability. In no event and under no legal theory,
    whether in tort (including negligence), contract, or otherwise,
    unless required by applicable law (such as deliberate and grossly
    negligent acts) or agreed to in writing, shall any Contributor be
    liable to You for damages, including any direct, indirect, special,
    incidental, or consequential damages of any character arising as a
    result of this License or out of the use or inability to use the
    Work (including but not limited to damages for loss of goodwill,
    work stoppage, computer failure or malfunction, or any and all
    other commercial damages or losses), even if such Contributor
    has been advised of the possibility of such damages.

9.  Accepting Warranty or Additional Liability. While redistributing
    the Work or Derivative Works thereof, You may choose to offer,
    and charge a fee for, acceptance of support, warranty, indemnity,
    or other liability obligations and/or rights consistent with this
    License. However, in accepting such obligations, You may act only
    on Your own behalf and on Your sole responsibility, not on behalf
    of any other Contributor, and only if You agree to indemnify,
    defend, and hold each Contributor harmless for any liability
    incurred by, or claims asserted against, such Contributor by reason
    of your accepting any such warranty or additional liability.

END OF TERMS AND CONDITIONS

APPENDIX: How to apply the Apache License to your work.

      To apply the Apache License to your work, attach the following
      boilerplate notice, with the fields enclosed by brackets "[]"
      replaced with your own identifying information. (Don't include
      the brackets!)  The text should be enclosed in the appropriate
      comment syntax for the file format. We also recommend that a
      file or class name and description of purpose be included on the
      same "printed page" as the copyright notice for easier
      identification within third-party archives.

Copyright 2025 OpenAI

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

       http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
~~~

## BerriAI/litellm

LiteLLM, from <https://github.com/BerriAI/litellm> (commit
`6245f94734938b0cfc25d208064a01806518040d`). pluxy keeps from it:

- adapted: in `sdk/format/internal/clienttools/clienttools.go`, the handling of a tool_search the
  client runs follows `litellm/responses/litellm_completion_transformation/client_tool_search.py`:
  deferred tools stay off the request until a search output loads them, and the two sentences of
  `searchOutput` are that file's `_search_output_text`.
- adapted: in `sdk/llm/overflow.go`, the list of upstream messages that say a prompt does not fit
  the model's context window, and the checks beside it, follow
  `is_error_str_context_window_exceeded` in `litellm/litellm_core_utils/exception_mapping_utils.py`,
  except the phrase `input context is too long`, which comes from Google's Gemini API error table.

Licence text, for content outside `litellm/enterprise/`, as it is in `LICENSE`:

~~~text
MIT License

Copyright (c) 2023 Berri AI

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
~~~

## cheaper-inference/OmniRoute

The AI gateway at <https://github.com/cheaper-inference/OmniRoute> (formerly
`diegosouzapw/OmniRoute`). `internal/server/keepalive.go`
*follows* the rule of its `open-sse/utils/sseHeartbeat.ts` for where a keep-alive may go in a
stream (the framing tracker: only between events, judged on line ends alone). Licence text, as it
is in the project's `LICENSE`:

~~~text
MIT License

Copyright (c) 2026 diegosouzapw

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
~~~

## anomalyco/models.dev

The model catalogue data in `internal/catalogue/snapshot.json`, generated by
`internal/catalogue/gen.go` from <https://models.dev/api.json>
(<https://github.com/anomalyco/models.dev>). `snapshot.json` keeps a filtered snapshot of the four
providers' model token limits and capabilities and refreshes it daily into `state/catalogue.json`.
Licence text, from `LICENSE` in `anomalyco/models.dev`:

~~~text
MIT License

Copyright (c) 2025 models.dev

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
~~~

## rsms/inter

The typeface Inter, from <https://github.com/rsms/inter>, the default theme's body face
(`font.body`). `ui/kit/fonts/` holds one of its font files,
`inter-latin-wght-normal.woff2`: the Latin subset of Inter's variable font (weights 100 to 900, normal
style), from the Fontsource package `@fontsource-variable/inter` 5.3.0
(<https://fontsource.org>), its `files/inter-latin-wght-normal.woff2`. The font's own name table gives
its version as 4.001 (`Version 4.001;git-66647c0bb`); the package's metadata names Google Fonts' build
v20. The web panel and desktop app use a copy without PostScript glyph names. To reproduce this
change for either font, open the original WOFF2 with `TTFont(path, recalcTimestamp=False)` in
fontTools 4.69.1 with Brotli 1.2.1, set `font["post"].formatType = 3` and save with `font.save(output)`.

The font remains under the SIL Open Font License 1.1. The package's `LICENSE` follows.

~~~text
Copyright 2016 The Inter Project Authors (https://github.com/rsms/inter) Inter-Italic[opsz,wght].ttf: Copyright 2016 The Inter Project Authors (https://github.com/rsms/inter)

This Font Software is licensed under the SIL Open Font License, Version 1.1.
This license is copied below, and is also available with a FAQ at:
http://scripts.sil.org/OFL


-----------------------------------------------------------
SIL OPEN FONT LICENSE Version 1.1 - 26 February 2007
-----------------------------------------------------------

PREAMBLE
The goals of the Open Font License (OFL) are to stimulate worldwide
development of collaborative font projects, to support the font creation
efforts of academic and linguistic communities, and to provide a free and
open framework in which fonts may be shared and improved in partnership
with others.

The OFL allows the licensed fonts to be used, studied, modified and
redistributed freely as long as they are not sold by themselves. The
fonts, including any derivative works, can be bundled, embedded,
redistributed and/or sold with any software provided that any reserved
names are not used by derivative works. The fonts and derivatives,
however, cannot be released under any other type of license. The
requirement for fonts to remain under this license does not apply
to any document created using the fonts or their derivatives.

DEFINITIONS
"Font Software" refers to the set of files released by the Copyright
Holder(s) under this license and clearly marked as such. This may
include source files, build scripts and documentation.

"Reserved Font Name" refers to any names specified as such after the
copyright statement(s).

"Original Version" refers to the collection of Font Software components as
distributed by the Copyright Holder(s).

"Modified Version" refers to any derivative made by adding to, deleting,
or substituting -- in part or in whole -- any of the components of the
Original Version, by changing formats or by porting the Font Software to a
new environment.

"Author" refers to any designer, engineer, programmer, technical
writer or other person who contributed to the Font Software.

PERMISSION & CONDITIONS
Permission is hereby granted, free of charge, to any person obtaining
a copy of the Font Software, to use, study, copy, merge, embed, modify,
redistribute, and sell modified and unmodified copies of the Font
Software, subject to the following conditions:

1) Neither the Font Software nor any of its individual components,
in Original or Modified Versions, may be sold by itself.

2) Original or Modified Versions of the Font Software may be bundled,
redistributed and/or sold with any software, provided that each copy
contains the above copyright notice and this license. These can be
included either as stand-alone text files, human-readable headers or
in the appropriate machine-readable metadata fields within text or
binary files as long as those fields can be easily viewed by the user.

3) No Modified Version of the Font Software may use the Reserved Font
Name(s) unless explicit written permission is granted by the corresponding
Copyright Holder. This restriction only applies to the primary font name as
presented to the users.

4) The name(s) of the Copyright Holder(s) or the Author(s) of the Font
Software shall not be used to promote, endorse or advertise any
Modified Version, except to acknowledge the contribution(s) of the
Copyright Holder(s) and the Author(s) or with their explicit written
permission.

5) The Font Software, modified or unmodified, in part or in whole,
must be distributed entirely under this license, and must not be
distributed under any other license. The requirement for fonts to
remain under this license does not apply to any document created
using the Font Software.

TERMINATION
This license becomes null and void if any of the above conditions are
not met.

DISCLAIMER
THE FONT SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND,
EXPRESS OR IMPLIED, INCLUDING BUT NOT LIMITED TO ANY WARRANTIES OF
MERCHANTABILITY, FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT
OF COPYRIGHT, PATENT, TRADEMARK, OR OTHER RIGHT. IN NO EVENT SHALL THE
COPYRIGHT HOLDER BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY,
INCLUDING ANY GENERAL, SPECIAL, INDIRECT, INCIDENTAL, OR CONSEQUENTIAL
DAMAGES, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING
FROM, OUT OF THE USE OR INABILITY TO USE THE FONT SOFTWARE OR FROM
OTHER DEALINGS IN THE FONT SOFTWARE.
~~~

## JetBrains/JetBrainsMono

The typeface JetBrains Mono, from <https://github.com/JetBrains/JetBrainsMono>, the first face of the
monospaced stack (`font.mono`). `ui/kit/fonts/` holds one of its font files,
`jetbrains-mono-latin-wght-normal.woff2`: the Latin subset of JetBrains Mono's variable font (weights
100 to 800, normal style), from the Fontsource package
`@fontsource-variable/jetbrains-mono` 5.3.1 (<https://fontsource.org>), its
`files/jetbrains-mono-latin-wght-normal.woff2`; the package's metadata names Google Fonts' build v24.
The web panel and desktop app use a copy without PostScript glyph names, prepared as described
[for Inter](#rsmsinter). The font remains under the SIL Open Font License 1.1. The package's
`LICENSE` follows.

~~~text
Copyright 2020 The JetBrains Mono Project Authors (https://github.com/JetBrains/JetBrainsMono) JetBrainsMono-Italic[wght].ttf: Copyright 2020 The JetBrains Mono Project Authors (https://github.com/JetBrains/JetBrainsMono)

This Font Software is licensed under the SIL Open Font License, Version 1.1.
This license is copied below, and is also available with a FAQ at:
http://scripts.sil.org/OFL


-----------------------------------------------------------
SIL OPEN FONT LICENSE Version 1.1 - 26 February 2007
-----------------------------------------------------------

PREAMBLE
The goals of the Open Font License (OFL) are to stimulate worldwide
development of collaborative font projects, to support the font creation
efforts of academic and linguistic communities, and to provide a free and
open framework in which fonts may be shared and improved in partnership
with others.

The OFL allows the licensed fonts to be used, studied, modified and
redistributed freely as long as they are not sold by themselves. The
fonts, including any derivative works, can be bundled, embedded,
redistributed and/or sold with any software provided that any reserved
names are not used by derivative works. The fonts and derivatives,
however, cannot be released under any other type of license. The
requirement for fonts to remain under this license does not apply
to any document created using the fonts or their derivatives.

DEFINITIONS
"Font Software" refers to the set of files released by the Copyright
Holder(s) under this license and clearly marked as such. This may
include source files, build scripts and documentation.

"Reserved Font Name" refers to any names specified as such after the
copyright statement(s).

"Original Version" refers to the collection of Font Software components as
distributed by the Copyright Holder(s).

"Modified Version" refers to any derivative made by adding to, deleting,
or substituting -- in part or in whole -- any of the components of the
Original Version, by changing formats or by porting the Font Software to a
new environment.

"Author" refers to any designer, engineer, programmer, technical
writer or other person who contributed to the Font Software.

PERMISSION & CONDITIONS
Permission is hereby granted, free of charge, to any person obtaining
a copy of the Font Software, to use, study, copy, merge, embed, modify,
redistribute, and sell modified and unmodified copies of the Font
Software, subject to the following conditions:

1) Neither the Font Software nor any of its individual components,
in Original or Modified Versions, may be sold by itself.

2) Original or Modified Versions of the Font Software may be bundled,
redistributed and/or sold with any software, provided that each copy
contains the above copyright notice and this license. These can be
included either as stand-alone text files, human-readable headers or
in the appropriate machine-readable metadata fields within text or
binary files as long as those fields can be easily viewed by the user.

3) No Modified Version of the Font Software may use the Reserved Font
Name(s) unless explicit written permission is granted by the corresponding
Copyright Holder. This restriction only applies to the primary font name as
presented to the users.

4) The name(s) of the Copyright Holder(s) or the Author(s) of the Font
Software shall not be used to promote, endorse or advertise any
Modified Version, except to acknowledge the contribution(s) of the
Copyright Holder(s) and the Author(s) or with their explicit written
permission.

5) The Font Software, modified or unmodified, in part or in whole,
must be distributed entirely under this license, and must not be
distributed under any other license. The requirement for fonts to
remain under this license does not apply to any document created
using the Font Software.

TERMINATION
This license becomes null and void if any of the above conditions are
not met.

DISCLAIMER
THE FONT SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND,
EXPRESS OR IMPLIED, INCLUDING BUT NOT LIMITED TO ANY WARRANTIES OF
MERCHANTABILITY, FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT
OF COPYRIGHT, PATENT, TRADEMARK, OR OTHER RIGHT. IN NO EVENT SHALL THE
COPYRIGHT HOLDER BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY,
INCLUDING ANY GENERAL, SPECIAL, INDIRECT, INCIDENTAL, OR CONSEQUENTIAL
DAMAGES, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING
FROM, OUT OF THE USE OR INABILITY TO USE THE FONT SOFTWARE OR FROM
OTHER DEALINGS IN THE FONT SOFTWARE.
~~~

## lobehub/lobe-icons

The provider marks in `ui/kit/parts/providerMark.tsx` (Claude, Codex, Gemini, xAI, Kimi and
OpenAI) are *copied* from the SVG path data of `@lobehub/icons-static-svg` 1.106.0, from
<https://github.com/lobehub/lobe-icons>: the same paths, drawn in a brand colour or the text colour in place of the
files' gradients. The marks are their owners' trademarks; the licence below covers the drawings.
Licence text, as it is in the project's `LICENSE`:

~~~text
MIT License

Copyright (c) 2023 LobeHub

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
~~~

## lucide-icons/lucide

The icon set in `ui/kit/icons.tsx`, from <https://github.com/lucide-icons/lucide> (`lucide-static`
0.468.0). *Adapted*: each icon's SVG shapes, rewritten as one path per icon with the same
coordinates. Licence text, as it is in the package's `LICENSE`:

~~~text
ISC License

Copyright (c) for portions of Lucide are held by Cole Bemis 2013-2022 as part of Feather (MIT). All other copyright (c) for Lucide are held by Lucide Contributors 2022.

Permission to use, copy, modify, and/or distribute this software for any
purpose with or without fee is hereby granted, provided that the above
copyright notice and this permission notice appear in all copies.

THE SOFTWARE IS PROVIDED "AS IS" AND THE AUTHOR DISCLAIMS ALL WARRANTIES
WITH REGARD TO THIS SOFTWARE INCLUDING ALL IMPLIED WARRANTIES OF
MERCHANTABILITY AND FITNESS. IN NO EVENT SHALL THE AUTHOR BE LIABLE FOR
ANY SPECIAL, DIRECT, INDIRECT, OR CONSEQUENTIAL DAMAGES OR ANY DAMAGES
WHATSOEVER RESULTING FROM LOSS OF USE, DATA OR PROFITS, WHETHER IN AN
ACTION OF CONTRACT, NEGLIGENCE OR OTHER TORTIOUS ACTION, ARISING OUT OF
OR IN CONNECTION WITH THE USE OR PERFORMANCE OF THIS SOFTWARE.
~~~

## uqr

The panel and desktop app bundle [uqr](https://github.com/unjs/uqr) to draw QR codes.

~~~text
MIT License

Copyright (c) Project Nayuki
Copyright (c) 2023 Anthony Fu <https://github.com/antfu>

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
~~~
