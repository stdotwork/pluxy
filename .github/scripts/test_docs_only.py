import subprocess
import unittest
from pathlib import Path

import pr_checks as pc
from test_release_check import select

DOCS = (
    "README.md",
    "AGENTS.md",
    "docs/README.md",
    "docs/user/install.md",
    "ui/README.md",
    "ui/themes/README.md",
    "sdk/protocol/testdata/app-manifests/README.md",
    "coding-tools/agent-usage/README.md",
    "coding-tools/agent-usage/examples/pages/README.md",
    "new-package/README.md",
    ".github/pull_request_template.md",
)
NOT_DOCS = (
    "cmd/pluxy/newpackage/README.md",
    "cmd/pluxy/newpackage/provider/README.md",
    "cmd/pluxy/newpackage/provider/docs/README.md",
    "coding-tools/agent-usage/pages/README.md",
    "coding-tools/codex-sessions/pages/help/README.md",
    "docs/user/example.go",
    "docs/assets/banner-dark.svg",
    "docs/README",
    ".hidden.md",
    ".github/scripts/README.md",
    ".agents/skills/verify-pluxy/features/README.md",
    ".github/workflows/core.yml",
    "ui/tests/terms.md",
    "internal/cred/store.go",
)


class DocsOnly(unittest.TestCase):
    def test_ci_and_the_pr_checks_agree(self):
        for paths, docs in ((DOCS, True), (NOT_DOCS, False)):
            for path in paths:
                with self.subTest(path=path):
                    chosen = select("pull_request", path)
                    self.assertEqual(pc.docs_only([path]), docs)
                    self.assertEqual(chosen["comment-check"], "false" if docs else "true")
                    if docs:
                        self.assertEqual(chosen["docs-check"], "true")

    def test_a_doc_beside_a_file_that_is_not_one_runs_the_full_selection(self):
        for path in NOT_DOCS:
            with self.subTest(path=path):
                self.assertFalse(pc.docs_only(["docs/user/install.md", path]))
                self.assertEqual(select("pull_request", "docs/user/install.md", path)["comment-check"], "true")

    def test_shipped_templates_and_pages_run_the_product_checks(self):
        for path in ("cmd/pluxy/newpackage/provider/README.md", "coding-tools/agent-usage/pages/README.md"):
            with self.subTest(path=path):
                chosen = select("pull_request", path)
                self.assertEqual((chosen["core"], chosen["desktop"]), ("true", "true"))

    def test_shipped_folders_exist(self):
        tracked = subprocess.run(
            ["git", "ls-tree", "-r", "--full-tree", "--name-only", "HEAD"],
            capture_output=True, text=True, check=True, cwd=Path(__file__).parent,
        ).stdout.split("\n")
        self.assertEqual(pc.stale_patterns("\n".join(pc.SHIPPED_PATHS), tracked), [])


if __name__ == "__main__":
    unittest.main()
