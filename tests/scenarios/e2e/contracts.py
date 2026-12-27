"""Run named Core contracts on an exported commit and disposable loopback PG/Redis."""
import argparse
import hashlib
import json
import os
import re
import secrets
import subprocess as sp
import tarfile
import tempfile
import time
from pathlib import Path

ROOT = Path(__file__).resolve().parents[3]
CONTRACTS = {
    'S01': 'OwnerCanvasRevision CanvasInline CanvasAdmission ActionBridgeReplay',
    'S02': 'PaiReceiptOwnerExchange TargetedCollaborationRouteAndReceipt TaskHandoff CollaborationOutboxToNotificationStream',
    'S03': 'PaiReceiptOwnerExchange TargetedTaskFollowupKeepsExactTask TaskCollaborationContextIsolation CollaborationExpectReplyTerminal',
    'S04': 'TaskAndLiveApprovals TopicLifecycle P1Choice',
    'S05': 'PaperboatFailureNotice OutputImportance OutputScheduleBlock 671FailureReceipt 671BackgroundFailureReceipt notification/NoticeGroupingAndTwoMinuteFallback',
    'S06': 'ForegroundStopInterruptFenceAndPreserveWork PublicReplyTiming',
    'S07': 'InterruptedOwnerContext InterruptedProgressBoundary InterruptIntentReplay',
    'S08': 'ParallelDeviceReply ConversationOrder DeviceHandoffIndependentCompletion',
    'S09': 'MessageWindow Topics TopicsIsolation',
    'S10': 'MemoryCardCommit MemoryUpdateHistory host/HostMemorySessionDeltas host/HostConcurrentMemoryAndWithdrawal host/HostMemoryNet host/MemoryDraft host/MemoryViewFences',
    'S11': 'DurableTaskLifecycle TaskEventCursor TaskReopenSSE TaskHandoffs',
    'S12': 'ActiveTaskProtectsSourceFromDeletion TopicLifecycle TopicLifecycleLegacyRoutes TopicsConcurrentClaim',
    'S13': 'NodeAgentWorkerDefaults WorkerDecisionConversationLifecycle NativeDispatchContract HostModelSelection HostValidationRoutes HostManagedModelSelection HostManagedLoop ReauditResumeModelAndSkillOrder',
    'S14': 'DeviceWorkOwner DeviceWorkPause DeviceWorkFiles DeviceWorkServerHost',
    'S15': 'PlannedTaskToolsAndAttachment',
    'revision': 'OwnerCanvasRevision CanvasAdmission ArtifactPreview ContextRead ContextSearch',
    'cleanup': 'PaiBootstrapAndCleanup CanonicalResourceRoutes BotAvatarWritesAndSequentialAllocation WorkspaceMemoryBoundary',
}


def output(*args, env=None):
    return sp.check_output(args, cwd=ROOT, env=env, stderr=sp.DEVNULL, text=True, timeout=90).strip()


def export(src, sha, files, result):
    src.mkdir()
    env = os.environ | {'GIT_NO_LAZY_FETCH': '1'}
    if 'merge_with' in result:
        # Keep the synthetic tree objects outside the shared repository, even on conflicts.
        objects = src.parent / 'objects'
        objects.mkdir()
        env.update(GIT_OBJECT_DIRECTORY=str(objects),
                   GIT_ALTERNATE_OBJECT_DIRECTORIES=output('git', 'rev-parse', '--path-format=absolute',
                                                         '--git-path', 'objects'))
        try:
            sha = output('git', 'merge-tree', '--write-tree', '--no-messages', sha, result['merge_with'], env=env)
        except sp.CalledProcessError:
            print('BLOCKED 两个提交无法直接合并，未执行候选代码')
            raise
        if not re.fullmatch('[a-f0-9]{40}', sha):
            raise OSError
        result['tree'] = sha
    with sp.Popen(['git', 'archive', sha, *files.split()], cwd=ROOT, env=env,
                  stdout=sp.PIPE, stderr=sp.DEVNULL) as proc:
        with tarfile.open(fileobj=proc.stdout, mode='r|') as archive:
            archive.extractall(src, filter='data')
        if proc.wait():
            raise OSError


