"""PaiCo API end-to-end regression runner."""
import argparse
import inspect
import os
import re
import sys
import time
from contextlib import nullcontext

from api.common import Blocked, Check, Client, Fixture, Partial, ROOT, require, validate_options
from api.chat import cases as chat
from api.platform_checks import cases as platform
from api.ingress import cases as ingress
from api.mcp import cases as mcp
from api.skills import cases as skills
from api.memory import cases as memory
from api.secrets import cases as secrets
from api.tasks import cases as tasks

SUITES = {'memory': (memory, 'M', 10), 'tasks': (tasks, 'T', 12),
          'ingress': (ingress, 'I', 6), 'secrets': (secrets, 'S', 4),
          'chat': (chat, 'Q', 4), 'skills': (skills, 'SK', 1), 'mcp': (mcp, 'MCP', 1),
          'platform': (platform, 'P', 10)}


MEASURED = {'M-4', 'T-3', 'MCP-1', 'Q-1', 'Q-3', 'I-6'}


class Parser(argparse.ArgumentParser):
    def error(self, message):
        # argparse normally echoes unknown flags and their values.
        super().error('参数或用例编号无效，参见 --help')


def select(args):
    parser = Parser(allow_abbrev=False)
    parser.add_argument('--suite', choices=['all', *SUITES])
    parser.add_argument('--case', metavar='ID')
    parser.add_argument('--dev-read', action='store_true')
    modes = parser.add_mutually_exclusive_group()
    modes.add_argument('--list', action='store_true')
    modes.add_argument('--dry-run', action='store_true')
    for flag in ('--suite', '--case'):
        if sum(arg.split('=', 1)[0] == flag for arg in args) > 1:
            parser.error(flag)
    opts = parser.parse_args(args)
    if not (opts.suite or opts.case or opts.list or opts.dry_run):
        parser.error('suite')
    opts.suite = opts.suite or 'all'
    selected = []
    for name, (module, prefix, minimum) in SUITES.items():
        require(len(module.CASES) >= minimum, '条款缺失')
        for n, (code, fn) in enumerate(module.CASES, 1):
            require(code == f'{prefix}-{n}' and inspect.isfunction(fn) and fn.__doc__
                    and len(inspect.signature(fn).parameters) == 1, '条款编号、说明或签名不符')
            if opts.suite in ('all', name) and opts.case in (None, code):
                selected.append((name, code, fn))
    if not selected or (opts.dev_read and opts.case not in platform.READ_ONLY):
        parser.error('case')
    return opts, selected


def contracts():
    # Compare the test surface with this checkout, without loading credentials.
    validate_options()
    source = (ROOT / 'server/main.go').read_text(encoding='utf-8')
    routes = set(re.findall(r'add\("(\w+)", (?:base\+"|"/api/v1)(/[^"]+)"', source))
    for method, paths in {
        'GET': ['/nodes/{nodeId}', '/mcp-servers', '/bots/{id}/skills', '/workspace/delta', '/workspace', '/bots/{id}/connectors', '/bots/{id}/memory', '/sessions/{id}/messages', '/tasks',
                '/workers', '/workers/{id}', '/nodes', '/collaborations', '/schedules',
                '/me/memory-upkeep', '/secrets', '/bots/{id}/sessions'],
        'POST': ['/nodes/{nodeId}/update', '/mcp-servers', '/bots/{id}/skills', '/bots/{id}/sessions', '/bots/{id}/chat', '/sessions/{id}/stop',
                 '/bots/first', '/bots/{id}/connectors', '/webhooks/inbound/{publicId}',
                 '/sessions/{id}/approvals/{approval}',
                 '/bots/{id}/workers', '/workers/{id}/cancel', '/collaborations/{id}/cancel',
                 '/schedules/{id}/run', '/notifications/visibility', '/secrets', '/secrets/{id}/reveal'],
        'PATCH': ['/account/upload-target', '/mcp-servers/{id}', '/secrets/{id}', '/tasks/{id}'],
        'DELETE': ['/mcp-servers/{id}', '/bots/{id}/skills/{skill}', '/sessions/{id}', '/bots/{id}/connectors/{connectorId}', '/schedules/{id}', '/secrets/{id}'],
    }.items():
        require(all((method, p) in routes for p in paths), '服务端路由契约已变化')
    admin = (ROOT / 'server/admin_auth.go').read_text(encoding='utf-8')
    require('/cloud-' not in admin and not any(
        path.startswith(('/cloud/', '/chat-resources', '/me/token-usage')) or
        path == '/bots/{id}/memory' and method != 'GET' for method, path in routes),
        '开源宿主契约不允许云管理或记忆写入')
    require(all(fragment in source for fragment in (
        '"projects"', '"bots"', '"skills"', 'add("PATCH", path+"/{id}", "update_"', 'add("POST", path, "create_"', 'add("GET", path+"/{id}", "get_"',
        'add("DELETE", path+"/{id}", "delete_"', '"/notifications/stream"'))
        and 'event-subscriptions' not in source, '资源契约已变化')


