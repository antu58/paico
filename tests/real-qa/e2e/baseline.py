"""Read-only dev authorization and account baseline snapshot for real-qa observer."""
import hashlib
import json
import os
import stat
from pathlib import Path
from urllib.request import Request

from common import ROOT
from chat.api.verify import connect
from shared.api_common import Blocked, Check


class Unsafe(Check):
    """Stop the run on authorization or baseline anomalies."""


def guard(condition, reason):
    if not condition:
        raise Unsafe(reason)


def authorize(history=False, temporary=False):
    if os.getenv('PAICO_E2E_ISOLATED') or not all(os.getenv(k) for k in
            ('PAICO_E2E_AUTH_FILE', 'PAICO_DEV_ACCOUNT', 'PAICO_E2E_BASE_URL')):
        raise Blocked('需专用 dev 入口、预期账号及独立授权，禁止独占标记')
    path = Path(os.environ['PAICO_E2E_AUTH_FILE'])
    directory, info = path.parent.lstat(), path.lstat()
    guard(path == path.resolve(strict=True) and ROOT not in path.parents
          and stat.S_ISREG(info.st_mode) and info.st_nlink == 1
          and directory.st_uid == info.st_uid == os.getuid()
          and stat.S_IMODE(directory.st_mode) == 0o700 and stat.S_IMODE(info.st_mode) == 0o600,
          '授权路径、属主或权限不符')
    config = json.loads(path.read_text())
    guard(config['environment'] == 'skiff-dev' and config['account'] == os.environ['PAICO_DEV_ACCOUNT']
          and config['origin'] == os.environ['PAICO_E2E_BASE_URL']
          and config['token_endpoint'] == config['origin'] + '/oauth2/token',
          '授权环境、主体或入口不符')
    binding = 'PAICO_SCENARIO_TASK_ACCOUNT' if temporary else 'PAICO_SCENARIO_HISTORY_ACCOUNT'
    if history and config['account'] != os.getenv(binding):
        raise Blocked('任务实测仅限按保留策略单独授权的专用身份')
    api, _ = connect(require_model=False)
    with api.open(Request(api.base + '/api/me', headers={'Authorization': api.authorization()}), (200,)) as r:
        owner = json.load(r)['user_id']
    guard(bool(owner), '主体缺失')
    return api, owner


def _digest(value):
    return hashlib.sha256(json.dumps(value, sort_keys=True, ensure_ascii=False).encode()).digest()


def _keyed(rows, key='id'):
    result = {r[key]: _digest(r) for r in rows}
    guard(len(result) == len(rows), '快照含重复对象')
    return result


def _device_settings(nodes):
    fields = ('node_id', 'device_type', 'default_worker_engine', 'default_chat_engine',
              'default_worker_model', 'default_chat_model', 'effective_worker_model',
              'effective_chat_model', 'accepting_work', 'all_agents_disabled')
    return _keyed([{k: row.get(k) for k in fields} for row in nodes if row.get('owned')], 'node_id')


def snapshot(api, owner):
    bots = api.get('/bots')
    guard(bots and all(b['user_id'] == owner for b in bots), '账号缺少已有派派或派派归属不符')
    sessions, memory = [], {}
    for b in bots:
        path = '/bots/' + b['id']
        # GET /topics elects a main session. Never use it on a pre-existing Pai.
        sessions.extend(api.get(path + '/sessions')['items'])
        guard('memory_updated_at' in b and not b.keys() & {'memory', 'memory_entries', 'memory_hash'}, '派派只展示记忆更新时间')
        memory[b['id']] = _digest(b['memory_updated_at'])
    return dict(bots=_keyed([{k: v for k, v in b.items() if k not in
                             ('online', 'host_online', 'availability')} for b in bots]),
                sessions=_keyed(sessions), memory=memory, devices=_device_settings(api.get('/nodes')),
                tasks=_keyed(api.get('/tasks?status=all')['tasks']), workers=_keyed(api.get('/workers')),
                collaborations=_keyed(api.get('/collaborations')['items']),
                schedules=_keyed(api.get('/schedules')['schedules']))
