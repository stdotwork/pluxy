import json
import os
import subprocess
import sys
import tempfile
import unittest

import pr_checks as pc

GITHUB = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))

GOOD = """## Why
The problem.

## What changed
- One thing.

## Scope
Only this.

## Evidence
`go test ./...` printed `ok` for every package.
"""

OLD_530_EVIDENCE = (
    "The first push intentionally reintroduces both guarded behaviors to show the new tests fail in CI. "
    "The failing run and its key lines will be added here, followed by a revert and a passing run."
)

RISKY_LIST = """sdk/protocol/**
extensions/*/login.go
internal/server/server.go
!**/*_test.go
"""


def with_evidence(text):
    return GOOD.replace("`go test ./...` printed `ok` for every package.", text)


class BodyTest(unittest.TestCase):
    def test_good_body_passes(self):
        self.assertEqual(pc.body_problems(GOOD), [])

    def test_crlf_body_passes(self):
        self.assertEqual(pc.body_problems(GOOD.replace("\n", "\r\n")), [])

    def test_optional_sections_in_order_pass(self):
        body = GOOD.replace("## Evidence", "## Tradeoffs\nRejected X.\n\n## Evidence") + "\n## Merge danger\nTwo-way door.\n"
        self.assertEqual(pc.body_problems(body), [])

    def test_missing_scope(self):
        body = GOOD.replace("## Scope\nOnly this.\n\n", "")
        self.assertEqual(pc.body_problems(body), ["missing '## Scope'"])

    def test_missing_evidence(self):
        body = GOOD.split("## Evidence")[0]
        self.assertEqual(pc.body_problems(body), ["missing '## Evidence'"])

    def test_empty_scope(self):
        body = GOOD.replace("Only this.", "<!-- what it covers -->")
        self.assertEqual(pc.body_problems(body), ["'## Scope' is empty"])

    def test_empty_optional_section(self):
        body = GOOD + "\n## Merge danger\n<!-- fill in -->\n"
        self.assertEqual(pc.body_problems(body), ["'## Merge danger' is empty"])

    def test_unfilled_template(self):
        with open(os.path.join(GITHUB, "pull_request_template.md")) as f:
            template = f.read()
        problems = pc.body_problems(template)
        self.assertIn("'## Scope' is empty", problems)
        self.assertIn("'## Evidence' is empty", problems)

    def test_text_before_first_heading(self):
        problems = pc.body_problems("Summary first.\n\n" + GOOD)
        self.assertEqual(len(problems), 1)
        self.assertIn("before the first", problems[0])

    def test_unknown_heading(self):
        problems = pc.body_problems(GOOD + "\n## Test plan\nRan it.\n")
        self.assertEqual(len(problems), 1)
        self.assertIn("unknown heading '## Test plan'", problems[0])

    def test_out_of_order(self):
        body = "## Scope\nOnly this.\n\n## Why\nThe problem.\n\n## Evidence\nRan `make test`: ok.\n"
        problems = pc.body_problems(body)
        self.assertEqual(len(problems), 1)
        self.assertIn("'## Why' is out of order", problems[0])

    def test_repeated_heading(self):
        problems = pc.body_problems(GOOD + "\n## Evidence\nAgain: ok.\n")
        self.assertEqual(len(problems), 1)
        self.assertIn("'## Evidence' is out of order or repeated", problems[0])

    def test_heading_inside_code_fence_is_not_a_heading(self):
        body = with_evidence("Output:\n```\n## Scope\nnot a heading\n```\nand `ok` at the end.")
        self.assertEqual(pc.body_problems(body), [])

    def test_bot_footer_is_not_content(self):
        body = GOOD.replace("`go test ./...` printed `ok` for every package.\n", "")
        body += "\n<!-- codesmith:footer -->\n---\n<sup>Open in a tool</sup>\n<!-- /codesmith:footer -->\n"
        self.assertEqual(pc.body_problems(body), ["'## Evidence' is empty"])

    def test_old_pr_530_evidence_fails(self):
        problems = pc.body_problems(with_evidence(OLD_530_EVIDENCE))
        self.assertEqual(len(problems), 1)
        self.assertIn("'will be added'", problems[0])

    def test_placeholders_fail(self):
        for text in [
            "TBD",
            "TODO: run the suite",
            "Results to follow.",
            "Screenshots coming soon.",
            "The output will be posted after CI.",
            "I will add the run output once it finishes.",
            "Logs added later.",
            "n/a",
            "None",
            "-",
        ]:
            with self.subTest(text=text):
                self.assertEqual(len(pc.body_problems(with_evidence(text))), 1)

    def test_real_evidence_passes(self):
        for text in [
            "`go test -race ./internal/cred` printed `ok  github.com/stdotwork/pluxy/internal/cred  1.2s`.",
            "Before: the request failed with 401. After: it returns 200. The test fails on the old code with `got 401, want 200`.",
            "Reverting the fix makes `TestX` fail with `unexpected todo list`; with the fix it passes.",
        ]:
            with self.subTest(text=text):
                self.assertEqual(pc.body_problems(with_evidence(text)), [])


