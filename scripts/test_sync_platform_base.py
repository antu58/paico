"""Offline regression tests for the one-way platform export."""
from contextlib import redirect_stdout
import hashlib
import importlib.util
import io
import json
from pathlib import Path
import shutil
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
        self.put('Identity/internal/app/admin_session.go', '''package app
func (a *App) InternalRoutes() http.Handler {
    mux := http.NewServeMux()
    mux.HandleFunc("GET /internal/admin-session", a.handleAdminSession)
    return mux
}
''')
        self.put('Identity/internal/app/config.go', 'InternalAddr: env("IDENTITY_INTERNAL_ADDR", ""),')
        self.put('Identity/internal/app/server.go', '''
    if config.InternalAddr != "" {
        servers = append(servers, newServer(config.InternalAddr, identity.InternalRoutes()))
    }
''')
        for service in ('file-platform', 'push-platform', 'Identity'):
            self.put(service + '/Dockerfile', f'COPY migrations ./migrations\nCOPY migrations/ /opt/{service}/migrations/\n')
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
        for service in ('file-platform', 'push-platform'):
            self.assertEqual(snapshot[service + '/Dockerfile'], b'COPY migrations ./migrations\n')
        self.assertIn(b'/opt/Identity/migrations/', snapshot['Identity/Dockerfile'])
        self.assertEqual(len(snapshot) - 1, json.loads(snapshot['SYNC_MANIFEST.json'])['file_count'])

    def test_digest_encoding(self):
        content = "e" * 64
        entries = {"folder/b": ["100755", content], "a": ["100644", content]}
        stream = f"100644 a\0{content}\n100755 folder/b\0{content}\n".encode()
        self.assertEqual(self.exporter.digest(entries), hashlib.sha256(stream).hexdigest())

    def test_same_count_drift(self):
        root = self.exporter.OUTPUT
        for change in ("content", "path", "mode", "symlink", "manifest"):
            with self.subTest(change=change):
                self.export()
                path = root / "gateway/demo.go"
                if change == "content":
                    path.write_bytes(b"package evil\n")
                elif change == "path":
                    path.rename(path.with_name("renamed.go"))
                elif change == "mode":
                    path.chmod(0o755)
                elif change == "symlink":
                    path.unlink()
                    path.symlink_to(self.source / "gateway/demo.go")
                else:
                    manifest = root / "SYNC_MANIFEST.json"
                    record = json.loads(manifest.read_text())
                    record.pop("sha256", None)
                    manifest.write_text(json.dumps(record))
                with self.assertRaises(SystemExit):
                    self.exporter.check(root)
                with self.assertRaises(SystemExit):
                    self.export()
                shutil.rmtree(root)

    def test_reviewed_changes_never_mask_an_upstream_change(self):
        self.export()
        root = self.exporter.OUTPUT
        path = root / "gateway/demo.go"
        manifest = root / "SYNC_MANIFEST.json"
        record = json.loads(manifest.read_text())
        upstream = self.exporter.entries(root)
        path.write_bytes(b"package local\n")
        record.update(self.exporter.snapshot(root, upstream))
        manifest.write_text(json.dumps(record))
        self.assertEqual(self.export()["gateway/demo.go"], path.read_bytes())
        self.put("gateway/demo.go", "package upstream")
        self.git("add", ".")
        self.commit()
        with self.assertRaisesRegex(SystemExit, "gateway/demo.go"):
            self.export()
        self.assertEqual(path.read_bytes(), b"package local\n")

    def test_rejects_identity_without_admin_probe(self):
        self.put('Identity/internal/app/admin_session.go', 'package app')
        self.git('add', '.')
        self.commit()
        with self.assertRaisesRegex(SystemExit, 'admin-session'):
            self.export()

    def test_rejects_probe_also_mounted_on_issuer(self):
        self.put('Identity/internal/app/app.go', 'mux.HandleFunc("GET /internal/admin-session", a.handleAdminSession)')
        self.git('add', '.')
        self.commit()
        with self.assertRaisesRegex(SystemExit, 'only on InternalRoutes'):
            self.export()

    def test_rejects_unwired_private_listener(self):
        for path in ('config.go', 'server.go'):
            with self.subTest(path=path):
                relative = 'Identity/internal/app/' + path
                fixture = (self.source / relative).read_text()
                self.put(relative, 'package app')
                self.git('add', '.')
                self.commit()
                with self.assertRaisesRegex(SystemExit, 'IDENTITY_INTERNAL_ADDR'):
                    self.export()
                self.put(relative, fixture)

    def test_keeps_probe_readme_section_but_not_excluded_docs(self):
        self.put('Identity/README.md', '''# Identity

## 仓库内容

## 第一方应用内嵌账号中心

[接入说明](docs/embed.md)

## 运维静态入口的内部探测

Use the private listener.

## 与 Gateway
''')
        self.git('add', '.')
        self.commit()
        text = self.export()['Identity/README.md'].decode()
        self.assertIn('Use the private listener.', text)
        self.assertNotIn('第一方应用内嵌账号中心', text)
        self.assertNotIn('docs/embed.md', text)

    def test_sanitizes_known_example_ranges_and_skips_local_credentials(self):
        address = '.'.join(('10', '1', '2', '7'))
        self.put('gateway/demo.go', f'package demo // proxy {address}')
        self.put('gateway/.env.fixture', 'never export')
        self.put('gateway/fixture.pem', 'never export')
        self.git('add', '.')
        self.commit()
        snapshot = self.export()
        self.assertEqual(b'package demo // proxy 192.0.2.7\n', snapshot['gateway/demo.go'])
        self.assertNotIn('gateway/.env.fixture', snapshot)
        self.assertNotIn('gateway/fixture.pem', snapshot)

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
