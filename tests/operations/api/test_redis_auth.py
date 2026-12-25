"""Offline Redis argv guard, including overlays and generated-command sources."""
import re
import subprocess
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[3]
UNSAFE = re.compile(r'--requirepass\b|\bredis-cli\b[^;|&\n]*?(?<![\w-])(?:-a|--pass)\b')


def violations(source):
    # Join shell continuations, YAML list items and wrapped argument arrays.
    source = source.replace('\\\n', ' ')
    return len(UNSAFE.findall(re.sub(r"""\n\s*(?:- )?(?=['"-])""", ' ', source)))


class RedisAuth(unittest.TestCase):
    def test_examples(self):
        self.assertEqual(violations('[redis-server, --requirepass, "${REDIS_PASSWORD}"]'), 1)
        self.assertEqual(violations('redis-cli -h redis \\\n  -a "$REDIS_PASSWORD" ping'), 1)
        self.assertEqual(violations('  - redis-cli\n  - "-a"\n  - ${REDIS_PASSWORD}'), 1)
        self.assertEqual(violations('REDISCLI_AUTH="$REDIS_PASSWORD" redis-cli -e ping'), 0)

    def test_repository(self):
        files = subprocess.check_output([
            'git', 'grep', '-Ilz', '--untracked', '--exclude-standard', '-E', 'redis-(server|cli)|--requirepass',
            '--', '.', ':!*.md', ':!**/.env*', ':!' + Path(__file__).resolve().relative_to(ROOT).as_posix(),
        ], cwd=ROOT).decode().rstrip('\0').split('\0')
        failures = {}
        for name in files:
            count = violations((ROOT / name).read_text(errors='replace'))
            if count:
                failures[name] = count
        self.assertFalse(failures, failures)


if __name__ == '__main__':
    unittest.main()