def run_server(tmp, sha, selected, containers, result):
    if os.getenv('DOCKER_HOST') or not output(
            'docker', 'context', 'inspect', '--format', '{{.Endpoints.docker.Host}}').startswith('unix://'):
        raise OSError
    src = tmp / 'src'
    export(src, sha, 'go.mod go.sum server node-runner packages third_party runtime tests/fixtures skills deploy/events', result)
    for scenes, name in [({'S01', 'revision'}, 'owner_canvas'), ({'S02', 'S03'}, 'pai_receipt')]:
        if scenes.intersection(selected):
            test = Path('server') / (name + '_test.go')
            if not (src / test).exists():
                (src / test).write_bytes((ROOT / test).read_bytes())
            result[name + '_probe'] = hashlib.sha256((src / test).read_bytes()).hexdigest()
    if 'S05' in selected:
        probe = Path(__file__).with_name('testdata') / 'paperboat_test.go'
        with (src / 'server' / probe.name).open('xb') as target:
            target.write(probe.read_bytes())
        result['notice_probe'] = hashlib.sha256(probe.read_bytes()).hexdigest()
    if 'cleanup' in selected:
        # Use the identical assertion on revisions predating the feature. Only
        # the disposable test file changes, never the candidate implementation.
        test = Path('server/bot_setup_test.go')
        probe = (ROOT / test).read_bytes()
        if b'"TemporaryHistory"' not in (src / test).read_bytes():
            (src / test).write_bytes(probe)
        result['cleanup_probe'] = hashlib.sha256((src / test).read_bytes()).hexdigest()

    def start(port, options, **env):
        handle = output('docker', 'run', '--rm', '-d', '--pull=never', '--name', 'paperboat-' + secrets.token_hex(8),
                        '-p', f'127.0.0.1::{port}', *options, env=os.environ | env)
        if not re.fullmatch('[a-f0-9]{64}', handle):
            raise OSError
        containers.append(handle)
        addr = output('docker', 'port', handle, str(port) + '/tcp')
        if not re.fullmatch(r'127\.0\.0\.1:[0-9]+', addr):
            raise OSError
        return handle, addr

    pg_key, cache_key = secrets.token_hex(24), secrets.token_hex(24)
    pg, db = start(5432, ['--tmpfs', '/var/lib/postgresql/data', '-e', 'POSTGRES_PASSWORD', 'postgres:16-alpine'],
                   POSTGRES_PASSWORD=pg_key)
    acl = ('printf "user default on #%s ~* &* +@all\\n" "$TEST_HASH" >/dev/shm/acl && unset TEST_HASH && '
           'exec redis-server --save "" --appendonly no --aclfile /dev/shm/acl')
    rd, cache = start(6379, ['-e', 'TEST_HASH', 'redis:7.4-alpine', 'sh', '-ec', acl],
                      TEST_HASH=hashlib.sha256(cache_key.encode()).hexdigest())
    for _ in range(45):
        if sp.run(['docker', 'exec', pg, 'pg_isready', '-U', 'postgres', '-h', '127.0.0.1'],
                  capture_output=True, timeout=5).returncode == 0:
            break
        time.sleep(1)
    else:
        raise OSError
    if 'NOAUTH' not in output('docker', 'exec', rd, 'redis-cli', 'ping') or output(
            'docker', 'exec', '-e', 'REDISCLI_AUTH', rd, 'redis-cli', 'ping',
            env=os.environ | {'REDISCLI_AUTH': cache_key}) != 'PONG':
        raise OSError

    env = dict(HOME=str(tmp), PATH=os.environ['PATH'], TMPDIR=str(tmp), GOTOOLCHAIN='local', GOPROXY='off',
               GOWORK='off', SKIFF_TEST_REDIS_ADDR=cache, SKIFF_TEST_REDIS_PASSWORD=cache_key,
               SKIFF_TEST_DATABASE_URL=f'postgres://postgres:{pg_key}@{db}/postgres?sslmode=disable')
    # Some existing device fixtures spawn a child Go process with only PATH and HOME.
    output('go', 'env', '-w', 'GOMODCACHE=' + output('go', 'env', 'GOMODCACHE'),
           'GOCACHE=' + output('go', 'env', 'GOCACHE'), env=env)
    for group, package in [('', 'server'), ('notification/', 'server/notification'), ('host/', 'packages/host')]:
        names = {name for case in selected for name in CONTRACTS[case].split()
                 if name.startswith(group) and name.count('/') == group.count('/')}
        if not names:
            continue
        tests = {'Test' + name.removeprefix(group) for name in names}
        pattern = '^(' + '|'.join(sorted(tests)) + ')$'
        proc = sp.run(['go', 'test', '-json', '-count=1', '-timeout=4m', './' + package, '-run', pattern],
                      env=env, cwd=src, capture_output=True, timeout=330)
        if 'cleanup' in selected and not group:
            tests.add('TestPaiBootstrapAndCleanup/TemporaryHistory')
        outcomes = {k: 'NOT_RUN' for k in sorted(tests)}
        locations = {}
        for line in proc.stdout.splitlines():
            if line.startswith(b'{'):
                event = json.loads(line)
                if event.get('Test') in tests and event['Action'] in ('pass', 'fail', 'skip'):
                    outcomes[event['Test']] = 'BLOCKED' if event['Action'] == 'skip' else event['Action'].upper()
                # Never persist native logs, database URLs, command arguments or tool output.
                match = re.match(r'\s*([a-z0-9_]+_test\.go):(\d+):', event.get('Output', ''))
                if match and (src / package / match[1]).is_file():
                    test = event.get('Test', '').split('/')[0]
                    locations.setdefault(test, set()).add(match[1] + ':' + match[2])
        result['packages'][package] = dict(exit=proc.returncode, tests=outcomes,
                                           locations={k: sorted(v) for k, v in locations.items() if outcomes.get(k) == 'FAIL'})
        print(package, len(outcomes), {k: v for k, v in outcomes.items() if v != 'PASS'}, flush=True)
    groups = list(result['packages'].values())
    states = {s for group in groups for s in group['tests'].values()}
    return ('FAIL' if 'FAIL' in states or not states - {'NOT_RUN'} or any(g['exit'] for g in groups)
            else 'BLOCKED' if 'BLOCKED' in states else 'NOT_RUN' if 'NOT_RUN' in states else 'PASS')


