#!/usr/bin/env python3
"""Export only committed platform sources, including the superproject's pinned gitlinks.

Refresh: python3 scripts/sync-platform-base.py --source /path/to/network-base
With NETWORK_BASE_DIR set, omit --source. Only the generated platform/ tree is replaced.
Scan without the upstream repository: python3 scripts/sync-platform-base.py --check
"""
import argparse
from datetime import date
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import tempfile
import unicodedata

ROOT = Path(__file__).resolve().parents[1]
OUTPUT = ROOT / 'platform'
ASSETS = Path(__file__).with_name('platform-assets')
MODULES = ('Identity', 'gateway', 'file-platform', 'event-platform/tools',
           'push-platform')
EXCLUDED = {'.git', '.github', 'deploy', 'docs', 'scripts', 'examples', 'prototypes', 'node_modules',
            'build', 'dist', 'coverage', 'tmp', 'out', '.cache', '__pycache__', '.local'}
# Match spelling variants without storing literal private identifiers in the export tool.
OWNER = r'hoe[-_]?wo'
BRAND = r'fei[-_]?tian[-_]?cheng[-_]?zi'
PRODUCT = r'fire[-_]?guard'
LEGACY_OWNER = r'or[-_]?ith'
LEGACY_DOMAIN = r'antu[-_]?info\.cn'
LEGACY_APP = r'yue[-_]?ya'
DENY = re.compile('|'.join((OWNER, BRAND, PRODUCT, rf'\b{LEGACY_OWNER}\b', LEGACY_DOMAIN, LEGACY_APP, r'飞天\s*橙子', r'192\.168\.31\.',
    r'hc[-_]?demo', r'华\s*测', r'hua[-_]?ce', r'9JDRY[-_]?RXFY9', r'6ZU8F[-_]?952NA',
    r'huang[-_]?zhen[-_]?xin', r'antu0[-_]?0', r'59\.110\.175\.', r'6JSL4[-_]?9SXPZ',
    r'/Users/zhang[-_]?feng', r'fg[-_]?admin', r'ju[-_]?song', r'林\s*科院',
    r'\b(?:10\.\d+|172\.(?:1[6-9]|2\d|3[01])|192\.168)\.\d+\.\d+\b',
    r'-----BEGIN (?:[A-Z0-9 ]+ )?PRIVATE KEY-----\s*(?:\\n)?[A-Za-z0-9+/]{32}', r'\b(?:ghp_|github_pat_)[\w-]{32,}',
    r'\bAKIA[A-Z0-9]{16}\b')), re.I)
PUBLIC = 'github.com/antu58/paico/platform'
RULES = [
    (rf'github\.com/{OWNER}/network-base', PUBLIC),
    (rf'github\.com/(?:{OWNER}|{LEGACY_OWNER})/identity', PUBLIC + '/Identity'),
    (rf'github\.com/(?:{OWNER}|{LEGACY_OWNER})/gateway', PUBLIC + '/gateway'),
    (rf'ghcr\.io/{OWNER}/(?:network-base-)?', 'skiff-local-'),
    (rf'com\.{OWNER}\.skiff', 'com.paico.app'), (rf'com\.{OWNER}\.{LEGACY_APP}melody', 'com.example.music'),
    (LEGACY_DOMAIN, 'example.com'), (LEGACY_APP, 'example'),
    (r'公司级通用自建消息推送', 'PaiCo 自建消息推送'),
    (BRAND + r'\.com', 'paico.example.com'), (BRAND, 'paico'), (r'飞天\s*橙子', 'PaiCo'),
    (r'fg[-_]?admin', 'example-admin'), (r'X-' + PRODUCT + '-', 'X-Example-'),
    (PRODUCT, 'example-app'), (r'ju[-_]?song', 'example-app'), (r'林\s*科院', '示例研究院'),
    (r'华\s*测', '示例'), (r'hua[-_]?ce', 'example'), (r'hc[-_]?demo', 'example-demo'),
    (rf'轻舟(?:（Skiff）| Skiff)?|Network Base|\b{LEGACY_OWNER}\b', 'PaiCo'),
    (r'skiff-prod', 'paico-example'),
    # Preserve the relationships of trusted proxies in tests using documentation ranges.
    (r'\b10\.0\.0\.0/8\b', '192.0.2.0/25'), (r'\b10\.(?:0\.0|1\.2)\.', '192.0.2.'),
    (r'\b172\.16\.0\.0/12\b', '192.0.2.128/25'), (r'\b172\.16\.1\.9\b', '192.0.2.129'),
    (r'\b172\.16\.2\.3\b', '192.0.2.130'), (r'\b192\.168\.1\.10\b', '198.51.100.10'),
    (r'\b(?:10\.(?:42|99)\.0\.0/16|172\.(?:20|28)\.0\.0/24)\b', '192.0.2.0/24'),
]


