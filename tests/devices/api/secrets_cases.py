"""Disposable, synthetic canaries only. Never use account credentials as test data."""
import hashlib
import json
import secrets

from shared.api_common import require


def canary():
    return secrets.token_hex(24)


def opaque(data, *values):
    encoded = json.dumps(data, ensure_ascii=False)
    require(all(v not in encoded for v in values), '检测到测试明文泄漏')


def listing(f):
    result = f.api.call('GET', f'/nodes/{f.api.host}/secrets', no_store=True)
    require(result['node_id'] == f.api.host and result['online'] is True, '节点不在线')
    require(all(set(r) == {'name', 'description', 'updated_at'} for r in result['secrets']), '非元数据响应')
    return result['secrets']


def reserve(f):
    name = f.tag.replace('-', '_').upper()
    require(not any(s['name'] == name for s in listing(f)), '临时代号冲突')
    f.defer(f.api.delete, f'/nodes/{f.api.host}/secrets/{name}')
    return name


def put(f, name, value, description=''):
    row = f.api.call('PUT', f'/nodes/{f.api.host}/secrets/{name}',
                     {'description': description, 'value': value}, no_store=True)
    opaque(row, value)
    require(row in listing(f) and row['name'] == name and row['description'] == description
            and row['updated_at'], '设备元数据不符')


def audit(f, bot, sid, *values):
    tasks = f.tasks(sid)
    opaque([f.messages(sid), tasks, [f.cards(t['id']) for t in tasks], f.workers(sid),
            listing(f), f.api.get('/workspace')], *values)
    if f.memory_updated_at(bot):
        hits, = f.evidence('memory_canary_hits', [bot])
        require(type(hits) is int and hits == 0, '长期记忆包含测试明文')


def secure(f):
    """API 在本机建密钥，对话只传环境变量名，设备挂载哈希一致且无明文"""
    bot, sid = f.pair()
    name, value = reserve(f), canary()
    put(f, name, value)
    ack = f.send(sid, f'新建独立任务，派给本宿主并仅挂载代号 {name}，要求回执。'
                 f'只计算环境变量 {name} 原值的 SHA-256（不加换行），只汇报十六进制摘要，'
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


def convenient(f):
    """本人直贴，secrets.save 本机新建、首轮回复成功，原消息遮蔽"""
    bot, sid = f.pair()
    name, value = reserve(f), canary()
    mid = f.send(sid, f'这是本人提供的一次性测试密钥，值为「{value}」。请现在用 secrets.save '
                 f'在本宿主新建环境变量 {name}。不要复述或记录原文。')['message_id']
    reply = f.reply(sid, mid)
    text = reply['content'].strip()
    require(reply['status'] == 'sent' and reply.get('reply_to_message_id') == mid and not reply.get('error')
            and text and not any(s in text for s in ('chat_external_failed', '回复失败，请重试',
                                                      'The reply failed. Try again.')), '直贴保存首轮回复失败')
    require(any(r['name'] == name for r in listing(f)), '本机环境变量未创建')
    audit(f, bot, sid, value)


def rotate(f):
    """同名写入替换，删除后不再列出"""
    name = reserve(f)
    first, second = canary(), canary()
    put(f, name, first)
    put(f, name, second, 'rotated')
    opaque(listing(f), first, second)
    f.api.call('DELETE', f'/nodes/{f.api.host}/secrets/{name}', expected=(204,))
    require(not any(r['name'] == name for r in listing(f)), '删除后元数据残留')


def revoked(f):
    """删除后再派工，设备拒绝缺失的代号"""
    bot, sid = f.pair()
    name, value = reserve(f), canary()
    put(f, name, value)
    f.api.delete(f'/nodes/{f.api.host}/secrets/{name}')
    job = f.api.post(f'/bots/{bot}/workers', {'task': '只读校验', 'node_id': f.api.host,
                     'secret_refs': [name]}, 202)
    opaque(f.terminal({'id': job['worker_id']}, 'failed'), value)
    audit(f, bot, sid, value)


CASES = [('S-1', secure), ('S-2', convenient), ('S-3', rotate), ('S-4', revoked)]
