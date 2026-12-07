import contextlib
import io
import os
import subprocess
import unittest
from unittest import mock

import last_full_run as lfr

REPO = "o/r"
SHA = "f068ee5942a997abc6d12410685ad88e2bdeeb98"
LIGHT = {
    "id": 300,
    "created_at": "2026-12-03T23:34:23Z",
    "run_started_at": "2026-12-03T23:34:23Z",
    "status": "in_progress",
    "conclusion": None,
}
CI_YML = os.path.join(os.path.dirname(os.path.dirname(os.path.abspath(__file__))), "workflows", "ci.yml")


def run(id, created_at, conclusion="success", status="completed"):
    return {"id": id, "created_at": created_at, "status": status, "conclusion": conclusion}


def step(name, conclusion, status="completed"):
    return {"name": name, "status": status, "conclusion": conclusion}


def changes(conclusion="success"):
    return {"name": "changes", "status": "completed", "conclusion": conclusion, "steps": [step("Set up job", "success")]}


def gate(workflows, conclusion=None, status="completed"):
    steps = [step("Set up job", "success"), step(lfr.GATE_STEP, workflows), step("PR checks passed", "success")]
    return {
        "name": "gate",
        "status": status,
        "conclusion": conclusion or ("success" if workflows == "success" else "failure"),
        "steps": steps,
    }


def without_steps(job):
    return dict(job, steps=[])


def listed(jobs, total=None):
    return {"total_count": len(jobs) if total is None else total, "jobs": jobs}


FULL_PASSED = [changes(), gate("success")]
FULL_FAILED = [changes(), gate("failure")]
LIGHT_JOBS = [changes("skipped"), gate("skipped", conclusion="success")]


class FakeApi:
    def __init__(self, listings, jobs, me=LIGHT):
        self.listings = list(listings)
        self.jobs = jobs
        self.me = me

    def __call__(self, path, paginate=False):
        if path == f"repos/{REPO}/actions/runs/{LIGHT['id']}":
            return self.me
        if "/workflows/ci.yml/runs?" in path:
            assert paginate
            listing = self.listings.pop(0) if len(self.listings) > 1 else self.listings[0]
            pages = listing if isinstance(listing, tuple) else (listing,)
            total = sum(len(page) for page in pages) + 1
            return [{"total_count": total, "workflow_runs": page} for page in pages + ([self.me],)]
        assert paginate
        run_id = int(path.split("/runs/")[1].split("/")[0])
        answer = self.jobs[run_id]
        if callable(answer):
            answer = answer()
        if isinstance(answer, tuple):
            return list(answer)
        return [listed(answer)]


def replies(*answers):
    queue = list(answers)
    return lambda: queue.pop(0) if len(queue) > 1 else queue[0]


def check(listings, jobs, me=LIGHT):
    api = FakeApi(listings, jobs, me)
    sleeps = []

    def nap(seconds):
        sleeps.append(seconds)
        if len(sleeps) > 10:
            raise AssertionError("still waiting after 10 polls")

    out = io.StringIO()
    with contextlib.redirect_stdout(out):
        code = lfr.main({"REPO": REPO, "HEAD_SHA": SHA, "RUN_ID": str(LIGHT["id"])}, api=api, sleep=nap)
    return code, out.getvalue(), sleeps


