"""Negative selectors must fail for the intended reason, not missing dependencies."""
import os
from pathlib import Path
import subprocess
import tempfile
import sys
import unittest


from run import TESTS, entry


class Selection(unittest.TestCase):
    def test_published_paths(self):
        for old, new in {
            'api/chat/verify.py': 'chat/api/verify.py',
            'e2e/chat/verify.py': 'chat/e2e/verify.py',
            'api/notifications/verify_push.py': 'workspace/api/verify_push.py',
            'api/quota/verify_quota_registration.py': 'operations/api/verify_quota_registration.py',
            'e2e/workspace/verify_all.py': 'workspace/e2e/verify_all.py',
            'e2e/upgrade/verify.py': 'operations/e2e/verify_upgrade.py',
            'e2e/events/verify.py': 'workspace/e2e/verify_events.py',
            'ui/account/account-safety.audit.cjs': 'auth/ui/account-safety.audit.cjs',
            'ui/members/soft-avatars-browser.audit.cjs': 'workspace/ui/soft-avatars-browser.audit.cjs',
            'ui/mcp/mcp-browser.audit.cjs': 'extensions/ui/mcp-browser.audit.cjs',
            'ui/branding/verify-icon-pack.py': 'workspace/ui/verify-icon-pack.py',
            'security/gateway/verify-nginx.py': 'operations/api/verify-nginx.py',
        }.items():
            with self.subTest(old=old):
                self.assertEqual(entry(old), new)
                self.assertEqual(entry('tests/' + new), new)
                self.assertTrue((TESTS / new).is_file())
        for invalid in ('ui/../verify.py', '/tmp/verify.py', 'e2e/retired/smoke.mjs'):
            with self.assertRaises(SystemExit):
                entry(invalid)

    def test_benchmark_only_checks_real_names_even_when_regular_tests_are_disabled(self):
        from check_release_exit import check_go
        with tempfile.TemporaryDirectory() as tmp:
            Path(tmp, "probe_test.go").write_text("package probe\nfunc BenchmarkMemory(b *testing.B) {}\n")
            args = ["./" + os.path.relpath(tmp, TESTS.parent), "-run", "^$"]
            check_go([*args, "-bench", "^BenchmarkMemory$"])
            for flags in ([], ["-bench", "^BenchmarkMissing$"], ["-bench", "^TestMemory$"]):
                with self.assertRaises(ValueError):
                    check_go([*args, *flags])

    def test_matrix_requires_one_exact_case_or_explicit_all(self):
        script = """
        const {selectCases, selectMatrix} = require('./tests/shared/browser.cjs');
        const assert = require('node:assert/strict');
        const rows = [['chrome','dark'], ['mobile','light']];
        for (const bad of [undefined, '', 'chrome', '.*', 'ALL']) {
          if (bad === undefined) delete process.env.SKIFF_QA_CASE;
          else process.env.SKIFF_QA_CASE = bad;
          assert.throws(() => selectCases(rows), /No matching/);
        }
        process.env.SKIFF_QA_CASE = 'chrome-dark';
        assert.deepEqual(selectCases(rows), [rows[0]]);
        assert.throws(() => selectCases([...rows, rows[0]]));
        process.env.SKIFF_QA_CASE = 'all';
        assert.deepEqual(selectCases(rows), rows);
        assert.throws(() => selectCases([]));
        const sizes = [[390,844],[1440,900]];
        assert.equal(selectMatrix(sizes, ['light','dark']).length, 4);
        process.env.SKIFF_QA_CASE='390-844-light';
        assert.deepEqual(selectMatrix(sizes, ['light','dark']), [[390,844,'light']]);
        """
        subprocess.run(['node', '-e', script], cwd=TESTS.parent, check=True, timeout=5)

    def test_invalid_and_empty(self):
        mcp = 'extensions/ui/mcp-browser'
        resource = 'chat/ui/message-resource'
        reply = 'chat/ui/reply'
        empty = 'workspace/ui/empty-center-browser'
        env = {k: v for k, v in os.environ.items() if not k.startswith('SKIFF_QA_') and k not in ('ONLY','PAICO_PHONE_ONLY')}
        for script, args, extra, expected in (
            ('tasks/ui/running-bookmark-browser', [], {'SKIFF_QA_SURFACE':'notify'}, 'Unknown SKIFF_QA_SURFACE'),
            ('workspace/ui/soft-avatars-browser', [], {'SKIFF_QA_SURFACE':'typo'}, 'Unknown SKIFF_QA_SURFACE'),
            ('workspace/ui/soft-avatars-browser', [], {'SKIFF_QA_CASE':'electron-light'}, 'No matching'),
            ('workspace/ui/soft-avatars-browser', [], {}, 'No matching'),
            ('auth/ui/seat-login', [], {}, 'No matching'),
            ('workspace/ui/sidebar-b2-scenes-browser', [], {'SKIFF_QA_CASE':'download-light'}, 'No matching'),
            ('workspace/ui/sidebar-pattern-b-browser', [], {'SKIFF_QA_LANG':'fr'}, 'Unknown SKIFF_QA_LANG'),
            ('operations/ui/operations-entry-browser', [], {'SKIFF_QA_CASE':'admin'}, 'No matching'),
            ('operations/ui/operations-forms-browser', [], {}, 'No matching'),
            ('operations/ui/quota-group-browser', [], {'SKIFF_QA_CASE':'transfer-web-390-dark-en'}, 'No matching'),
            ('chat/ui/desktop-message-time', [], {'SKIFF_QA_CASE':'390-light-zh'}, 'No matching'),
            ('workspace/ui/core-audit-browser', [], {'SKIFF_QA_CASE':'anything'}, 'No matching'),
            ('workspace/ui/layout-hierarchy-browser', [], {}, 'No matching'),
            ('workspace/ui/workspace-titlebar.audit.js', [], {}, 'No matching'),
            ('workspace/ui/browser-rail-polish.audit.js', [], {'SKIFF_QA_CASE':'missing'}, 'No matching'),
            ('workspace/ui/web-member-panel.audit.js', [], {'SKIFF_QA_CASE':'darwin-1440-light/manage'}, 'No matching'),
            ('workspace/ui/rail-and-member-panel.audit.js', [], {}, 'No matching'),
            ('workspace/ui/overlay-browser.audit.js', [], {}, 'No matching'),
            ('workspace/ui/pai-creation-browser', [], {'SKIFF_QA_CASE':'missing'}, 'No matching'),
            ('workspace/ui/desktop-window-audit.cjs', ['--legacy-overlay'], {}, '不支持'),
            ('tasks/ui/task-tabs-browser', [], {'SKIFF_QA_CASE':'missing'}, 'No matching'),
            ('tasks/ui/task-layout', [], {}, 'No matching'),
            ('tasks/ui/task-lifecycle', [], {'SKIFF_QA_SURFACE':'chrome'}, '不支持'),
            ('workspace/ui/global-search-browser', [], {'SKIFF_QA_MATRIX': 'typo'}, 'No matching'),
            ('workspace/ui/global-search-browser', [], {'SKIFF_QA_MATRIX': 'all','SKIFF_QA_CASE':'typo'}, 'conflicting'),
            (mcp, ['--all'], {'SKIFF_QA_TARGET': 'chrome'}, 'conflicting'),
            ('chat/ui/session-switch-browser', ['--all'], {'SKIFF_QA_TARGET': 'chrome'}, 'conflicting'),
            ('chat/ui/first-person-cards', [], {'ONLY': 'web','SKIFF_QA_CASE':'all'}, 'conflicting'),
            ('chat/ui/chat-queue-browser', [], {'SKIFF_QA_SURFACE': 'chrome','SKIFF_QA_CASE':'all'}, 'conflicting'),
            ('tasks/ui/running-bookmark-browser', [], {'SKIFF_QA_SURFACE':'chrome','SKIFF_QA_CASE':'all'}, 'conflicting'),
            ('chat/ui/topics', [], {'PAICO_PHONE_ONLY':'1','SKIFF_QA_CASE':'all'}, 'conflicting'),
            ('chat/ui/topics', [], {'PAICO_PHONE_ONLY':'1'}, 'No matching'),
            ('devices/ui/local-setup', [], {'SKIFF_QA_CASE':'restart'}, 'No matching'),
            (mcp, ['chrome', 'dark', ''], {}, 'Expected:'),
            (mcp, ['chrome', 'dark', 'unknown'], {}, 'Expected:'),
            (mcp, [], {'SKIFF_QA_TARGET': ''}, 'AssertionError'),
            ('chat/ui/session-switch-browser', ['chrome', 'invalid', 'info'], {}, 'Invalid session scene'),
            ('chat/ui/first-person-cards', [], {'ONLY': 'chrome'}, 'Unknown ONLY'),
            ('chat/ui/chat-queue-browser', ['typing'], {'SKIFF_QA_CASE': 'typo'}, 'No matching'),
            ('chat/ui/history-feedback-browser', [], {'SKIFF_QA_CASE': 'typo'}, 'No matching'),
            ('devices/ui/local-setup', [], {'SKIFF_QA_CASE': 'unknown'}, 'No matching'),
            ('devices/ui/section-help', [], {'SKIFF_QA_CASE': 'unknown'}, 'No matching'),
            ('devices/ui/desktop-installs', ['--agent-menu'], {'SKIFF_QA_CASE': 'unknown'}, 'No matching'),
            (empty, [], {'SKIFF_QA_CASE': 'invalid'}, 'No matching SKIFF_QA_CASE'),
            (empty, [], {'SKIFF_QA_CASE': ''}, 'No matching SKIFF_QA_CASE'),
            ('extensions/ui/member-skills-browser', ['unknown'], {}, '不支持'),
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
                path = script if script.endswith(('.js', '.cjs')) else script + '.audit.cjs'
                result = subprocess.run([sys.executable, '-B', 'tests/run.py', 'tests/' + path, *args],
                                        cwd=Path(__file__).resolve().parents[2], capture_output=True, timeout=15,
                                        env={**env, 'SKIFF_QA_URL': 'http://127.0.0.1:1/', **extra})
                self.assertNotEqual(result.returncode, 0)
                self.assertTrue(expected.encode() in result.stderr)
                self.assertNotIn(b'PASS', result.stdout)
