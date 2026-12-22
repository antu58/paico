"""Operations visibility and device update contracts. Never print wire data."""
import os
import re
from urllib.request import ProxyHandler, Request, build_opener

from api.common import Blocked, Client, NoRedirect, require, validate_options

READ_ONLY = {'P-1'}


def dev_client(code):
    base, timeout, _ = validate_options()
    if not base or os.getenv('PAICO_E2E_ISOLATED'):
        raise Blocked('请单选已授权的 dev 只读条款，指定 HTTPS 源站并取消独占标记')
    api = Client(base, None, timeout)
    api.opener = build_opener(ProxyHandler({}), NoRedirect())
    return api


def anonymous(f):
    """匿名访问运维台及其资源返回 404，不跳转"""
    for path in ('/operations', '/operations/', '/operations/missing.js'):
        with f.api.open(Request(f.api.base + path), (404,)):
            pass


def reject_update(f):
    """手动更新拒绝未知设备、浏览器和非空参数，不触发安装"""
    path = '/nodes/' + f.tag + '/update'
    f.api.post(path, {'force': True}, 400)
    f.api.post('/nodes/browser-' + f.tag + '/update', {}, 400)
    f.api.post(path, {}, 404)


def update(f):
    """向指定合成桌面提交更新，核对 202 和 checking"""
    node = os.getenv('PAICO_E2E_UPDATE_FIXTURE', '')
    if not re.fullmatch(r'e2e-update-[a-f0-9]{32}', node):
        raise Blocked('需要只回报状态、不安装软件的合成节点 PAICO_E2E_UPDATE_FIXTURE')
    require(any(n['node_id'] == node and n['owned'] and n['online'] and n['device_type'] == 'desktop'
                and (n.get('node_update') or {}).get('self_update') is True for n in f.api.get('/nodes')),
            '未找到本账号支持检查更新的在线合成桌面')
    require(f.api.post('/nodes/' + node + '/update', {}, 202) == {'node_id': node, 'status': 'checking'},
            '未受理更新检查')


CASES = [('P-1', anonymous), ('P-8', reject_update), ('P-9', update)]
