"""One case or an explicit, serial set. No network or credential access on previews."""
import argparse
import hashlib
import json
import os
import signal
import subprocess
import sys
import tempfile
import time
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from shared.api_common import Blocked, Check, Partial, ROOT
from sandbox import Sandbox, Unsafe, authorize, choose_host, compare, guard, snapshot
from catalog import CASES, DAILY, NEED_HISTORY


def describe(error):
    if isinstance(error, Unsafe):
        return 'FAIL', str(error)
    if isinstance(error, Blocked):
        return 'BLOCKED', str(error)
    if isinstance(error, Partial):
        return 'PARTIAL', str(error)
    if isinstance(error, Check):
        return 'FAIL', str(error)
    if isinstance(error, KeyboardInterrupt):
        return 'BLOCKED', '收到停止信号'
    if isinstance(error, PermissionError):
        return 'FAIL', '身份或文件访问异常'
    if isinstance(error, ConnectionError):
        return 'BLOCKED', '事件流或连接不完整，不能判断静默'
    if isinstance(error, OSError):
        return 'BLOCKED', '外部配置或网络不可用'
    # Only local line numbers. HTTP errors, user data and provider messages stay in memory.
    tb = error.__traceback__
    while tb.tb_next:
        tb = tb.tb_next
    return 'FAIL', f'测试契约异常 {type(error).__name__} L{tb.tb_lineno}'


def execute(api, owner, baseline, host, history, case, result, ledger, temporary=False, with_source=False):
    started = time.monotonic()
    result['status'] = 'BLOCKED'
    if case in NEED_HISTORY and not history:
        result['reason'] = '需要允许保留任务历史的专用身份'
        return False
    if case in ('S05', 'S08') and not host.get('is_cloud_pc'):
        result['reason'] = '只在隔离云电脑上派发合成作业'
        return False
    abort = False
    with tempfile.TemporaryDirectory(prefix='paperboat-', dir='/tmp') as work:
        fixtures = Path(__file__).resolve().parents[1] / 'fixtures'
        for name in ('card.json', 'card.html'):
            (Path(work) / name).write_bytes((fixtures / name).read_bytes())
        card = json.loads((Path(work) / 'card.json').read_text())
        if with_source:
            card['source'] = (Path(work) / 'card.html').read_text()
        f = Sandbox(api, owner, baseline, host, case, history, card, result, temporary)
        try:
            CASES[case](f)
            guard(bool(result['evidence']) and (case not in DAILY or result.get('checks')), '未命中断言')
            result['status'] = 'PASS'
        except (Exception, KeyboardInterrupt) as error:
            result['status'], result['reason'] = describe(error)
            for stage, state in result.get('stages', {}).items():
                if state == 'STARTED':
                    result['stages'][stage] = result['status']
            abort = isinstance(error, (Unsafe, PermissionError, KeyboardInterrupt))
        finally:
            try:
                f.cleanup()
                ledger.update(f.retained)
                result['cleanup'] = 'PASS'
            except (Exception, KeyboardInterrupt) as error:
                result['cleanup'] = result['status'] = 'FAIL'
                result['cleanup_error'] = describe(error)[1]
                abort = True
            result['seconds'] = round(time.monotonic() - started, 1)
    guard(not Path(work).exists(), '合成目录清场失败')
    return abort


def release_local(revision):
    # Never pass dev credentials, proxy settings or the provider environment to the fixture.
    if os.getenv('DOCKER_HOST'):
        return 'BLOCKED'
    env = {k: os.environ[k] for k in ('HOME', 'PATH', 'TMPDIR', 'RUN_DIR', 'PAICO_PUBLIC_SOURCE') if k in os.environ}
    env['PAICO_E2E_ISOLATED'] = '1'
    code = subprocess.run([sys.executable, '-B', str(Path(__file__).resolve()),
                           '--local', '--all', '--ref', revision], env=env).returncode
    return {0: 'PASS', 1: 'FAIL', 4: 'BLOCKED'}.get(code, 'FAIL')


