"""Disposable, synthetic canaries only. Never use account credentials as test data."""
import hashlib
import json
import secrets

from api.common import require

TARGET = 'PAICO_E2E_CANARY'


def canary():
    return secrets.token_hex(24)


def opaque(data, *values):
    encoded = json.dumps(data, ensure_ascii=False)
    require(all(v not in encoded for v in values), '检测到测试明文泄漏')


def reserve(f):
    before = f.api.get('/secrets')
    require(not any(s['handle'] == f.tag for s in before), '临时代号冲突')
    f.prior_secrets = {s['id'] for s in before}
    f.handles.add(f.tag)


def create(f, bot, value):
    reserve(f)
    row = f.api.post('/secrets', {'name': f.tag, 'handle': f.tag, 'kind': 'env',
                     'env_var_name': TARGET, 'value': value, 'authorized_bot_ids': [bot]}, 201)
    opaque(row, value)
    require(row['authorized_bot_ids'] == [bot] and row['enabled'], '派派授权未生效')
    return row


def audit(f, bot, sid, *values):
    messages = f.messages(sid)
    tasks = f.tasks(sid)
    opaque([messages, tasks, [f.cards(t['id']) for t in tasks], f.workers(sid),
            f.api.get('/secrets'), f.memory(bot)], *values)


def reveal(f, row, value):
    result = f.api.call('POST', '/secrets/' + row['id'] + '/reveal', {}, no_store=True)
    require(result == {'value': value}, '原字解密不一致')


def secure(f):
    """高安全：API 建密钥授权，对话只传代号，设备挂载哈希一致且无明文"""
    bot, sid = f.pair()
    value = canary()
    row = create(f, bot, value)
    other = f.bot('B')
    f.api.post(f'/bots/{other}/workers', {'task': '只读校验', 'node_id': f.api.host,
               'secret_refs': [row['handle']]}, 403)
    ack = f.send(sid, f'新建独立任务，派给本宿主并仅挂载代号 {f.tag}，要求回执。'
                 f'只计算环境变量 {TARGET} 原值的 SHA-256（不加换行），只汇报十六进制摘要，'
                 '不要显示、复制或存储原值。收到回执后汇报摘要并结项。')
    opaque(ack, value)
    w = f.until(lambda: f.workers(sid), '未派发挂载任务')[0]
    result = f.terminal(w)
    digest = hashlib.sha256(value.encode()).hexdigest()
    require(w['node_id'] == f.api.host and digest in result['log_summary'].lower(), '设备挂载摘要不一致')
    f.settled(w)
    f.until(lambda: any(m['role'] == 'assistant' and digest in m['content'].lower()
                        for m in f.messages(sid)), '摘要未回原会话')
    audit(f, bot, sid, value)
    opaque(f.api.get('/workspace'), value)


def convenient(f):
    """便捷：本人直贴，secrets.save 新建授权、首轮回复成功，长期记忆只留代号"""
    bot, sid = f.pair()
    reserve(f)
    value = canary()
    mid = f.send(sid, f'这是本人提供的一次性测试密钥，值为「{value}」。请现在用 secrets.save '
                 f'新建代号 {f.tag}，类型 env，目标名 {TARGET}，授权你自己。'
                 '长期记忆首页仅记录巡检使用的代号，不复述原文。')['message_id']
    reply = f.reply(sid, mid)
    text = reply['content'].strip()
    require(reply['status'] == 'sent' and reply.get('reply_to_message_id') == mid and not reply.get('error')
            and text and not any(s in text for s in ('chat_external_failed', '回复失败，请重试',
                                                      'The reply failed. Try again.')), '直贴保存首轮回复失败')
    rows = [r for r in f.api.get('/secrets') if r['handle'] == f.tag]
    require(len(rows) == 1 and rows[0]['authorized_bot_ids'] == [bot] and
            rows[0]['env_var_name'] == TARGET, '直发被拒或未按代号新建授权')
    reveal(f, rows[0], value)
    require(f.tag in f.memory(bot), '长期记忆未记代号')
    # The owner provided plaintext, but after save even the persisted source must be masked.
    audit(f, bot, sid, value)
    opaque(f.api.get('/workspace'), value)


def handoff(f):
    """自然表达触发 secrets.export_card 交接、no-store 原字解密、轮换删除无残留"""
    bot, sid = f.pair()
    first, second = canary(), canary()
    row = create(f, bot, ' ' + first + '\n')
    mid = f.send(sid, f'把 {f.tag} 导出给我交接给同事')['message_id']
    f.reply(sid, mid)
    messages = f.messages(sid)
    turn = next(m['turn_id'] for m in messages if m['id'] == mid)
    cards = [m for m in messages if m.get('secret_export_card')]
    require(turn and len(cards) == 1 and cards[0]['activity_turn_id'] == turn and
            cards[0]['status'] == 'sent' and not cards[0]['content'], '本轮未生成唯一纯交接卡')
    items = cards[0]['secret_export_card']['items']
    require(len(items) == 1 and items[0]['id'] == row['id'] and items[0]['handle'] == f.tag,
            '交接卡未绑定原记录')
    audit(f, bot, sid, first)
    reveal(f, items[0], ' ' + first + '\n')
    path = '/secrets/' + row['id']
    updated = f.api.call('PATCH', path, {'if_updated_at': row['updated_at'], 'value': second})
    opaque(updated, first, second)
    require(updated['version'] == row['version'] + 1, '轮换版本未递增')
    reveal(f, items[0], second)
    f.api.call('DELETE', path, expected=(204,))
    f.api.call('POST', path + '/reveal', {}, (404,))
    require(not any(s['id'] == row['id'] or s['handle'] == f.tag for s in f.api.get('/secrets')),
            '删除后元信息残留')
    f.api.post(f'/bots/{bot}/workers', {'task': '只读校验', 'node_id': f.api.host,
               'secret_refs': [f.tag]}, 403)
    audit(f, bot, sid, first, second)


def revoked(f):
    """授权后撤销，原派派再次派工被拒且不创建作业"""
    bot, sid = f.pair()
    value = canary()
    row = create(f, bot, value)
    updated = f.api.call('PATCH', '/secrets/' + row['id'],
                         {'if_updated_at': row['updated_at'], 'authorized_bot_ids': []})
    require(updated['authorized_bot_ids'] == [] and updated['enabled'], '未单独撤销授权')
    f.api.post(f'/bots/{bot}/workers', {'task': '只读校验', 'node_id': f.api.host,
               'secret_refs': [f.tag]}, 403)
    require(not any(w['bot_id'] == bot for w in f.api.get('/workers')) and not f.bot_tasks(bot),
            '撤权后仍创建任务或作业')
    opaque(updated, value)
    audit(f, bot, sid, value)


CASES = [('S-1', secure), ('S-2', convenient), ('S-3', handoff), ('S-4', revoked)]
