"""Offline regression tests for the one-way platform export."""
from contextlib import redirect_stdout
import importlib.util
import io
import json
from pathlib import Path
import subprocess
import tempfile
import unittest


def load_exporter():
    path = Path(__file__).with_name('sync-platform-base.py')
    spec = importlib.util.spec_from_file_location('exporter', path)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


class ExportTest(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        root = Path(tmp.name)
        self.source = root / 'upstream'
        self.source.mkdir()
        self.exporter = load_exporter()
        self.exporter.ROOT = root / 'project'
        self.exporter.ROOT.mkdir()
        self.exporter.OUTPUT = self.exporter.ROOT / 'platform'
        self.git('init', '-q')
        for module in self.exporter.MODULES:
            self.put(module + '/go.mod', 'module example.com/fixture\n')
        for path in ['web/index.html', 'design-system/file', 'push-platform/sdk/client.go',
                     'Identity/docs/page.md', 'event-platform/examples/demo.json']:
            self.put(path, 'excluded')
        self.put('Identity/internal/app/app.go', 'mux.HandleFunc("GET /internal/admin-session", probe)')
        self.put('gateway/demo.go', 'package demo\n')
        self.git('add', '.')
        self.commit()

    def git(self, *args):
        return subprocess.check_output(['git', '-C', self.source, *args])

    def commit(self):
        self.git('-c', 'user.name=Fixture', '-c', 'user.email=fixture@example.com',
                 '-c', 'commit.gpgsign=false', 'commit', '-qm', 'fixture')

    def put(self, path, data):
        target = self.source / path
        target.parent.mkdir(parents=True, exist_ok=True)
        target.write_text(data)

    def export(self):
        with redirect_stdout(io.StringIO()):
            self.exporter.sync(self.source)
        root = self.exporter.OUTPUT
        return {file.relative_to(root).as_posix(): file.read_bytes()
                for file in root.rglob('*') if file.is_file()}

    def test_commit_only_allowlist_and_idempotence(self):
        self.put('gateway/demo.go', 'modified')
        self.git('add', 'gateway/demo.go')
        self.put('gateway/untracked.go', 'untracked')
        before = self.git('status', '--short')
        snapshot = self.export()
        self.assertEqual(snapshot, self.export())
        self.assertEqual(before, self.git('status', '--short'))
        self.assertEqual(b'package demo\n', snapshot['gateway/demo.go'])
        self.assertNotIn('gateway/untracked.go', snapshot)
        self.assertNotIn(b'excluded', snapshot.values())
        self.assertEqual(len(snapshot) - 1, json.loads(snapshot['SYNC_MANIFEST.json'])['file_count'])

    def test_rejects_identity_without_admin_probe(self):
        self.put('Identity/internal/app/app.go', 'package app')
        self.git('add', '.')
        self.commit()
        with self.assertRaisesRegex(SystemExit, 'admin-session'):
            self.export()

    def test_rejected_export_preserves_previous_snapshot(self):
        previous = self.export()
        self.put('gateway/demo.go', 'package demo // ' + 'ghp_' + 'x' * 36)
        self.git('add', 'gateway/demo.go')
        self.commit()
        with self.assertRaisesRegex(SystemExit, 'Unsafe entry'):
            self.export()
        output = self.exporter.OUTPUT
        self.assertEqual(previous['gateway/demo.go'], (output / 'gateway/demo.go').read_bytes())
        (output / 'web').mkdir()
        with self.assertRaisesRegex(SystemExit, 'Unexpected directory'):
            self.exporter.check(output)


if __name__ == '__main__':
    unittest.main()