def live(selected, history, temporary, with_source, release=False):
    directory = Path(os.getenv('RUN_DIR', ''))
    runs = ROOT / 'tests/.runs'
    if (directory.resolve() != directory or runs not in directory.parents or
            not any((p / '.engineering-test-active').is_file() for p in (directory, directory.parent))):
        print('BLOCKED 请通过 tests/run.py 分配活动记录')
        return 4
    report = directory / 'scenarios.json'
    results = {case: dict(status='NOT_RUN', evidence={}) for case in selected}
    suite = Path(__file__).resolve().parents[1]
    sources = sorted((suite / 'e2e').rglob('*.py')) + sorted((suite / 'e2e/daily').glob('*.json')) + [suite / name for name in (
        'e2e/render.cjs', 'fixtures/card.json', 'fixtures/card.html')]
    data = dict(version=1, history=history and not temporary, temporary=temporary, with_source=with_source, k=1,
                sampling='service-default', started=time.strftime('%Y-%m-%dT%H:%M:%SZ', time.gmtime()),
                revision=subprocess.check_output(['git', 'rev-parse', 'HEAD'], text=True).strip(),
                suite=hashlib.sha256(b''.join(str(p.relative_to(suite)).encode() + b'\0' +
                                              hashlib.sha256(p.read_bytes()).digest() for p in sources)).hexdigest(),
                results=results)
    if release:
        data['isolated'] = 'NOT_RUN'

    def save():
        report.write_text(json.dumps(data, ensure_ascii=False, indent=2) + '\n')

    save()
    baseline, ledger = None, {}
    try:
        api, owner = authorize(history, temporary)
        if temporary and not all(type(b.get('temporary')) is bool for b in api.get('/bots')):
            raise Blocked('当前版本未公开临时保留策略，未创建任何对象')
        host = choose_host(api.get('/nodes'))
        baseline = snapshot(api, owner)
        data['counts'] = {k: len(v) for k, v in baseline.items()}
        print('前检通过', data['counts'], flush=True)
        for case in selected:
            print(case, '执行中', flush=True)
            stop = execute(api, owner, baseline, host, history, case, results[case], ledger, temporary, with_source)
            save()
            print(case, results[case], flush=True)
            if stop:
                data['stopped'] = True
                break
            if case != selected[-1]:
                current = compare(baseline, snapshot(api, owner), ledger)
                guard(all(v['unchanged'] for v in current.values()), '中途对账变化，停止后续写入')
    except (Exception, KeyboardInterrupt) as error:
        status, reason = describe(error)
        data['failure'] = dict(status=status, reason=reason)
        print(status, reason)
        if not baseline:
            for row in results.values():
                row.update(status=status, reason=reason)
    finally:
        if baseline:
            try:
                data['comparison'] = compare(baseline, snapshot(api, owner), ledger)
                guard(all(x['unchanged'] for x in data['comparison'].values()), '清场后资产差异')
                data['cleanup'] = 'PASS'
            except (Exception, KeyboardInterrupt) as error:
                data['cleanup'] = 'FAIL'
                data['cleanup_error'] = describe(error)[1]
            print('清场核对', data['cleanup'], data.get('comparison', {}), flush=True)
        save()
    if release and data.get('cleanup') == 'PASS' and not data.get('stopped') and not data.get('failure'):
        data['isolated'] = release_local(data['revision'])
        save()
    states = {r['status'] for r in results.values()} | {
        data.get('cleanup'), data.get('failure', {}).get('status'), data.get('isolated')}
    return next((code for name, code in [('FAIL', 1), ('BLOCKED', 4), ('NOT_RUN', 4), ('PARTIAL', 3)]
                 if name in states), 0)


def main(args):
    if args[:1] == ['--local']:
        import contracts
        return contracts.main(args[1:])
    parser = argparse.ArgumentParser(description=__doc__, allow_abbrev=False,
                                     epilog='隔离 Core 验证用 --local --help')
    action = parser.add_mutually_exclusive_group(required=True)
    for option in ('list', 'check', 'dry-run', 'live'):
        action.add_argument('--' + option, action='store_true')
    selection = parser.add_mutually_exclusive_group()
    selection.add_argument('--scene', '--case', dest='case', choices=CASES, action='append')
    selection.add_argument('--all', action='store_true')
    selection.add_argument('--release', action='store_true', help='全部 dev 剧本及一次性隔离栈，分开取证')
    policy = parser.add_mutually_exclusive_group()
    policy.add_argument('--allow-history', action='store_true')
    policy.add_argument('--temporary', action='store_true')
    parser.add_argument('--with-source', action='store_true', help='仅 S01，附合成 HTML 排查原稿不可见问题')
    opts = parser.parse_args(args)
    if opts.with_source and opts.case != ['S01']:
        parser.error('附稿诊断只可单跑 S01')
    if (opts.list or opts.check) == bool(opts.case or opts.all or opts.release):
        parser.error('实跑或预览须选择 --scene、--all 或 --release，列举和前检不选场景')
    if opts.live and opts.release and not (opts.temporary or opts.allow_history):
        parser.error('完整回归需明确选择 --temporary 或已获授权的 --allow-history')
    chosen = list(CASES) if opts.all or opts.list or opts.release else opts.case or []
    if len(chosen) != len(set(chosen)):
        parser.error('场景编号不能重复')
    if opts.list or opts.dry_run:
        for case in chosen:
            print(case, CASES[case].__doc__.strip().splitlines()[0], '需任务授权' if case in NEED_HISTORY else '可保护执行')
        if opts.release:
            from contracts import CONTRACTS
            for case, tests in CONTRACTS.items():
                print(case, '隔离栈', tests)
        return 0
    return live(chosen, opts.allow_history or opts.temporary, opts.temporary, opts.with_source, opts.release)


if __name__ == '__main__':
    def stop(*_):
        raise KeyboardInterrupt
    signal.signal(signal.SIGTERM, stop)
    sys.exit(main(sys.argv[1:]))
