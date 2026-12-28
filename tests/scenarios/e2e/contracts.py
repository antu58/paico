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
    'S10': 'MemoryCardCommit MemoryUpdateHistory host/MemoryOnDemand host/MemoryQueryTerms host/HostConcurrentMemoryAndWithdrawal host/HostMemoryNet host/MemoryDraft host/MemoryViewFences',
    'S11': 'DurableTaskLifecycle TaskEventCursor TaskReopenSSE TaskHandoffs',
    'S12': 'ActiveTaskProtectsSourceFromDeletion TopicLifecycle TopicLifecycleLegacyRoutes TopicsConcurrentClaim',
    'S13': 'NodeAgentWorkerDefaults WorkerDecisionConversationLifecycle NativeDispatchContract HostModelSelection HostValidationRoutes HostManagedModelSelection HostManagedLoop ReauditResumeModelAndSkillOrder',
    'S14': 'DeviceWorkOwner DeviceWorkPause DeviceWorkFiles DeviceWorkServerHost',
    'S15': 'PlannedTaskToolsAndAttachment',
    'S16': 'PaperboatManagedRoute PaperboatDirectChoice',
    'S17': 'PaperboatMilestone BotCollaborationBackgroundPoolAndScopedWake',
    'S18': 'PaperboatInspectSteer InspectWorkerProgressRPC node/WorkerSteer node/LiveProgressEngineEvents',
    'S19': 'PaperboatStop CollaborationStopAbortsTargetAndWorker StopSessionAllScopedAndIdempotent node/WorkerProcessTreeCancellation node/DurableWorkerCancelBeforeStartAndRunning node/WorkerQueueFIFOReplayAndOfflineCancel',
    'S20': 'PaperboatChange PaperboatLateChange node/WorkerSteerDuringCompletion node/DurableWorkerCommandAckAndQueuedReplay node/DurableWorkerReconcileDropsQueuedCommand',
    'S21': 'PaperboatInvalidated 671BackgroundFailureReceipt node/671ExecutionFailure',
    'S22': 'PaperboatBlocked PaperboatDeadline PaperboatSupersededStop PaperboatLatestApproval P1Wait',
    'S23': 'PaperboatDecision PaperboatKeep P1Choice DeviceHandoffPendingDecision BotCollaborationForegroundAndReceiptWhileWaiting',
    'S24': 'host/PaperboatOnce',
    'S25': 'TopicTrajectory Topics TopicsIsolation',
    'S26': 'PaperboatTopic TaskCollaborationContextIsolation CollaborationStopAbortsTargetAndWorker StopSessionAllScopedAndIdempotent',
    'revision': 'OwnerCanvasRevision CanvasAdmission ArtifactPreview ContextRead ContextSearch',
    'cleanup': 'PaiBootstrapAndCleanup CanonicalResourceRoutes BotAvatarWritesAndSequentialAllocation WorkspaceMemoryBoundary',
}
DEVICE_SCENES = {'S17', 'S18', 'S19', 'S20', 'S21', 'S22', 'S23'}
PACKAGES = {'': 'server', 'notification/': 'server/notification', 'host/': 'packages/host', 'node/': 'node-runner'}
STOP = 'gone_us last_write_us active_command_us active_ack_us queued_command_us queued_ack_us old_writes_after_stop old_queued_starts'
METRICS = {
    'PaperboatMilestone': 'developer_received_us milestone_to_progress_us concurrent_pais',
    'PaperboatInspectSteer': 'inspect_us active_command_us active_ack_us gone_us last_write_us new_progress_us',
    'PaperboatStop': STOP + ' owner_response_us canceled_result_us',
    'PaperboatChange': STOP + ' active_new_progress_us queued_new_progress_us',
    'PaperboatLateChange': STOP + ' premature_receipts premature_wakes',
    'PaperboatInvalidated': STOP + ' upstream_failure_us upstream_sent_us downstream_notified_us',
    'PaperboatBlocked': STOP + ' prerequisite_pending_us upstream_sent_us downstream_notified_us',
    'PaperboatDeadline': STOP + ' downstream_notified_us',
    'PaperboatLatestApproval': 'expired_received_us approval_to_progress_us',
    'PaperboatDecision': 'pending_us independent_done_us owner_decided_us decision_received_us archive_observed_us',
    'PaperboatKeep': 'pending_us independent_done_us owner_decided_us decision_received_us',
}


def checks(scene):
    for item in CONTRACTS[scene].split():
        group, slash, name = item.rpartition('/')
        yield PACKAGES[group + slash], 'Test' + name
    if scene == 'cleanup':
        yield 'server', 'TestPaiBootstrapAndCleanup/TemporaryHistory'