def main(args):
    parser = argparse.ArgumentParser(allow_abbrev=False, description=__doc__)
    selection = parser.add_mutually_exclusive_group(required=True)
    selection.add_argument('--scene', '--case', dest='case', action='append', choices=CONTRACTS)
    selection.add_argument('--all', action='store_true')
    parser.add_argument('--ref', default='HEAD', help='当前提交或 8 至 40 位本地提交号')
    parser.add_argument('--merge-with', help='在临时对象库试合一个本地候选提交，不切换分支')
    parser.add_argument('--web', action='store_true', help='仅 S08，离线构建 Web 并比较有无后台作业的等待画面')
    opts = parser.parse_args(args)
    selected = opts.case or list(CONTRACTS)
    if opts.web and selected != ['S08']:
        parser.error('--web 仅支持 --scene S08')
    if (not re.fullmatch('HEAD|[a-fA-F0-9]{8,40}', opts.ref) or len(selected) != len(set(selected))
            or opts.merge_with is not None and not re.fullmatch('[a-fA-F0-9]{8,40}', opts.merge_with)):
        parser.error('需本地提交号，场景不可重复')
    folder = Path(os.getenv('RUN_DIR', ''))
    if (folder.resolve() != folder or ROOT / 'tests/.runs' not in folder.parents
            or not any((p / '.engineering-test-active').is_file() for p in (folder, folder.parent))):
        print('BLOCKED 请通过 tests/run.py 分配活动记录')
        return 4
    result = dict(selected=selected, packages={}, status='BLOCKED')
    handles = []
    try:
        if os.getenv('PAICO_E2E_ISOLATED') != '1' or os.getenv('PAICO_E2E_AUTH_FILE'):
            raise OSError
        result['revision'] = output('git', 'rev-parse', '--verify', opts.ref + '^{commit}')
        if opts.merge_with:
            result['merge_with'] = output('git', 'rev-parse', '--verify', opts.merge_with + '^{commit}')
        with tempfile.TemporaryDirectory(dir='/tmp', prefix='paperboat-local-') as path:
            tmp = Path(path).resolve()
            if opts.web:
                from waiting import replay
                export(tmp / 'src', result['revision'], 'apps/web packages', result)
                status = replay(tmp, output('npm', 'config', 'get', 'cache'), result)
            else:
                status = run_server(tmp, result['revision'], selected, handles, result)
        result['status'] = status
    except (Exception, KeyboardInterrupt) as error:
        print('BLOCKED 本地依赖、镜像、提交或执行条件不足', type(error).__name__)
    finally:
        result['cleanup'] = 'PASS'
        for handle in reversed(handles):
            try:
                output('docker', 'rm', '-fv', handle)
                if output('docker', 'ps', '-aq', '--filter', 'id=' + handle):
                    raise OSError
            except Exception:
                result['cleanup'] = result['status'] = 'FAIL'
        (folder / 'isolated.json').write_text(json.dumps(result, indent=2) + '\n')
    print(result['status'], '环境回收', result['cleanup'])
    return {'PASS': 0, 'FAIL': 1}.get(result['status'], 4)
