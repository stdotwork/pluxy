import json
import os
import subprocess
import sys
import time

GATE_STEP = "Every chosen workflow passed"
POLL_SECONDS = 60
API_TRIES = 20
API_RETRY_SECONDS = 30

SKIP, WAIT, PASS, FAIL = "skip", "wait", "pass", "fail"


def find_job(jobs, name):
    return next((job for job in jobs if job.get("name") == name), None)


def job_summary(job):
    steps = [f"{step.get('name')}={step.get('conclusion')}" for step in job.get("steps") or []]
    return f"{job.get('name')} {job.get('status')}/{job.get('conclusion')}, steps [{', '.join(steps)}]"


def judge(run, reply):
    run_id, jobs = run["id"], reply["jobs"]
    if reply["total_count"] != len(jobs):
        return WAIT, f"run {run_id}: GitHub listed {len(jobs)} of its {reply['total_count']} jobs"
    changes = find_job(jobs, "changes")
    if changes is None:
        if run.get("conclusion") == "cancelled" and not jobs:
            return SKIP, f"run {run_id} was cancelled before any of its jobs started"
        return WAIT, f"run {run_id} ({run.get('conclusion')}) has no changes job listed yet"
    if changes.get("status") != "completed" or changes.get("conclusion") is None:
        return WAIT, f"run {run_id}: {job_summary(changes)}"
    if changes.get("conclusion") in ("skipped", "cancelled"):
        return SKIP, f"run {run_id} chose no workflows (changes {changes.get('conclusion')})"
    gate = find_job(jobs, "gate")
    if gate is None:
        return WAIT, f"full run {run_id} has no gate job listed yet"
    step = next((s for s in gate.get("steps") or [] if s.get("name") == GATE_STEP), None)
    if gate.get("status") != "completed" or step is None or step.get("status") != "completed" or step.get("conclusion") is None:
        return WAIT, f"full run {run_id}: {job_summary(gate)}"
    passed = changes.get("conclusion") == "success" and step.get("conclusion") == "success"
    message = f"last full run {run_id}: changes {changes.get('conclusion')}, workflows checked {step.get('conclusion')}"
    return (PASS if passed else FAIL), message


def earlier_runs(listing, me):
    started_at = me.get("run_started_at") or me["created_at"]
    rerun = started_at != me["created_at"]
    return [
        run
        for run in listing
        if run["id"] != me["id"]
        and (run["created_at"] < started_at or run["created_at"] == started_at and (rerun or run["id"] < me["id"]))
    ]


def same_second_peers(listing, me):
    started_at = me.get("run_started_at") or me["created_at"]
    if started_at != me["created_at"]:
        return []
    return [run for run in listing if run["id"] > me["id"] and run["created_at"] == started_at]


def decide(runs, jobs_of):
    for run in sorted(runs, key=lambda r: (r["created_at"], r["id"]), reverse=True):
        verdict, message = judge(run, jobs_of(run["id"]))
        if verdict != SKIP:
            return verdict, message
        print(message, flush=True)
    return FAIL, "no full run of this commit found"


def gh(path, paginate=False, sleep=time.sleep):
    command = ["gh", "api", path] + (["--paginate", "--slurp"] if paginate else [])
    for attempt in range(1, API_TRIES + 1):
        done = subprocess.run(command, capture_output=True, text=True)
        if done.returncode == 0:
            return json.loads(done.stdout)
        print(f"gh api {path} failed (try {attempt} of {API_TRIES}): {done.stderr.strip()}", flush=True)
        if attempt < API_TRIES:
            sleep(API_RETRY_SECONDS)
    raise RuntimeError(f"gh api {path} kept failing")


def main(env, api=gh, sleep=time.sleep):
    repo, sha, run_id = env["REPO"], env["HEAD_SHA"], int(env["RUN_ID"])
    me = api(f"repos/{repo}/actions/runs/{run_id}")

    def jobs_of(id):
        pages = api(f"repos/{repo}/actions/runs/{id}/jobs?per_page=100", paginate=True)
        jobs = [job for page in pages for job in page["jobs"]]
        return {"total_count": max((page["total_count"] for page in pages), default=0), "jobs": jobs}

    while True:
        pages = api(f"repos/{repo}/actions/workflows/ci.yml/runs?head_sha={sha}&event=pull_request&per_page=100", paginate=True)
        listing = [run for page in pages for run in page["workflow_runs"]]
        runs = earlier_runs(listing, me)
        pending = [str(run["id"]) for run in runs if run["status"] != "completed"]
        if pending:
            print(f"waiting for runs {' '.join(pending)}", flush=True)
        else:
            verdict, message = decide(runs + same_second_peers(listing, me), jobs_of)
            if verdict != WAIT:
                print(message, flush=True)
                return 0 if verdict == PASS else 1
            print(f"waiting for GitHub to list the result: {message}", flush=True)
        sleep(POLL_SECONDS)


if __name__ == "__main__":
    sys.exit(main(os.environ))
