"""Provider visibility, accounting and device contracts. Never print wire data."""
import json
import os
import re
from pathlib import Path
from urllib.parse import urlencode
from urllib.request import ProxyHandler, Request, build_opener

from api.chat.verify import connect
from api.common import ACCOUNT, Blocked, Client, NoRedirect, external, require, validate_options

READ_ONLY = {'P-1', 'P-2', 'P-3', 'P-4'}
ADMIN = '/admin/cloud-providers'
CATALOG = '/cloud/agents'
USAGE = '/me/token-usage?tz=UTC&days='


def dev_client(code):
    base, timeout, _ = validate_options()
    if not base or os.getenv('PAICO_E2E_ISOLATED'):
        raise Blocked('请单选已授权的 dev 只读条款，指定 HTTPS 源站并取消独占标记')
    if code in ('P-2', 'P-4'):
        return connect(require_model=False)[0]
    api = Client(base, None, timeout)
    api.opener = build_opener(ProxyHandler({}), NoRedirect())
    return api


def anonymous(f):
    """匿名访问运维台及其资源返回 404，不跳转"""
    for path in ('/operations', '/operations/', '/operations/missing.js'):
        with f.api.open(Request(f.api.base + path), (404,)):
            pass


def choices(view):
    ready = {row['id'] for row in view['accounts'] if row['status'] == 'ready'}
    for role in ('chat', 'exec'):
        choice = view[role]
        if not choice:
            raise Blocked('请先在管理台设置就绪的系统对话和执行模型')
        require(set(choice) <= {'account_id', 'model', 'thinking'} and choice['account_id'] in ready
                and choice['model'], '生效模型不在就绪池或含额外字段')


def public_pool(f):
    """普通用户仅见就绪目录、无额度或授权材料，管理 API 拒绝"""
    f.api.call('GET', ADMIN, expected=(403,))
    for path in (CATALOG, '/chat-resources'):
        view = f.api.call('GET', path, no_store=True)
        roles = ('effective_chat', 'effective_exec', 'effective_default_exec')
        require(set(view) == {'accounts', 'chat', 'exec', 'chat_inherited', 'exec_inherited',
                              'catalog_revision', 'default_exec', *roles}
                and view['catalog_revision'] and all(set(view[r]) == {'status', 'inherited', 'account_id',
                    'source_kind', 'source_display_name', 'model', 'thinking'}
                    and set(view[r]['thinking']) <= {'state', 'value'} for r in roles)
                and view['chat_inherited'] is True and type(view['exec_inherited']) is bool
                and all(set(a) <= {'id', 'provider', 'name', 'status', 'kind', 'display_name'}
                        and a['kind'] and a['display_name'] and a['status'] == 'ready'
                        and ACCOUNT.fullmatch(a['id']) and a['provider'] for a in view['accounts']),
                '普通目录泄漏内部字段或状态不符')
        choices(view)
    choice = view['chat']
    models = f.api.call('GET', CATALOG + '?account_id=' + choice['account_id'], no_store=True)
    require(set(models) == {'id', 'models'} and models['id'] == choice['account_id']
            and all(set(m) <= {'id', 'thinking', 'chat_thinking', 'exec_thinking'}
                    and all(set(m[k]) <= {'state', 'value'} for k in ('chat_thinking', 'exec_thinking'))
                    for m in models['models'])
            and any(m['id'] == choice['model'] for m in models['models']), '默认对话模型目录异常')


def credential(api, key, field):
    if not os.getenv(key):
        raise Blocked('请安全注入仓库外的 ' + key)
    path = Path(os.environ[key])
    if path.is_symlink() or not path.is_file() or path.stat().st_mode & 0o077:
        raise Blocked('请为 ' + key + ' 提供仅本人可读的普通授权文件')
    config = external(key)
    require(config['origin'] == api.base and isinstance(config[field], str) and config[field].strip(),
            '独立授权文件与目标不匹配')
    return config[field]


def admin_pool(f):
    """管理员只读服务提供商、系统双默认与有效额度窗口"""
    token = credential(f.api, 'PAICO_E2E_ADMIN_FILE', 'access_token')
    view = f.api.call('GET', ADMIN, public_headers={'Authorization': 'Bearer ' + token}, no_store=True)
    choices(view)
    windows = []
    for account in view['accounts']:
        require(not {'api_key', 'refresh_token', 'access_token', 'binding'} & account.keys(), '管理目录回显凭据')
        if account.get('quota'):
            require(account['id'] in ('oauth_google', 'oauth_openai-codex') and account['status'] == 'ready',
                    '额度归属错误')
            windows.extend(account['quota']['windows'])
    if not windows:
        raise Blocked('未观测到有效的 ChatGPT 或 Google 额度，请在获得新样本后重查')
    require(all(w['name'] and type(w['used_percent']) in (int, float) and 0 <= w['used_percent'] <= 100
                for w in windows), '额度窗口异常')


def check_usage(view):
    total = 0
    for kind in ('bots', 'nodes'):
        groups = view[kind]
        require(isinstance(groups, list) and len({g['id'] for g in groups}) == len(groups), '统计分组重复')
        for group in groups:
            models = group['models']
            require(models and all(set(m) == {'series', 'model', 'total_tokens'} and type(m['total_tokens']) is int
                                   and m['total_tokens'] > 0 for m in models), '模型用量缺失或含缓存明细')
            require(sum(m['total_tokens'] for m in models) == group['total_tokens'], '模型与分组总量不符')
            total += group['total_tokens']
    if total:
        require(total == view['total_tokens'] == view['input_tokens'] + view['output_tokens'], '计费总量不符')
    else:
        require(set(view) == {'bots', 'nodes'}, '缺报时不能填零')
    return total


