"""Negative selectors must fail for the intended reason, not missing dependencies."""
import os
from pathlib import Path
import subprocess
import sys
import unittest


class Selection(unittest.TestCase):
    def test_invalid_and_empty(self):
        mcp = 'mcp/mcp-browser'
        resource = 'chat/message-resource'
        reply = 'chat/reply'
        empty = 'workspace/empty-center-browser'
        env = {k: v for k, v in os.environ.items() if not k.startswith('SKIFF_QA_')}
        for script, args, extra, expected in (
            (mcp, ['chrome', 'dark', ''], {}, 'Expected:'),
            (mcp, ['chrome', 'dark', 'unknown'], {}, 'Expected:'),
            (mcp, [], {'SKIFF_QA_TARGET': ''}, 'AssertionError'),
            ('chat/session-switch-browser', ['chrome', 'invalid', 'info'], {}, 'Invalid session scene'),
            (empty, [], {'SKIFF_QA_CASE': 'invalid'}, 'No matching SKIFF_QA_CASE'),
            (empty, [], {'SKIFF_QA_CASE': ''}, 'No matching SKIFF_QA_CASE'),
            ('skills/member-skills-browser', ['unknown'], {}, '不支持'),
            (mcp, [], {'SKIFF_QA_CASE': 'x'}, '不支持'),
            (reply, [], {}, 'AssertionError'),
            (reply, ['chrome', 'dark', '390', 'zh', ''], {}, 'AssertionError'),
            (reply, ['electron', 'dark', '390', 'en', 'retry'], {}, 'AssertionError'),
            (reply, ['chrome', 'light', '390', 'zh', 'unknown'], {}, 'AssertionError'),
            (reply, ['chrome', 'light', '390', 'zh', 'lost', 'retry'], {}, 'AssertionError'),
            (resource, [], {}, 'Expected:'),
            (resource, ['mobile', 'light', 'files/preview'], {}, 'Expected:'),
            (resource, ['chrome', 'invalid', 'files/preview'], {}, 'Expected:'),
            (resource, ['chrome', 'dark', ''], {}, 'Expected:'),
            (resource, ['chrome', 'dark', 'files/preview', 'files/batch'], {}, 'Expected:'),
            (resource, ['chrome', 'dark', 'files/.*'], {}, 'Expected:'),
            (resource, ['chrome', 'dark', 'files/unknown'], {}, 'Expected exactly one matching'),
            (resource, ['electron', 'light', 'live/move'], {'RESOURCE_SNAPSHOT': ''}, 'BLOCKED:'),
            (resource, ['chrome', 'dark', 'files/preview'], {'SKIFF_QA_TARGET': ''}, '不支持'),
        ):
            with self.subTest(script=script, args=args, extra=extra):
                result = subprocess.run([sys.executable, '-B', 'tests/run.py', f'ui/{script}.audit.cjs', *args],
                                        cwd=Path(__file__).resolve().parents[2], capture_output=True, timeout=15,
                                        env={**env, 'SKIFF_QA_URL': 'http://127.0.0.1:1/', **extra})
                self.assertNotEqual(result.returncode, 0)
                self.assertTrue(expected.encode() in result.stderr)
                self.assertNotIn(b'PASS', result.stdout)
