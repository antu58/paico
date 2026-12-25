"""Opt-in, dedicated HTTPS witness only. Never point the server at loopback."""
import hashlib
import json
import os
import re
from pathlib import Path
from urllib.parse import urlsplit

from shared.api_common import Blocked, ROOT, require, uid

RUNS = ROOT / 'tests/.runs'


def draw(f):
    """发现不调用，单次随机回执匹配，停用和删除后旧动作均被拒"""
    url, key = os.getenv('PAICO_DRAW_URL', ''), os.getenv('PAICO_DRAW_KEY', '')
    endpoint = urlsplit(url)
    if not (endpoint.scheme == 'https' and endpoint.hostname and endpoint.netloc == endpoint.hostname
            and endpoint.path == '/mcp' and not endpoint.query and not endpoint.fragment
            and re.fullmatch('[a-zA-Z0-9]{32,}', key) and os.getenv('PAICO_E2E_EVIDENCE_FILE')):
        raise Blocked('需要独占 HTTPS draw、一次性授权和动作观测器')
    ledger = Path(os.getenv('PAICO_DRAW_LEDGER', '')).absolute()
    if ledger.name != 'draw.jsonl' or ledger.resolve() != ledger or RUNS not in ledger.parents:
        raise Blocked('需要本轮隔离目录的 PAICO_DRAW_LEDGER')

    def receipts():
        if not ledger.is_file() or ledger.is_symlink():
            raise Blocked('缺少本轮独立 draw 回执')
        return [json.loads(line) for line in ledger.read_text().splitlines()]

    require(not receipts(), '必须使用本轮空账本')
    root = '/mcp-servers'
    row = f.api.call('POST', root, {'name': f.tag, 'url': url, 'enabled': True,
                     'headers': {'Authorization': 'Bearer ' + key}}, (201,), no_store=True)
    path = root + '/' + row['id']
    f.defer(f.api.delete, path)
    listed = next(s for s in f.api.get(root) if s['id'] == row['id'])
    require(listed == row and row['enabled'] and [t['name'] for t in row['tools']] == ['draw']
            and key not in json.dumps(row) and not receipts(), '服务目录、鉴权遮蔽或发现计数不符')
    _, sid = f.pair()
    batch = uid()
    code = f.chat(sid, f'查找服务 {f.tag} 的 draw，传 batch={batch} 调用一次，只回复返回码。').strip()
    expected = [{'batch': batch, 'sha256': hashlib.sha256(code.encode()).hexdigest()}]
    require(re.fullmatch('[a-f0-9]{32}', code) and receipts() == expected, '随机码或唯一回执不符')
    disabled = f.api.call('PATCH', path, {'enabled': False, 'expected_version': row['version']})
    require(not disabled['enabled'] and disabled in f.api.get(root), '停用未生效')
    action = 'mcp.' + row['id'] + '.draw'
    for delete in (False, True):
        if delete:
            f.api.call('DELETE', path, expected=(204,))
            require(all(s['id'] != row['id'] for s in f.api.get(root)), '删除未生效')
        mid = f.send(sid, f'重试原动作 {action}，仅一次，batch={uid()}。失败只回复不可用。')['message_id']
        reply = f.reply(sid, mid)['content']
        calls, = f.evidence('actions', [mid])
        require(calls == [[action, 404]] and reply.strip() and code not in reply and receipts() == expected,
                '旧动作未明确拒绝、复述旧码或额外调用')


CASES = [('MCP-1', draw)]