class DocsOnlyTest(unittest.TestCase):
    def test_docs_only(self):
        self.assertTrue(pc.docs_only(["docs/operations/ci.md", "docs/internals/architecture.md", "README.md", "ui/README.md", "AGENTS.md"]))

    def test_nested_product_readmes_are_docs(self):
        self.assertTrue(pc.docs_only(["coding-tools/agent-usage/README.md", "sdk/protocol/testdata/app-manifests/README.md"]))

    def test_new_package_readme_is_docs(self):
        self.assertTrue(pc.docs_only(["new-package/README.md"]))

    def test_readmes_outside_the_product_are_not_docs(self):
        self.assertFalse(pc.docs_only([".github/scripts/README.md"]))

    def test_code_is_not_docs(self):
        self.assertFalse(pc.docs_only(["docs/operations/ci.md", "internal/cred/store.go"]))

    def test_workflow_is_not_docs(self):
        self.assertFalse(pc.docs_only(["docs/operations/ci.md", ".github/workflows/ci.yml"]))

    def test_markdown_that_tests_read_is_not_docs(self):
        self.assertFalse(pc.docs_only(["ui/tests/terms.md"]))

    def test_no_files_is_not_docs(self):
        self.assertFalse(pc.docs_only([]))


class GlobTest(unittest.TestCase):
    def test_star_stays_in_one_folder(self):
        self.assertTrue(pc.matches("extensions/codex/login.go", ["extensions/*/login.go"]))
        self.assertFalse(pc.matches("extensions/codex/sub/login.go", ["extensions/*/login.go"]))

    def test_double_star_crosses_folders(self):
        self.assertTrue(pc.matches("sdk/protocol/testdata/a/b.json", ["sdk/protocol/**"]))
        self.assertTrue(pc.matches("a/b/x_test.go", ["**/*_test.go"]))
        self.assertTrue(pc.matches("x_test.go", ["**/*_test.go"]))

    def test_dot_is_literal(self):
        self.assertFalse(pc.matches("internal/server/serverXgo", ["internal/server/server.go"]))


class ReviewTest(unittest.TestCase):
    def test_risky_file_without_label_fails(self):
        lines = pc.review_problems(["internal/server/server.go", "README.md"], [], RISKY_LIST)
        self.assertEqual(lines[1], "  internal/server/server.go")
        self.assertIn("add the 'review-passed' label", lines[-1])
        self.assertEqual(len(lines), 3)

    def test_label_passes(self):
        self.assertEqual(pc.review_problems(["sdk/protocol/frame.go"], ["review-passed"], RISKY_LIST), [])

    def test_other_label_does_not_pass(self):
        self.assertNotEqual(pc.review_problems(["sdk/protocol/frame.go"], ["full-ci", "bug"], RISKY_LIST), [])

    def test_no_risky_file_passes(self):
        self.assertEqual(pc.review_problems(["internal/usage/usage.go", "docs/operations/ci.md"], [], RISKY_LIST), [])

    def test_test_files_are_excluded(self):
        self.assertEqual(pc.review_problems(["sdk/protocol/frame_test.go", "internal/server/server_test.go"], [], RISKY_LIST), [])

    def test_test_file_beside_code_still_fails(self):
        lines = pc.review_problems(["sdk/protocol/frame_test.go", "sdk/protocol/frame.go"], [], RISKY_LIST)
        self.assertEqual(lines[1:-1], ["  sdk/protocol/frame.go"])

    def test_wildcard_folder(self):
        lines = pc.review_problems(["extensions/xai/login.go"], [], RISKY_LIST)
        self.assertEqual(lines[1:-1], ["  extensions/xai/login.go"])


