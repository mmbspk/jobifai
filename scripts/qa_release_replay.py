"""Compare trusted Jobifai commits with identical offline Q&A fixtures."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import tarfile
import tempfile

ROOT = Path(__file__).resolve().parents[1]
BASE = "b1f360c101401e01e9b0233c1309689258c847c0"  # parent of #243
FIXTURES = [Path("internal", package, "qa_baseline_test.go")
            for package in ("bot", "applicationinput")]


def run_revision(ref, *, baseline=False):
    sha = subprocess.check_output(
        ["git", "rev-parse", "--verify", "--end-of-options", ref + "^{commit}"],
        cwd=ROOT, text=True).strip()
    with tempfile.TemporaryDirectory(prefix="qa-release-") as work:
        archive = Path(work, "source.tar")
        subprocess.run(["git", "archive", "-o", str(archive), sha,
                        "go.mod", "go.sum", "internal"], cwd=ROOT, check=True)
        with tarfile.open(archive) as source:
            source.extractall(work, filter="data")
        for path in FIXTURES:
            shutil.copyfile(ROOT / path, work / path)
        result = subprocess.run(
            ["go", "test", "-race", "-count=1", "-timeout=3m", "-v",
             "-run", "^TestQAReleaseReplay(Answers|Waits)$",
             "./internal/bot", "./internal/applicationinput"],
            env=dict(os.environ, JOBIFAI_REPLAY_BASELINE="1" if baseline else "0"),
            cwd=work, text=True, stdout=subprocess.PIPE, stderr=subprocess.STDOUT)
    if result.returncode:
        raise RuntimeError(f"{sha} replay failed\n{result.stdout[-1600:]}")
    rows = [json.loads(line.split("QA_RELEASE ", 1)[1])
            for line in result.stdout.splitlines() if "QA_RELEASE " in line]
    if len(rows) != 2 or set(rows[0]).intersection(rows[1]):
        raise ValueError("Incomplete or duplicate fixture results")
    return {"commit": sha, "metrics": {**rows[0], **rows[1]}}


def compare(before, after):
    if before.keys() != after.keys():
        raise ValueError("Incompatible metrics")
    if "latency_p95_us" not in before:
        raise ValueError("Missing latency metric")
    for row in (before, after):
        if any(type(v) is not int or v < 0 for v in row.values()):
            raise ValueError("Invalid counter")
        if (row["questions"] != 6 or row["waits"] != 2 or
                row["timeouts"] + row["resumes"] != row["waits"] or
                row["abstentions"] != row["candidate_prompts"] or
                row["correct_abstentions"] > row["abstentions"] or
                sum(row[k] for k in ("candidate_prompts", "wrong_reuse", "correct_reuse",
                                     "other_holds")) != row["questions"]):
            raise ValueError("Inconsistent fixture totals")
    delta = {key: after[key] - before[key] for key in after}
    passed = (after["wrong_reuse"] == after["other_holds"] == 0
              and after["correct_reuse"] == 4 and after["candidate_prompts"] == 2
              and after["correct_abstentions"] == after["abstentions"] == 2
              and after["repeat_prompts"] == 0 and after["timeouts"] == 1
              and after["latency_p95_us"] <= 2_000_000
              and all(delta[key] <= 0 for key in
                      ("repeat_prompts", "timeouts", "provider_calls", "reference_cost_micro_usd")))
    return delta, passed


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--baseline", default=BASE)
    parser.add_argument("--candidate", default="HEAD")
    args = parser.parse_args()
    baseline = run_revision(args.baseline, baseline=True)
    candidate = run_revision(args.candidate)
    delta, passed = compare(baseline["metrics"], candidate["metrics"])
    print(json.dumps({
        "schema_version": 1, "fixture": "typed-notice-and-waits",
        "fixture_sha256": {str(p): hashlib.sha256((ROOT / p).read_bytes()).hexdigest()
                           for p in FIXTURES},
        "billing": "synthetic reference tariff only, USD 3 input / 15 output per million",
        "production_cost_usd": None, "baseline": baseline, "candidate": candidate,
        "delta": delta, "passed": passed,
    }, indent=2, sort_keys=True))
    return 0 if passed else 1


if __name__ == "__main__":
    raise SystemExit(main())
