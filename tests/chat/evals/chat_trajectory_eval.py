#!/usr/bin/env python3
"""Chat & quoted-reply AI trajectory evaluation (strict pass^k)."""
from pathlib import Path
import sys

TESTS = Path(__file__).resolve().parents[2]
if str(TESTS) not in sys.path:
    sys.path.insert(0, str(TESTS))

from shared.eval_harness import run_cli

FIXTURE = Path(__file__).resolve().parents[1] / "fixtures/quoted-reply-race-710.json"

if __name__ == "__main__":
    sys.exit(run_cli("对话引用与待答行为评测（chat）", FIXTURE))