def usage(f):
    """今日、7 日、30 日 Token 分组、合计、缺报和非法周期"""
    for path in (USAGE + '2', '/me/token-usage?tz=Local&days=1'):
        f.api.call('GET', path, expected=(400,))
    totals = [check_usage(f.api.get(USAGE + days)) for days in ('1', '7', '30')]
    require(totals == sorted(totals), '统计窗口总量倒挂')
    if not totals[-1]:
        raise Blocked('空态正确，缺少近 30 日真实计量样本')


def tenancy(f):
    """两名专用主人有独立计量，伪造 user_id 不能切换归属"""
    pat = credential(f.api, 'PAICO_E2E_SECOND_FILE', 'personal_access_token')
    other = Client(f.api.base, pat, f.api.timeout)
    owners = []
    for api in (f.api, other):
        request = Request(api.base + '/api/me', headers={'Authorization': api.authorization()})
        with api.open(request, (200,)) as reply:
            owners.append(json.load(reply)['user_id'])
    require(all(owners) and owners[0] != owners[1], '未提供不同主体')
    ids = []
    for api, foreign in ((f.api, owners[1]), (other, owners[0])):
        view = api.get(USAGE + '30')
        check_usage(view)
        require(api.get(USAGE + '30&' + urlencode({'user_id': foreign})) == view, '外部主体参数改变本账号用量')
        ids.append({row['id'] for row in view['bots']})
    if not all(ids):
        raise Blocked('两个静止测试账号均需近 30 日派派计量')
    require(ids[0].isdisjoint(ids[1]), '派派计量跨账号')


def reject_personal(f):
    """拒绝个人云账号新增、编辑和登录入口"""
    for method, tail in (('POST', ''), ('PATCH', '/key_invalid'), ('POST', '/oauth_google/login/start')):
        f.api.call(method, CATALOG + tail, {}, (404, 405))


def inheritance(f):
    """平台对话始终继承，云电脑执行和单派派对话独立覆盖与恢复"""
    api = f.api
    original = api.get(CATALOG)
    choices(original)
    require(original['chat_inherited'] is True, '对话未继承平台默认')
    if (original['exec_inherited'] is not True or os.getenv('PAICO_E2E_ENGINE') or os.getenv('PAICO_E2E_MODEL')
            or os.getenv('PAICO_E2E_ALLOW_DEFAULT') != '1'):
        raise Blocked('需要继承平台执行默认的独占账号，清除引擎覆盖并明确授权临时偏好写入')
    system = original['chat']
    account = system['account_id']
    require(ACCOUNT.fullmatch(account), '账号标识异常')
    models = api.get(CATALOG + '?account_id=' + account)['models']
    alternative = next((m for m in models if m['id'] != system['model']), None)
    if not alternative:
        raise Blocked('默认账号需要第二个可用模型')
    override = {'account_id': account, 'model': alternative['id']}
    if alternative.get('thinking'):
        override['thinking'] = alternative['thinking'][0]
    execution = override if override != original['exec'] else system
    path = '/bots/' + f.bot()

    def check(choice):
        current = api.get(CATALOG)
        require(current['chat'] == system and current['chat_inherited'] is True
                and current['exec'] == (choice or original['exec']) and current['exec_inherited'] is (choice is None),
                '平台对话或云电脑执行偏好不符')

    def restore():
        api.call('PATCH', '/cloud/preferences', {'exec': None}, (204,))
        check(None)

    f.defer(restore)
    api.call('PATCH', '/cloud/preferences', {'exec': execution}, (204,))
    check(execution)
    for choice in (override, None):
        api.call('PATCH', path, {'chat': choice})
        require(api.get(path).get('chat') == choice, '派派覆盖或恢复不符')
        check(execution)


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


def pi_worker(f):
    """云电脑 Pi 执行目标、成功终态与结果回读"""
    target = f.api.get(CATALOG)['exec']
    if not target or not ACCOUNT.fullmatch(target['account_id']) or target['account_id'] == 'oauth_google':
        raise Blocked('请指定使用 Pi 的云电脑执行默认，如 Google API Key 而非 Google 登录')
    bot = f.bot()
    ack = f.api.post('/bots/' + bot + '/workers', {'node_id': 'cloud', 'task': '仅计算 317 乘以 43，只返回十进制结果，不读写文件。'}, 202)
    row = f.terminal({'id': ack['worker_id']})
    require(all(item['engine'] == 'pi' and item['bot_id'] == bot and item['node_id'] == 'cloud'
                and item['model'] == target['model'] for item in (ack, row)) and '13631' in row['log_summary'],
            '云电脑执行路由或结果不符')


CASES = [('P-1', anonymous), ('P-2', public_pool), ('P-3', admin_pool), ('P-4', usage),
         ('P-5', tenancy), ('P-6', reject_personal), ('P-7', inheritance), ('P-8', reject_update),
         ('P-9', update), ('P-10', pi_worker)]