class ListTest(unittest.TestCase):
    def test_stale_pattern_is_found(self):
        tracked = ["sdk/protocol/frame.go", "internal/server/server.go"]
        self.assertEqual(pc.stale_patterns(RISKY_LIST, tracked), ["extensions/*/login.go"])

    def test_exclusions_are_not_required_to_match(self):
        tracked = ["sdk/protocol/frame.go", "extensions/a/login.go", "internal/server/server.go"]
        self.assertEqual(pc.stale_patterns(RISKY_LIST, tracked), [])

    def test_shipped_list_matches_files(self):
        tracked = subprocess.run(
            ["git", "ls-tree", "-r", "--full-tree", "--name-only", "HEAD"], capture_output=True, text=True, check=True, cwd=GITHUB
        ).stdout.split("\n")
        with open(os.path.join(GITHUB, "risky-paths.txt")) as f:
            self.assertEqual(pc.stale_patterns(f.read(), tracked), [])


class CommandTest(unittest.TestCase):
    def run_command(self, command, files, **env):
        with tempfile.NamedTemporaryFile(suffix=".nul") as f:
            f.write(b"\0".join(p.encode() for p in files) + b"\0")
            f.flush()
            return subprocess.run(
                [sys.executable, "-B", "-I", os.path.join(GITHUB, "scripts", "pr_checks.py"), command, f.name],
                capture_output=True,
                text=True,
                cwd=os.path.dirname(GITHUB),
                env={**env},
            )

    def test_body_command_fails_on_placeholder_evidence(self):
        done = self.run_command("body", ["internal/cred/store.go"], PR_BODY=with_evidence(OLD_530_EVIDENCE))
        self.assertEqual(done.returncode, 1)
        self.assertIn("will be added", done.stdout)

    def test_body_command_passes_a_good_body(self):
        self.assertEqual(self.run_command("body", ["internal/cred/store.go"], PR_BODY=GOOD).returncode, 0)

    def test_body_command_skips_docs_only_changes(self):
        done = self.run_command("body", ["docs/operations/ci.md"], PR_BODY="no headings at all")
        self.assertEqual(done.returncode, 0)

    def test_body_command_fails_on_a_missing_body(self):
        self.assertEqual(self.run_command("body", ["internal/cred/store.go"]).returncode, 1)

    def test_body_command_skips_a_dependabot_pr_without_a_body(self):
        done = self.run_command("body", ["go.mod"], PR_AUTHOR="dependabot[bot]", PR_BODY="Bumps x from 1 to 2.")
        self.assertEqual(done.returncode, 0)
        self.assertIn("not checked", done.stdout)

    def test_body_command_still_checks_other_authors(self):
        for author in ("someone", "dependabot", "dependabot[bot]-fork", "Dependabot[bot]", ""):
            with self.subTest(author=author):
                done = self.run_command("body", ["go.mod"], PR_AUTHOR=author, PR_BODY="Bumps x from 1 to 2.")
                self.assertEqual(done.returncode, 1)

    def test_review_command_still_applies_to_a_dependabot_pr(self):
        files = ["sdk/protocol/frame.go"]
        done = self.run_command("review", files, PR_AUTHOR="dependabot[bot]", PR_LABELS="[]")
        self.assertEqual(done.returncode, 1)
        self.assertIn("sdk/protocol/frame.go", done.stdout)

    def test_review_command_fails_without_label_and_passes_with_it(self):
        files = ["sdk/protocol/frame.go"]
        bad = self.run_command("review", files, PR_LABELS=json.dumps(["full-ci"]))
        self.assertEqual(bad.returncode, 1)
        self.assertIn("sdk/protocol/frame.go", bad.stdout)
        self.assertEqual(self.run_command("review", files, PR_LABELS=json.dumps(["review-passed"])).returncode, 0)

    def test_review_command_passes_when_nothing_is_risky(self):
        self.assertEqual(self.run_command("review", ["docs/operations/ci.md"], PR_LABELS="[]").returncode, 0)


if __name__ == "__main__":
    unittest.main()
