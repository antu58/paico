import json
import os
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parents[3]
sys.path[:0] = [str(ROOT / p) for p in ('scripts/check', 'tests', 'tests/scenarios/e2e')]
import runs


def run_dir():
    runs.verify()
    root = Path(os.environ['RUN_DIR'])
    if (root != root.resolve() or root.parent != (ROOT / runs.ROOT) or not runs.ID.fullmatch(root.name)
            or runs.state(root) != 'active' or any(p.is_symlink() or p.stat().st_nlink != 1
                                                  for p in root.rglob('*') if not p.is_dir() or p.is_symlink())):
        raise ValueError('需要独立的活动 RUN_DIR')
    return root


def append(path, row):
    with path.open('a') as f:
        f.write(json.dumps(row, allow_nan=False) + '\n')


def read(path):
    return [json.loads(line) for line in path.read_text().splitlines()] if path.exists() else []