def git(repo, *args, data=None):
    return subprocess.check_output(['git', '--no-optional-locks', '-C', repo, *args], input=data,
                                   env={**os.environ, 'GIT_NO_LAZY_FETCH': '1'})


def allowed(path):
    if EXCLUDED.intersection(path.parts) or any(p.startswith('.env') for p in path.parts):
        return False
    if path.suffix.lower() in {'.db', '.sqlite', '.pem', '.key', '.p8', '.p12', '.pfx', '.log', '.pyc'}:
        return False
    return path.parts[:2] != ('push-platform', 'sdk')


def sources(repo, rev, module):
    # ls-files alone sees the checkout/index, which may not match the pinned tree.
    # Intersect with that tree and read Git blobs, never worktree contents or symlinks.
    entry = git(repo, 'ls-tree', rev, '--', module)
    prefix = Path()
    if entry.startswith(b'160000 '):
        prefix = Path(module)
        repo = repo / module
        rev = entry.split()[2].decode()
        if repo.is_symlink() or git(repo, 'rev-parse', '--show-prefix').strip():
            raise SystemExit(f'Missing submodule: {module}')
    scope = [] if prefix.parts else [module]
    tracked = set(git(repo, 'ls-files', '-z', '--with-tree=' + rev, '--', *scope).split(b'\0'))
    files = []
    for item in git(repo, 'ls-tree', '-rz', rev, '--', *scope).split(b'\0'):
        if not item:
            continue
        meta, name = item.split(b'\t', 1)
        mode, kind, oid = meta.split()
        path = prefix / name.decode()
        if name not in tracked or not allowed(path):
            continue
        if mode not in (b'100644', b'100755') or path.is_absolute() or '..' in path.parts:
            raise SystemExit(f'Unsupported source entry: {path}')
        files.append((oid, path, mode == b'100755'))
    if not files:
        raise SystemExit(f'Missing committed sources: {module}')
    blobs = git(repo, 'cat-file', '--batch', data=b''.join(oid + b'\n' for oid, _, _ in files))
    pos = 0
    for oid, path, executable in files:
        end = blobs.index(b'\n', pos)
        actual, kind, size = blobs[pos:end].split()
        if actual != oid or kind != b'blob':
            raise SystemExit(f'Missing blob: {path}')
        pos = end + 1 + int(size) + 1
        yield path, executable, blobs[end+1:pos-1]


def readme(module, text):
    # Upstream standalone publishing, examples and docs aren't part of the snapshot.
    if module == 'Identity':
        text = text.split('## 仓库内容')[0] + '''## 运行与验证

[本机部署](../../deploy/local/README.md)使用同一镜像依次执行迁移、引导和服务启动。
[统一登录与账号中心](../../apps/web/)经 [Gateway](../gateway/) 访问 Identity。

运行 `go test ./...` 验证独立用例。完整集成测试须显式指定一次性 PostgreSQL 数据库
`IDENTITY_TEST_DATABASE_URL`、隔离 Redis 的 `IDENTITY_TEST_REDIS_ADDR` 与 `IDENTITY_TEST_REDIS_PASSWORD`。

''' + '## 第一方应用内嵌账号中心' + text.split('## 第一方应用内嵌账号中心')[1].split('## 与 Gateway')[0]
    elif module == 'gateway':
        text = text.split('## 镜像发行')[0]
    elif module == 'file-platform':
        text = text.split('## 验证与多架构镜像发行')[0].replace('（完整说明、API 示例与 K8s 清单见 [完整接入与使用指南](docs/integration-guide.md)）', '')
    elif module == 'event-platform':
        text = text.split('清单示例：')[0] + '派派协作使用[事件清单](../../../deploy/events/skiff-events.json)初始化本地与 dev 环境。\n'
    elif module == 'push-platform':
        text = re.sub(r'├── docs/.*?(?=└── Dockerfile)', '', text, flags=re.S)
        text = re.sub(r'，作为公司级独立版本化镜像交付.*', '。客户端 SDK 见 [third_party](../../third_party/)。', text)
        text = text.replace('[Push Platform 接入指南](docs/integration-guide.md) 与 ', '')
    text = re.sub(r'^.*\(docs/.*\n', '', text, flags=re.M)
    if module == 'Identity':
        # A section that only links excluded docs has no content in the export.
        text = re.sub(r'^## 第一方应用内嵌账号中心\n\s*(?=^## |\Z)', '', text, flags=re.M)
    return text


