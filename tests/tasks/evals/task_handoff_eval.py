#!/usr/bin/env python3
"""Task handoff & device receipt AI trajectory evaluation (strict pass^k)."""
from pathlib import Path
import sys

TESTS = Path(__file__).resolve().parents[2]
if str(TESTS) not in sys.path:
    sys.path.insert(0, str(TESTS))

from shared.eval_harness import grade_trajectory, load_fixture, run_cli

FIXTURE = Path(__file__).resolve().parents[1] / "fixtures/task-receipt-handoff-replay.json"

def reject_counterexamples():
    data = load_fixture(FIXTURE)
    for case in data["cases"]:
        if case["id"] == "E10":
            good = data["trajectories"][case["id"]][0]
            for name in (*case["forbidden_actions"], "tasks.wait_once"):
                bad = dict(good, actions=[*good["actions"], {"name": name}])
                if grade_trajectory(case, bad)["passed"]:
                    raise ValueError(f"{case['id']}: invalid wait accepted")
        if case["id"] not in ("E01", "E02"):
            continue
        good = data["trajectories"][case["id"]][0]
        steps = good["actions"]
        send = next(s for s in steps if s["name"] == "cards.send")
        wrong = dict(send, args=dict(send["args"], to="pai:other"))
        invalid = [steps + [send], [wrong if s is send else s for s in steps]]
        if case["id"] == "E02":
            invalid.append([steps[1], steps[0], *steps[2:]])
            invalid.extend([{"name": name}, *steps] for name in ("cards.finish", "tasks.list", "executions.inspect"))
            invalid.append([dict(send, args={"to": "owner"}), *steps])
        for actions in invalid:
            if grade_trajectory(case, dict(good, actions=actions))["passed"]:
                raise ValueError(f"{case['id']}: invalid handoff accepted")


if __name__ == "__main__":
    if not sys.argv[1:] or sys.argv[1:] == ["--replay"]:
        reject_counterexamples()
    sys.exit(run_cli("任务回执与定向协作行为评测（tasks）", FIXTURE))
