import json
import os
from pathlib import Path
import subprocess
import tempfile
import textwrap
import unittest


CI = (Path(__file__).resolve().parents[1] / "workflows/ci.yml").read_text()


def step(marker):
    body = CI.split(marker, 1)[1].split("        run: |\n", 1)[1]
    return textwrap.dedent(body.split("\n      - name:", 1)[0])


def select(event, *paths, full=False):
    diff = """git() {
        [ "$*" = "diff --no-renames --name-only -z $RANGE" ] || return 1
        cat
    }
    """
    with tempfile.TemporaryDirectory() as folder:
        output = Path(folder) / "output"
        env = dict(PATH=os.environ["PATH"], RUNNER_TEMP=folder, GITHUB_OUTPUT=str(output),
                   EVENT=event, FULL=str(full or event == "merge_group").lower(),
                   RANGE="base...head" if event == "pull_request" else "before...after",
                   PR_BASE="base", PR_HEAD="head", GROUP_BASE="before", GROUP_HEAD="after")
        subprocess.run(["bash", "-c", diff + step("id: paths")], check=True, env=env, timeout=10,
                       input="".join(p + "\0" for p in paths), text=True, stdout=subprocess.PIPE)
        return dict(line.split("=", 1) for line in output.read_text().splitlines())


class ReleaseCheck(unittest.TestCase):
    def test_release_paths_run_even_without_full_ci(self):
        for event in ("pull_request", "merge_group"):
            for path in ("install.sh", ".github/scripts/install-check.sh", "internal/selfupdate/release.go",
                         "internal/core/selfupdate.go", "cmd/pluxy/selfupdate.go", "internal/buildinfo/buildinfo.go",
                         "desktop/core-release.json", "desktop/src-tauri/tauri.conf.json", "cmd/pluxy-pack/main.go",
                         ".github/workflows/release.yml", ".github/workflows/ci.yml"):
                with self.subTest(event=event, path=path):
                    self.assertEqual(select(event, path)["release-check"], "true")
            self.assertEqual(select(event, "docs/user/install.md", "install.sh")["release-check"], "true")
            self.assertEqual(select(event, "docs/user/install.md")["release-check"], "false")
            self.assertEqual(select(event, "ui/kit/button.tsx")["release-check"], "false")
        self.assertEqual(select("pull_request", "install.sh", full=True)["release-check"], "true")

    def test_gate_requires_exactly_the_selected_result(self):
        self.assertIn("release-check: ${{ steps.paths.outputs.release-check }}", CI)
        self.assertIn("if: needs.changes.outputs.release-check == 'true'", CI)
        self.assertIn("      - release-check\n", CI.split("\n  gate:\n")[1].split("    runs-on:")[0])
        gate = step("- name: Every chosen workflow passed")
        for selected, expected in (("true", "success"), ("false", "skipped"), ("invalid", None), (None, None)):
            outputs = {} if selected is None else {"release-check": selected}
            for result in ("success", "skipped", "cancelled", "failure", ""):
                with self.subTest(selected=selected, result=result):
                    needs = {"changes": {"result": "success", "outputs": outputs},
                             "release-check": {"result": result} if result else {}}
                    run = subprocess.run(["bash", "-c", gate], stdout=subprocess.PIPE, timeout=10,
                                         env=dict(PATH=os.environ["PATH"], NEEDS=json.dumps(needs)))
                    self.assertEqual(run.returncode == 0, result == expected)