def sanitize(path, data):
    if b'\0' in data:
        return path, data
    text = data.decode()
    for pattern, replacement in RULES:
        text = re.sub(pattern, replacement, text, flags=re.I)
    if path.name == 'Dockerfile':
        # Only these two services compile the migrations into their binaries.
        module = path.parent.as_posix()
        if module in ('file-platform', 'push-platform'):
            text = text.replace(f'COPY migrations/ /opt/{module}/migrations/\n', '')
        text = text.replace('docker.1ms.run/library/', '').replace('golang:1.26.5-alpine', 'golang:1.26-alpine')
    if path.name == 'README.md' and path.parent.as_posix() in MODULES:
        text = readme(path.parts[0], text)
    if path.as_posix() == 'event-platform/tools/internal/platform/manifest_test.go':
        text = text.replace('../../../examples/local-demo.json', 'testdata/events.json')
    if path.as_posix() == 'Identity/internal/app/testmain_test.go':
        text = re.sub(r'^const defaultIntegrationTestDatabaseURL = .*\n\n', '', text, flags=re.M)
        text = re.sub(r'\tbaseDatabaseURL, err := integrationTestDatabaseURL\(\).*?(?=\tdb, err :=)',
                      '\tbaseDatabaseURL := strings.TrimSpace(os.Getenv("IDENTITY_TEST_DATABASE_URL"))\n'
                      '\tif baseDatabaseURL == "" {\n\t\tos.Exit(m.Run())\n\t}\n\n', text, flags=re.S)
        text = re.sub(r'func integrationTestDatabaseURL\(\).*?(?=func databaseURLWithSearchPath)', '', text, flags=re.S)
    if path.as_posix() == 'Identity/internal/app/handlers_test.go':
        text = re.sub(r'\tdatabaseURL, err := integrationTestDatabaseURL\(\).*?(?=\treturn databaseURL)',
                      '\tdatabaseURL := os.Getenv("IDENTITY_TEST_DATABASE_URL")\n'
                      '\tif strings.TrimSpace(databaseURL) == "" {\n'
                      '\t\tt.Skip("set IDENTITY_TEST_DATABASE_URL to an isolated database with Redis")\n\t}\n', text, flags=re.S)
        text = re.sub(r'testEnv\("IDENTITY_TEST_REDIS_PASSWORD", "[^"]+"\)', 'os.Getenv("IDENTITY_TEST_REDIS_PASSWORD")', text)
    text = re.sub(r'[ \t]+$', '', text, flags=re.M).rstrip('\n') + '\n'
    return path, text.encode()


def check_identity_probe(app):
    # This is a source-shape guard, not a substitute for the issuer/private
    # route behavior tests. Reject snapshots from before the listener split.
    paths = [p for p in app.glob('*.go') if not p.name.endswith('_test.go')]
    code = '\n'.join(p.read_text() for p in paths)
    route = r'(?m)^\s*\w+\.HandleFunc\("GET /internal/admin-session",\s*a\.handleAdminSession\)'
    internal = re.search(r'(?ms)^func \(a \*App\) InternalRoutes\(\) http\.Handler \{\n(.*?)^}', code)
    probe_patterns = re.findall(r'"(?:[A-Z]+ )?/internal/admin-session"', code)
    if not internal or not re.search(route, internal[1]) or len(probe_patterns) != 1:
        raise SystemExit('Identity must mount GET/HEAD /internal/admin-session only on InternalRoutes')
    config, server = (app / f'{name}.go' for name in ('config', 'server'))
    if (not config.is_file() or not server.is_file()
            or not re.search(r'\bInternalAddr:\s*env\("IDENTITY_INTERNAL_ADDR",\s*""\)', config.read_text())
            or not re.search(r'if config\.InternalAddr != "" \{\s*servers = append\(servers, '
                             r'newServer\(config\.InternalAddr, identity\.InternalRoutes\(\)\)\)', server.read_text())):
        raise SystemExit('Identity missing the optional private IDENTITY_INTERNAL_ADDR listener')


def entries(root):
    # Git records one executable bit. Ignore checkout umask, mtime and the manifest.
    entries = {}
    for path in root.rglob('*'):
        relative = path.relative_to(root)
        name = unicodedata.normalize('NFC', relative.as_posix())
        if path.is_symlink() or not allowed(relative) or DENY.search(name) or '\\' in name:
            raise SystemExit(f'Unsafe entry in platform: {name}')
        if path.is_dir():
            if not any(relative.is_relative_to(module) or Path(module).is_relative_to(relative) for module in MODULES):
                raise SystemExit(f'Unexpected directory: {name}')
            continue
        if not path.is_file():
            raise SystemExit(f'Unsafe entry in platform: {name}')
        data = path.read_bytes()
        if DENY.search(data.decode(errors='replace')):
            raise SystemExit(f'Unsafe entry in platform: {name}')
        if name == 'SYNC_MANIFEST.json':
            continue
        if name in entries or not any(relative.is_relative_to(module) for module in MODULES):
            raise SystemExit(f'Unexpected file: {name}')
        mode = '100755' if path.stat().st_mode & 0o111 else '100644'
        entries[name] = [mode, hashlib.sha256(data).hexdigest()]
    return entries


