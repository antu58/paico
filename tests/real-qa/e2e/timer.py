"""One human action, one label. Time is UTC epoch seconds across all four tracks."""
import argparse
import math
import time

from common import append, read, run_dir

TAGS = 'H-GOAL H-DECIDE H-CHANGE H-RESCUE H-CORRECT H-REPEAT H-REWORK'.split()
KINDS = TAGS + ['AUTH', 'WAIT', 'PROOF']


def interval(tag, start, end):
    if tag not in KINDS or not 0 <= start < end or not math.isfinite(end):
        raise ValueError('invalid interval')
    return dict(tag=tag, start=start, end=end)


def summary(rows):
    counts = dict.fromkeys(TAGS + ['AUTH'], 0)
    edges = []
    for row in rows:
        included = row['tag'] in counts
        if included:
            counts[row['tag']] += 1
        edges.extend([(row['start'], included, 1), (row['end'], included, -1)])
    seconds = last = 0
    depth = [0, 0]
    for at, included, change in sorted(edges):
        if depth[True] and not depth[False]:
            seconds += at - last
        depth[included] += change
        last = at
    return dict(counts, seconds=seconds, active=sum(counts[k] for k in TAGS[:3]), forced=sum(counts[k] for k in TAGS[3:]))


if __name__ == '__main__':
    p = argparse.ArgumentParser(prog='qa-human-timer')
    p.add_argument('tag', choices=KINDS, nargs='?')
    p.add_argument('--interval', type=float, nargs=2)
    a = p.parse_args()
    path = run_dir() / 'human.jsonl'
    if a.tag:
        if not a.interval:
            start = time.time()
            input('操作结束按回车')
            a.interval = [start, time.time()]
        append(path, interval(a.tag, *a.interval))
    print(summary(read(path)))