class JudgeTests(unittest.TestCase):
    def test_full_run_whose_workflows_passed_passes(self):
        self.assertEqual(lfr.judge(run(1, "t"), listed(FULL_PASSED))[0], lfr.PASS)

    def test_full_run_whose_workflows_failed_fails(self):
        self.assertEqual(lfr.judge(run(1, "t", "failure"), listed(FULL_FAILED))[0], lfr.FAIL)

    def test_full_run_whose_gate_failed_only_on_pr_checks_passes(self):
        jobs = [changes(), gate("success", conclusion="failure")]
        self.assertEqual(lfr.judge(run(1, "t", "failure"), listed(jobs))[0], lfr.PASS)

    def test_light_run_and_run_cancelled_before_choosing_are_skipped(self):
        self.assertEqual(lfr.judge(run(1, "t"), listed(LIGHT_JOBS))[0], lfr.SKIP)
        self.assertEqual(lfr.judge(run(1, "t", "cancelled"), listed([changes("cancelled")]))[0], lfr.SKIP)
        self.assertEqual(lfr.judge(run(1, "t", "cancelled"), listed([]))[0], lfr.SKIP)

    def test_gate_listed_without_its_steps_waits(self):
        for jobs in (
            [changes(), without_steps(gate("success"))],
            [changes(), without_steps(gate("failure"))],
            [changes()],
            [changes(), gate("success", status="in_progress")],
            [changes(), dict(gate("success"), steps=[step(lfr.GATE_STEP, None, status="in_progress")])],
            [changes(), dict(gate("success"), steps=[step(lfr.GATE_STEP, None)])],
            [dict(changes(), conclusion=None), gate("success")],
        ):
            with self.subTest(jobs=jobs):
                self.assertEqual(lfr.judge(run(1, "t"), listed(jobs))[0], lfr.WAIT)

    def test_completed_run_without_its_changes_job_listed_waits(self):
        for conclusion, jobs in (("success", []), ("failure", []), ("cancelled", [gate("failure")])):
            with self.subTest(conclusion=conclusion, jobs=jobs):
                self.assertEqual(lfr.judge(run(1, "t", conclusion), listed(jobs))[0], lfr.WAIT)

    def test_a_reply_listing_fewer_jobs_than_its_total_waits(self):
        self.assertEqual(lfr.judge(run(1, "t", "cancelled"), listed([], total=1))[0], lfr.WAIT)
        self.assertEqual(lfr.judge(run(1, "t"), listed([changes()], total=2))[0], lfr.WAIT)

    def test_a_failed_changes_job_fails_whatever_the_gate_step_says(self):
        self.assertEqual(lfr.judge(run(1, "t", "failure"), listed([changes("failure"), gate("success")]))[0], lfr.FAIL)

    def test_the_gate_step_name_is_the_one_in_ci_yml(self):
        with open(CI_YML) as f:
            self.assertIn(f"- name: {lfr.GATE_STEP}\n", f.read())

    def test_earlier_runs_are_created_before_this_one_or_in_the_same_second_with_a_lower_id(self):
        listing = [run(299, LIGHT["created_at"]), run(301, LIGHT["created_at"]), run(5, "2026-12-03T23:00:00Z"), LIGHT]
        ids = [r["id"] for r in lfr.earlier_runs(listing, LIGHT)]
        self.assertEqual(ids, [299, 5])

    def test_a_rerun_counts_every_run_created_up_to_the_second_its_attempt_started(self):
        rerun = dict(LIGHT, run_started_at="2026-12-04T01:00:00Z")
        listing = [run(400, "2026-12-04T01:00:00Z"), run(401, "2026-12-04T01:00:01Z"), run(5, "2026-12-03T23:00:00Z"), rerun]
        ids = [r["id"] for r in lfr.earlier_runs(listing, rerun)]
        self.assertEqual(ids, [400, 5])