def digest(entries):
    digest = hashlib.sha256()
    for name, (mode, content) in sorted(entries.items()):
        digest.update(f'{mode} {name}\0{content}\n'.encode())
    return digest.hexdigest()


def snapshot(root, upstream):
    actual = entries(root)
    return {'exporter': 2, 'file_count': len(actual), 'sha256': digest(actual),
            'source_sha256': digest(upstream),
            'adjustments': {name: upstream.get(name) for name in sorted(actual)
                            if actual[name] != upstream.get(name)}}


def check(root):
    if root.is_symlink() or not root.is_dir() or not (root / 'SYNC_MANIFEST.json').is_file():
        raise SystemExit('Missing platform snapshot')
    actual = entries(root)
    check_identity_probe(root / 'Identity/internal/app')
    record = json.loads((root / 'SYNC_MANIFEST.json').read_text())
    if not isinstance(record, dict) or not isinstance(record.get('adjustments'), dict):
        raise SystemExit('Invalid platform manifest')
    upstream = actual.copy()
    for name, original in record.get('adjustments', {}).items():
        if name not in actual:
            raise SystemExit(f'Unknown platform adjustment: {name}')
        if original is None:
            del upstream[name]
        elif (isinstance(original, list) and len(original) == 2 and original[0] in ('100644', '100755')
              and isinstance(original[1], str) and re.fullmatch('[0-9a-f]{64}', original[1]) and original != actual[name]):
            upstream[name] = original
        else:
            raise SystemExit(f'Invalid platform adjustment: {name}')
    if (record.get('modules') != list(MODULES) or not all((root / module / 'go.mod').is_file() for module in MODULES)
            or record.get('exporter') != 2 or record.get('file_count') != len(actual)
            or record.get('sha256') != digest(actual) or record.get('source_sha256') != digest(upstream)):
        raise SystemExit('Incomplete platform snapshot or inconsistent manifest (path, mode or SHA-256)')
    return record


def sync(source):
    if OUTPUT.is_symlink() or OUTPUT in source.parents or source == OUTPUT or source in OUTPUT.parents:
        raise SystemExit('Source and destination must be separate trees')
    rev = git(source, 'rev-parse', 'HEAD').decode().strip()
    with tempfile.TemporaryDirectory(dir=ROOT, prefix='.platform-') as temp:
        stage = Path(temp) / 'snapshot'
        for module in MODULES:
            for name, executable, blob in sources(source, rev, module):
                name, blob = sanitize(name, blob)
                path = stage / name
                path.parent.mkdir(exist_ok=True, parents=True)
                with path.open('xb') as stream:
                    stream.write(blob)
                path.chmod(0o755 if executable else 0o644)
        fixture = stage / 'event-platform/tools/internal/platform/testdata/events.json'
        fixture.parent.mkdir(parents=True, exist_ok=True)
        fixture.write_bytes((ASSETS / 'events-test.json').read_bytes())
        upstream = entries(stage)
        record = {'date': date.today().isoformat(), 'commit': rev[:12], 'modules': MODULES}
        if OUTPUT.exists():
            prior = check(OUTPUT)
            if prior['commit'] == record['commit']:
                record['date'] = prior['date']
            # Never discard a reviewed local change or mask an upstream edit.
            for name, original in prior['adjustments'].items():
                if upstream.get(name) != original:
                    raise SystemExit(f'Review overlapping platform changes: {name}')
                target = stage / name
                target.parent.mkdir(parents=True, exist_ok=True)
                shutil.copyfile(OUTPUT / name, target)
                target.chmod(0o755 if (OUTPUT / name).stat().st_mode & 0o111 else 0o644)
        record.update(snapshot(stage, upstream))
        (stage / 'SYNC_MANIFEST.json').write_text(json.dumps(record, indent=2) + '\n')
        check(stage)
        backup = Path(temp) / 'old'
        if OUTPUT.exists():
            OUTPUT.rename(backup)
        try:
            stage.rename(OUTPUT)
        except OSError:
            if backup.exists():
                backup.rename(OUTPUT)
            raise
        print(f"Exported {record['file_count']} files from {rev[:12]}")


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--source', default=os.getenv('NETWORK_BASE_DIR'))
    parser.add_argument('--check', action='store_true', help='scan the existing snapshot only')
    args = parser.parse_args()
    if not args.check:
        if not args.source:
            parser.error('supply --source or NETWORK_BASE_DIR')
        sync(Path(args.source).resolve())
    check(OUTPUT)
    print('Platform scan passed')
