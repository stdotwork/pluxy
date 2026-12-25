import unittest

import pr_checks as pc
from test_release_check import select


class DocsOnly(unittest.TestCase):
    def test_ci_and_the_pr_checks_agree(self):
        for path in ("README.md", "AGENTS.md", "docs/README.md", "docs/user/install.md", "ui/README.md",
                     "ui/themes/README.md", "sdk/protocol/testdata/app-manifests/README.md", "new-package/README.md",
                     ".github/pull_request_template.md", ".github/scripts/README.md", ".github/workflows/core.yml",
                     "ui/tests/terms.md", "internal/cred/store.go"):
            with self.subTest(path=path):
                self.assertEqual(select("pull_request", path)["docs-check"] == "true", pc.docs_only([path]))


if __name__ == "__main__":
    unittest.main()