class MainTests(unittest.TestCase):
    full = run(100, "2026-12-03T23:28:37Z")
    older_full = run(50, "2026-12-03T22:00:00Z")
    light = run(200, "2026-12-03T23:30:00Z")

    def test_passes_when_the_last_full_run_passed(self):
        code, out, _ = check([[self.full]], {100: FULL_PASSED})
        self.assertEqual(code, 0)
        self.assertIn("workflows checked success", out)

    def test_fails_when_the_last_full_run_failed_although_an_older_one_passed(self):
        code, _, _ = check([[self.full, self.older_full]], {100: FULL_FAILED, 50: FULL_PASSED})
        self.assertEqual(code, 1)

    def test_skips_light_runs_to_reach_the_last_full_run(self):
        code, _, _ = check([[self.full, self.light]], {100: FULL_PASSED, 200: LIGHT_JOBS})
        self.assertEqual(code, 0)

    def test_fails_without_a_full_run(self):
        code, out, _ = check([[self.light]], {200: LIGHT_JOBS})
        self.assertEqual(code, 1)
        self.assertIn("no full run of this commit found", out)

    def test_waits_for_earlier_runs_to_finish(self):
        pending = dict(self.full, status="in_progress", conclusion=None)
        code, out, sleeps = check([[pending], [self.full]], {100: FULL_PASSED})
        self.assertEqual(code, 0)
        self.assertIn("waiting for runs 100", out)
        self.assertEqual(sleeps, [lfr.POLL_SECONDS])

    def test_waits_while_the_gate_step_is_missing_then_passes(self):
        stale = [changes(), without_steps(gate("success"))]
        code, out, sleeps = check([[self.full]], {100: replies(stale, stale, FULL_PASSED)})
        self.assertEqual(code, 0)
        self.assertEqual(len(sleeps), 2)
        self.assertIn("waiting for GitHub to list the result", out)

    def test_waits_while_the_gate_step_is_missing_then_fails(self):
        stale = [changes(), without_steps(gate("failure"))]
        code, _, sleeps = check([[self.full]], {100: replies(stale, FULL_FAILED)})
        self.assertEqual(code, 1)
        self.assertEqual(len(sleeps), 1)

    def test_a_newer_full_run_without_its_jobs_listed_never_falls_back_to_an_older_pass(self):
        code, _, sleeps = check([[self.full, self.older_full]], {100: replies([], FULL_FAILED), 50: FULL_PASSED})
        self.assertEqual(code, 1)
        self.assertEqual(len(sleeps), 1)

    def test_a_run_cancelled_before_any_job_falls_back_to_the_full_run_before_it(self):
        cancelled = run(150, "2026-12-03T23:29:00Z", "cancelled")
        code, _, _ = check([[cancelled, self.full]], {150: [], 100: FULL_PASSED})
        self.assertEqual(code, 0)

    def test_a_rerun_light_run_counts_full_runs_created_before_the_rerun_started(self):
        older_light = dict(LIGHT, created_at="2026-12-03T23:00:00Z", run_started_at="2026-12-04T01:00:00Z")
        newer_full = run(400, "2026-12-03T23:40:00Z", "failure")
        code, out, _ = check([[newer_full, self.older_full]], {400: FULL_FAILED, 50: FULL_PASSED}, me=older_light)
        self.assertEqual(code, 1)
        self.assertIn("last full run 400", out)

    def test_a_full_run_created_in_the_same_second_with_a_higher_id_is_the_one_that_counts(self):
        peer = run(301, LIGHT["created_at"])
        code, out, _ = check([[peer, self.older_full]], {301: FULL_PASSED, 50: FULL_FAILED})
        self.assertEqual(code, 0)
        self.assertIn("last full run 301", out)

    def test_a_failed_full_run_created_in_the_same_second_fails_although_an_older_one_passed(self):
        peer = run(301, LIGHT["created_at"], "failure")
        code, out, _ = check([[peer, self.older_full]], {301: FULL_FAILED, 50: FULL_PASSED})
        self.assertEqual(code, 1)
        self.assertIn("last full run 301", out)

    def test_a_light_run_created_in_the_same_second_is_not_waited_for(self):
        peer = run(301, LIGHT["created_at"], None, "in_progress")
        peer_jobs = [changes("skipped"), gate("skipped", conclusion=None, status="in_progress")]
        code, _, sleeps = check([[peer, self.older_full]], {301: peer_jobs, 50: FULL_PASSED})
        self.assertEqual((code, sleeps), (0, []))

    def test_a_run_created_in_the_same_second_without_its_changes_job_finished_is_waited_for_then_judged(self):
        peer = run(301, LIGHT["created_at"], None, "in_progress")
        running = [dict(changes(), status="in_progress", conclusion=None)]
        code, out, sleeps = check([[peer, self.older_full]], {301: replies([], running, LIGHT_JOBS), 50: FULL_PASSED})
        self.assertEqual(code, 0)
        self.assertEqual(sleeps, [lfr.POLL_SECONDS, lfr.POLL_SECONDS])
        self.assertIn("waiting for GitHub to list the result", out)

    def test_jobs_on_several_pages_are_read_together(self):
        pages = ({"total_count": 2, "jobs": [changes()]}, {"total_count": 2, "jobs": [gate("success")]})
        code, _, sleeps = check([[self.full]], {100: pages})
        self.assertEqual((code, sleeps), (0, []))

    def test_runs_on_several_pages_are_read_together(self):
        code, out, _ = check([([self.older_full], [self.full])], {100: FULL_FAILED, 50: FULL_PASSED})
        self.assertEqual(code, 1)
        self.assertIn("last full run 100", out)


class GhTests(unittest.TestCase):
    def test_retries_a_failing_call_then_returns_its_reply(self):
        failed = subprocess.CompletedProcess([], 1, "", "gh: Server Error (HTTP 502)")
        ok = subprocess.CompletedProcess([], 0, '{"id": 1}', "")
        sleeps = []
        with mock.patch.object(lfr.subprocess, "run", side_effect=[failed, failed, ok]), contextlib.redirect_stdout(io.StringIO()):
            self.assertEqual(lfr.gh("repos/o/r", sleep=sleeps.append), {"id": 1})
        self.assertEqual(sleeps, [lfr.API_RETRY_SECONDS] * 2)

    def test_gives_up_after_its_tries(self):
        failed = subprocess.CompletedProcess([], 1, "", "gh: Server Error (HTTP 502)")
        sleeps = []
        with mock.patch.object(lfr.subprocess, "run", return_value=failed) as called, contextlib.redirect_stdout(io.StringIO()):
            with self.assertRaises(RuntimeError):
                lfr.gh("repos/o/r", sleep=sleeps.append)
        self.assertEqual(called.call_count, lfr.API_TRIES)
        self.assertEqual(len(sleeps), lfr.API_TRIES - 1)

    def test_paginated_calls_slurp_every_page(self):
        ok = subprocess.CompletedProcess([], 0, "[]", "")
        with mock.patch.object(lfr.subprocess, "run", return_value=ok) as called:
            lfr.gh("repos/o/r/actions/runs/1/jobs", paginate=True)
        self.assertEqual(called.call_args.args[0][-2:], ["--paginate", "--slurp"])


if __name__ == "__main__":
    unittest.main()
