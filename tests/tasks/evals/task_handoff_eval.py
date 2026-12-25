#!/usr/bin/env python3
"""Task handoff & device receipt AI trajectory evaluation (strict pass^k)."""
from pathlib import Path
import sys

TESTS = Path(__file__).resolve().parents[2]
if str(TESTS) not in sys.path:
    sys.path.insert(0, str(TESTS))

from shared.eval_harness import run_cli

FIXTURE = Path(__file__).resolve().parents[1] / "fixtures/task-receipt-handoff-replay.json"

if __name__ == "__main__":
    sys.exit(run_cli("任务回执与定向协作行为评测（tasks）", FIXTURE))
