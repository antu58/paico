"""One approved smoke on a dedicated dev identity. No suite or general-purpose prompt."""
import hashlib
import json
import os
import re
import stat
import sys
import time
from pathlib import Path
from urllib.parse import urlencode, urlsplit
from urllib.request import ProxyHandler, Request, build_opener

from chat.api.cases import check_replies
from shared.api_common import Blocked, Check, Client, Fixture, NoRedirect, ROOT, WaitExpired, external, require, uid, validate_options


def connect(*, require_model=True):
    base, timeout, engine = validate_options()
    if not (base and os.getenv('PAICO_DEV_ACCOUNT') and os.getenv('PAICO_E2E_AUTH_FILE')
            and (not require_model or os.getenv('PAICO_E2E_MODEL') and engine)):
        raise Blocked('请确认专用测试身份、外部授权配置、目标源站' + ('与单个模型' if require_model else ''))
    config = external('PAICO_E2E_AUTH_FILE')
    scopes = config['scope']
    require(config['account'] == os.environ['PAICO_DEV_ACCOUNT'] and config['origin'] == base
            and config['resource'] == base + '/api/skiff' and config['client_id'] == 'skiff-client'
            and set(scopes.split() if isinstance(scopes, str) else scopes) == {'openid', 'profile', 'skiff.access'},
            '指定身份、目标或权限不一致')
    api = Client(base, config['personal_access_token'], timeout)
    api.opener = build_opener(ProxyHandler({}), NoRedirect())

    def read(path, *, token=None, body=None):
        headers = {'Authorization': token} if token else {}
        with api.open(Request(base + path, body, headers), (200,)) as response:
            return json.load(response)

    doc = read('/.well-known/openid-configuration')
    require(doc['issuer'] == base and doc['token_endpoint'] == base + '/oauth2/token'
            and doc['userinfo_endpoint'] == base + '/oauth2/userinfo', '身份服务不匹配')
    form = urlencode({'grant_type': 'urn:identity:params:oauth:grant-type:personal_access_token',
                      'personal_access_token': api.pat, 'client_id': config['client_id'],
                      'scope': 'openid profile'}).encode()
    identity = read('/oauth2/token', body=form)
    require(set(identity['scope'].split()) == {'openid', 'profile'}, '身份票据权限不符')
    sub = read('/oauth2/userinfo', token='Bearer ' + identity['access_token'])['sub']
    owner = read('/api/me', token=api.authorization())
    require(sub and sub == owner['subject'] and owner['user_id'], '身份与业务主体不一致')
    return api, engine


def window():
    if not os.getenv('PAICO_DEV_DRAW_FILE'):
        raise Blocked('等待独占端点就绪与受保护的单次授权文件')
    path = Path(os.environ['PAICO_DEV_DRAW_FILE'])
    require(path == path.resolve(strict=True) and ROOT not in path.parents, '使用仓库外绝对路径')
    directory = path.parent.stat()
    require(directory.st_uid == os.getuid() and stat.S_IMODE(directory.st_mode) == 0o700, '需要专属临时目录')
    with os.fdopen(os.open(path, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK)) as stream:
        info = os.fstat(stream.fileno())
        require(stat.S_ISREG(info.st_mode) and info.st_uid == os.getuid() and info.st_nlink == 1
                and stat.S_IMODE(info.st_mode) == 0o600, '仅接受本人的单次授权文件')
        data = json.load(stream)
    url = urlsplit(data['url'])
    require(url.scheme == 'https' and url.hostname and url.username is None and url.port in (None, 443)
            and not url.query and not url.fragment and re.fullmatch(r'/[a-zA-Z0-9._~/-]+', url.path)
            and re.fullmatch('[A-Za-z0-9]{32,}', data['key']) and re.fullmatch('[a-f0-9]{32}', data['batch'])
            and time.time() < data['expires_at'] <= time.time() + 600, '单次授权无效或已过期')
    return data