def run_case(api, fn):
    started = time.monotonic()
    f = Fixture(api)
    status, note = 'PASS', ''
    try:
        fn(f)
        f.verify_execution()
    except Blocked as exc:
        status, note = 'BLOCKED', str(exc)
    except Partial as exc:
        status, note = 'PARTIAL', str(exc)
    except Check as exc:
        status, note = 'FAIL', str(exc)
    except Exception:
        status, note = 'FAIL', '通信或响应契约异常'
    finally:
        try:
            f.cleanup()
        except Exception:
            status, note = 'FAIL', note + ' 清理未完成，请核对隔离账号'
    return status, time.monotonic() - started, '；'.join(filter(None, [note, *f.metrics]))


def execute(api, engine, cases):
    start = time.monotonic()
    counts = dict.fromkeys(('PASS', 'PARTIAL', 'FAIL', 'BLOCKED'), 0)
    print('# 派派协作（PaiCo）接口成绩单\n')
    print('| 编号 | 条款 | 结果 | 秒（含清理） | 说明 |\n|---|---|---|---:|---|')
    with nullcontext() if all(name == 'platform' for name, _, _ in cases) else api.preferences(engine):
        for _, code, fn in cases:
            if code in MEASURED and not os.getenv('PAICO_E2E_EVIDENCE_FILE'):
                status, seconds, note = 'BLOCKED', 0, '缺少 PAICO_E2E_EVIDENCE_FILE'
            else:
                status, seconds, note = run_case(api, fn)
            counts[status] += 1
            print(f'| {code} | {fn.__doc__} | {status} | {seconds:.3f} | {note} |', flush=True)
    print('\n' + ' · '.join(f'{k} {v}' for k, v in counts.items()) +
          f' · 总耗时 {time.monotonic() - start:.3f} 秒')
    if counts['BLOCKED']:
        print('请按 TESTING.md 的前置条件补齐后复检、定向补跑，勿发送敏感值。')
    return 1 if counts['FAIL'] else 4 if counts['BLOCKED'] else 3 if counts['PARTIAL'] else 0


def main(args=None):
    try:
        opts, cases = select(sys.argv[1:] if args is None else args)
        if opts.list:
            for name, code, fn in cases:
                print(name, code, fn.__doc__)
            return 0
        contracts()
        if opts.dry_run:
            print(f'OK：{len(cases)} 条，参数、编号及本地路由契约检查通过（离线）')
            return 0
        ids = '、'.join(code for _, code, _ in cases)
        print('必测：' + ids, flush=True)
        api = platform.dev_client(opts.case) if opts.dev_read else Client.configured()
        return execute(api, os.getenv('PAICO_E2E_ENGINE'), cases)
    except Blocked as exc:
        print(f'BLOCKED：{ids}。{exc}。补齐后复检并按原编号补跑。', file=sys.stderr)
    except KeyboardInterrupt:
        print('已中断，请核对隔离账号的清理结果', file=sys.stderr)
        return 130
    except Check as exc:
        print('FAIL:', exc, file=sys.stderr)
    except Exception:
        print('FAIL: 请检查环境、外部文件和网关响应', file=sys.stderr)
    return 2


if __name__ == '__main__':
    sys.exit(main())