def summarize(result):
    packages = result['packages']
    rows = result['results'] = {}
    for scene in result['selected']:
        statuses = {packages.get(pkg, {}).get('tests', {}).get(test, 'NOT_RUN') for pkg, test in checks(scene)}
        rows[scene] = next((s for s in ('FAIL', 'BLOCKED', 'NOT_RUN') if s in statuses), 'PASS')
    states = set(rows.values())
    if not states - {'NOT_RUN'} or any(g['exit'] for g in packages.values()):
        return 'FAIL'
    return next((s for s in ('FAIL', 'BLOCKED', 'NOT_RUN') if s in states), 'PASS')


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
    for scene, package, key in [('S05', 'server', 'notice'), ('S16', 'server', 'managed'), ('S24', 'packages/host', 'memory'),
                                ('S26', 'server', 'topic')]:
        name = 'paperboat_test.go' if scene == 'S05' else f'paperboat_{key}_test.go'
        if scene not in selected:
            continue
        probe = Path(__file__).with_name('testdata') / name
        with (src / package / probe.name).open('xb') as target:
            target.write(probe.read_bytes())
        result[key + '_probe'] = hashlib.sha256(probe.read_bytes()).hexdigest()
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
    if DEVICE_SCENES.intersection(selected):
        probes = result['device_probes'] = {}
        for package, name in [('server', 'device'), ('server', 'coordination'), ('node-runner', 'peer')]:
            probe = Path(__file__).with_name('testdata') / ('paperboat_' + name + '_test.go')
            with (src / package / probe.name).open('xb') as target:
                target.write(probe.read_bytes())
            probes[name] = hashlib.sha256(probe.read_bytes()).hexdigest()
        result['node_version'] = output('node', '--version', env=env)
        if not result['node_version'].startswith('v24.'):
            raise OSError
        env['PAPERBOAT_PEER'] = str(tmp / 'paperboat-peer')
        sp.run(['go', 'test', '-c', '-o', env['PAPERBOAT_PEER'], './node-runner'],
               env=env, cwd=src, capture_output=True, check=True, timeout=150)
    for package in PACKAGES.values():
        tests = {name for case in selected for pkg, name in checks(case) if pkg == package}
        if not tests:
            continue
        pattern = '^(' + '|'.join(sorted(t for t in tests if '/' not in t)) + ')$'
        proc = sp.run(['go', 'test', '-json', '-count=1', '-timeout=4m', './' + package, '-run', pattern],
                      env=env, cwd=src, capture_output=True, timeout=330)
        outcomes = {k: 'NOT_RUN' for k in sorted(tests)}
        locations = {}
        skipped = set()
        for line in proc.stdout.splitlines():
            if line.startswith(b'{'):
                event = json.loads(line)
                if event['Action'] == 'skip':
                    skipped.add(event.get('Test', '').split('/')[0])
                if event.get('Test') in tests and event['Action'] in ('pass', 'fail', 'skip'):
                    outcomes[event['Test']] = 'BLOCKED' if event['Action'] == 'skip' else event['Action'].upper()
                if event.get('Test', '').startswith('TestPaperboat') and event.get('Test') in tests:
                    metric = re.fullmatch(r'\s*paperboat_(?:device|managed)_test\.go:\d+: PAPERBOAT ([a-z_]{1,48})=(-?\d{1,12})\s*',
                                          event.get('Output', ''))
                    if metric:
                        result.setdefault('observed', {}).setdefault(event['Test'], {})[metric[1]] = int(metric[2])
                        continue
                # Never persist native logs, database URLs, command arguments or tool output.
                match = re.match(r'\s*([a-z0-9_]+_test\.go):(\d+):', event.get('Output', ''))
                if match and (src / package / match[1]).is_file():
                    test = event.get('Test', '').split('/')[0]
                    locations.setdefault(test, set()).add(match[1] + ':' + match[2])
        for test, outcome in outcomes.items():
            if outcome != 'PASS':
                continue
            if test in skipped:
                outcomes[test] = 'BLOCKED'
            evidence = result.get('observed', {}).get(test, {})
            if test in ('TestPaperboatManagedRoute', 'TestPaperboatDirectChoice') and not {
                    'choice_ready_us', 'pending_intents', 'choice_done_us', 'completion_messages', 'completion_intents'
            } <= evidence.keys():
                outcomes[test] = 'BLOCKED'
            keys = METRICS.get(test.removeprefix('Test'))
            if keys:
                if not set(keys.split()) <= evidence.keys() or not evidence.get('clean_process_pairs'):
                    outcomes[test] = 'BLOCKED'
        result['packages'][package] = dict(exit=proc.returncode, tests=outcomes,
                                           locations={k: sorted(v) for k, v in locations.items() if outcomes.get(k) == 'FAIL'})
        print(package, len(outcomes), {k: v for k, v in outcomes.items() if v != 'PASS'}, flush=True)
    return summarize(result)


def main(args):
    parser = argparse.ArgumentParser(allow_abbrev=False, description=__doc__)
    selection = parser.add_mutually_exclusive_group(required=True)
    selection.add_argument('--scene', '--case', dest='case', action='append', choices=[*CONTRACTS, 'managed'])
    selection.add_argument('--all', action='store_true')
    parser.add_argument('--ref', default='HEAD', help='当前提交或 8 至 40 位本地提交号')
    parser.add_argument('--merge-with', help='在临时对象库试合一个本地候选提交，不切换分支')
    parser.add_argument('--web', action='store_true', help='单独回放 S08 等待画面或 S16 已知样板与选择卡')
    opts = parser.parse_args(args)
    selected = ['S16' if case == 'managed' else case for case in opts.case or CONTRACTS]
    if opts.web and selected not in (['S08'], ['S16']):
        parser.error('--web 仅支持单个 S08 或 S16')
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
                status = replay(tmp, output('npm', 'config', 'get', 'cache'), result, selected[0])
            else:
                status = run_server(tmp, result['revision'], selected, handles, result)
        result['status'] = status
    except (Exception, KeyboardInterrupt) as error:
        print('BLOCKED 本地依赖、镜像、提交或执行条件不足', type(error).__name__)
    finally:
        result['cleanup'] = 'PASS'
        if result.get('device_probes'):
            tested = result['packages'].get('server', {}).get('tests', {})
            measured = [name for name in tested if name.removeprefix('Test') in METRICS and tested[name] in ('PASS', 'FAIL')]
            if measured:
                clean = all(result.get('observed', {}).get(name, {}).get('clean_process_pairs') for name in measured)
                result['process_cleanup'] = 'PASS' if clean else 'BLOCKED'
                if not clean:
                    result['cleanup'] = result['status'] = 'FAIL'
            else:
                result['process_cleanup'] = 'NOT_RUN'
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