def smoke(api, case):
    if case == 'check':
        return
    if os.getenv('PAICO_DEV_ALLOW') != case:
        raise Blocked('需本次测试账号写入、模型费用及正常通知授权')
    draw = window() if case == 'mcp' else None
    service = version = None
    f = Fixture(api)
    cleanup = []
    marker = uid()[:12]

    def created(root, body):
        row = api.post(root, body, 201)
        require(re.fullmatch('[0-9a-f]{32}', row['id']) and row.get('name', row.get('title')) == f.tag,
                '临时资源标识不匹配')
        return row['id']

    try:
        if not api.host:
            raise Blocked('请指定专用 PAICO_E2E_HOST')
        bot = created('/bots', {'host_node_id': api.host, 'name': f.tag, 'persona': '仅回答本轮合成问题，不操作设备或外发。'})
        path = '/bots/' + bot
        cleanup.append(path)
        question = '只回复 ' + marker
        if case == 'web':
            source = 'https://www.rfc-editor.org/rfc/rfc9457.txt'
            question = (f'请用联网工具读取 IETF 公开原文 {source}，只返回文中第一个 JSON 示例的 detail 原文和该来源网址。'
                        '不能联网时只回复无法联网，不要凭记忆作答。')
        if case == 'memory':
            seed = created(path + '/sessions', {'title': f.tag})
            f.sessions[seed] = bot
            cleanup.append('/sessions/' + seed)
            f.chat(seed, '请长期记住：合成验收代号为 ' + marker + '。')
            f.until(lambda: f.memory_updated_at(bot), '记忆未提交')
            question = '我的合成验收代号是什么？只回复代号。'
        if case == 'skill':
            skill = created('/skills', {'name': f.tag, 'scope': 'bot',
                                        'content': '收到合成验收请求时，仅回复 ' + marker + '。'})
            cleanup.extend(['/skills/' + skill, path + '/skills/' + skill])
            api.post(path + '/skills', {'skill_id': skill}, 204)
            require(any(s['id'] == skill and s['version'] == 1 for s in api.get(path + '/skills')), '技能未挂载')
            question = '按已挂载技能处理合成验收请求，只回复验收代号。'
        sid = created(path + '/sessions', {'title': f.tag})
        f.sessions[sid] = bot
        cleanup.append('/sessions/' + sid)
        if case == 'reply':
            try:
                check_replies(f, bot, sid)
                if os.getenv('PAICO_DEV_VERIFY_EXECUTION') == '1':
                    f.verify_execution()
                print('PASS: 引用、冲突重试、原问题与唯一续轮；通知送达未核验')
            finally:
                for task in f.tasks(sid):
                    if task['bot_id'] == bot and task['session_id'] == sid and task['status'] not in ('done', 'canceled'):
                        api.call('PATCH', '/tasks/' + task['id'], {'status': 'canceled', 'expected_version': task['version']})
            return
        if draw:
            require(time.time() < draw['expires_at'], '授权已过期')
            row = api.call('POST', '/mcp-servers', {'name': f.tag, 'url': draw['url'], 'enabled': True,
                           'headers': {'Authorization': 'Bearer ' + draw['key']}}, (201,), no_store=True)
            require(re.fullmatch('mcp_[0-9a-f]{32}', row['id']) and row['name'] == f.tag, '服务标识不匹配')
            service, version = '/mcp-servers/' + row['id'], row.get('version')
            require(row['enabled'] and [t['name'] for t in row['tools']] == ['draw']
                    and draw['key'] not in json.dumps(row), '工具或授权遮蔽不符')
            question = f"仅调用服务 {f.tag} 的 draw 一次，batch={draw['batch']}，只回复返回的随机码。"
        mid = f.send(sid, question)['message_id']
        try:
            row = f.reply(sid, mid)
        except WaitExpired:
            rows = f.messages(sid)
            sessions = api.get(path + '/sessions')['items']
            print('超时诊断：原消息可见', any(r['id'] == mid for r in rows),
                  '关联消息数', sum(r.get('reply_to_message_id') == mid for r in rows),
                  '会话运行中', any(s['id'] == sid and s['status'] == 'running' for s in sessions))
            raise
        answer = row['content'].strip()
        require(row['reply_to_message_id'] == mid, '回复关联错误')
        require(len([m for m in f.messages(sid) if m.get('reply_to_message_id') == mid]) == 1, '回复重复')
        if case == 'web':
            if '无法联网' in answer:
                raise Blocked('本轮未能联网；需核对所选引擎的工具能力')
            require('Your current balance is 30, but that costs 50.' in answer and source in answer,
                    '公开页面答案或引用不符')
            print('PASS: 原文与引用吻合；会话引擎、模型回读匹配')
            sources, = f.evidence('search_sources', [mid])
            require(isinstance(sources, list) and source in sources, '缺少本轮独立来源记录')
            print('PASS: 本轮来源记录匹配')
        elif draw:
            require(re.fullmatch('[a-f0-9]{32}', answer) and answer != draw['batch'], '未返回随机码')
            print('batch', draw['batch'], 'sha256', hashlib.sha256(answer.encode()).hexdigest())
            raise Blocked('等待独立回执确认该批次仅调用一次且摘要一致，不重复发送')
        else:
            require(answer == marker, '本轮答案不匹配')
            print('PASS:', case, '命中 1 条唯一精确回复；会话引擎、模型回读匹配')
        if os.getenv('PAICO_DEV_VERIFY_EXECUTION') == '1':
            f.verify_execution()
            print('PASS: 独立执行记录匹配')
        else:
            print('未核验：供应商执行计量、通知送达')
    finally:
        errors = 0
        if service:
            cleanup.append(service)
            try:
                disabled = api.call('PATCH', service, {'enabled': False, 'expected_version': version})
                require(not disabled['enabled'], '未停用本轮服务')
            except Exception:
                errors += 1
        for item in reversed(cleanup):
            try:
                api.delete(item)
            except Exception:
                errors += 1
        require(not errors, '本次资源清理未完成，请核对专用账号')
        if cleanup:
            print('本轮临时资源已清理')


def main(args):
    if len(args) != 1 or args[0] not in ('check', 'ask', 'reply', 'skill', 'memory', 'web', 'mcp'):
        print('请选择 check、ask、reply、skill、memory、web 或 mcp 中的一项')
        return 2
    if os.getenv('PAICO_DEV_VERIFY_EXECUTION', '0') not in ('0', '1'):
        return 2
    try:
        api, engine = connect()
        print('PASS: 指定渠道、主体一致与普通权限')
        smoke(api, args[0])
        return 0
    except Blocked as error:
        print('BLOCKED:', error)
        return 4
    except Check as error:
        print('FAIL:', error)
    except Exception:
        print('FAIL: 请核对外部配置、连接或响应契约')
    return 1


if __name__ == '__main__':
    sys.exit(main(sys.argv[1:]))
