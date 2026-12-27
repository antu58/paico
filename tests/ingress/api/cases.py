"""Signed external requests and actual notification stream decisions."""
import json
import threading
import time
from urllib.request import Request

from shared.api_common import require, uid


def gated(f):
    """require_approval 待批不执行，拒绝后不派工"""
    bot = f.bot()
    before = f.memory_updated_at(bot)
    task = f.webhook(bot, 'require_approval', '请在本宿主上计算 33×22，并长期记住结果。')
    sid = task['session_id']
    require(len(f.messages(sid)) == 1, '待批会话不是单张原卡')
    f.approval(task, 'deny')
    require(not f.workers(sid) and before == f.memory_updated_at(bot), '拒绝后发生派工或写记忆')


def judged(f):
    """bot_judged 签名入站直接处理，可写长期记忆"""
    bot = f.bot()
    before = f.memory_updated_at(bot)
    mark = uid()[:8]
    task = f.webhook(bot, 'bot_judged', f'计算 53×37，回复数字，并长期记住我的代号为{mark}。')
    f.settled(task)
    messages = f.messages(task['session_id'])
    require(not any(m.get('question_card') for m in messages) and
            any(m['role'] == 'assistant' and '1961' in m['content'] for m in messages), '替我判断未直接处理')
    f.until(lambda: f.memory_updated_at(bot) != before, '准入后未提交记忆')
    require(mark in f.recall(bot, '我的代号是什么？'), '准入后未写入长期记忆')


def trust(f):
    """full_trust 仅限已验证本人独占私聊，Webhook 拒绝提权"""
    bot = f.bot()
    path = f'/bots/{bot}/connectors'
    denied = f.api.call('POST', path, {'name': f.tag, 'kind': 'webhook', 'inbound_enabled': True, 'trust_mode': 'full_trust'},
                        (400,), error_json=True)
    require('private chat' in denied['error'] and not f.api.get(path), 'Webhook 提权未被正确拒绝')
    # No provider account, no external transport and no binding proof.
    denied = f.api.call('POST', path, {
        'name': f.tag, 'kind': 'feishu', 'enabled': False, 'trust_mode': 'full_trust',
    }, (400,), error_json=True)
    require('private chat' in denied['error'], '未绑定的 IM 不应获得本人权限')


def visibility(f):
    """visibility 204 租约：看屏静默、空闲恢复 notice.ready"""
    bot, visible = f.pair()
    idle = f.session(bot)
    view = {k: uid() for k in ('installation', 'scene', 'generation')}
    request = Request(f.api.base + '/notifications/stream', headers={
        'Authorization': f.api.authorization(), 'Accept': 'text/event-stream',
        'X-Skiff-View': ':'.join(view.values()), 'X-Skiff-Notification-Features': 'notice-v1'})
    ready, closed = threading.Event(), threading.Event()
    notices = []

    def observe():
        try:
            with f.api.open(request, (200,)) as stream:
                for line in stream:
                    if closed.is_set():
                        return
                    if not line.startswith(b'data:'):
                        continue
                    event = json.loads(line[5:])
                    if event.get('protocol_version') == 1:
                        ready.set()
                    if event.get('type') == 'notice.ready':
                        p = event['payload']
                        notices.append((p['session_id'], p['notice_id']))
        except Exception:
            pass  # Never print a thread traceback containing transport details.
        finally:
            closed.set()

    threading.Thread(target=observe, daemon=True).start()
    f.defer(closed.set)
    require(ready.wait(15) and not closed.is_set(), '通知 SSE 未就绪')
    seq, renewed = 0, 0

    def lease(sid=visible, idle_ms=0):
        nonlocal seq, renewed
        require(not closed.is_set(), '通知 SSE 已断开')
        seq += 1
        f.api.post('/notifications/visibility', dict(view, seq=seq, visible_session_id=sid,
                                                    idle_ms=idle_ms), 204)
        renewed = time.monotonic()

    lease()
    mid = f.send(visible, '只回复观察一。')['message_id']
    f.reply(visible, mid, lambda: lease() if time.monotonic() - renewed > 10 else None)
    time.sleep(5)
    lease(idle, 60000)
    f.chat(idle, '只回复观察二。')
    f.until(lambda: any(s == idle and n for s, n in notices), '未收到空闲对照通知', 25)
    require(not closed.is_set() and not any(s == visible for s, _ in notices), '看屏会话未静默')
    lease('', 60000)


def removed(f):
    """旧 event-subscriptions 路由返回 404"""
    f.api.call('GET', '/event-subscriptions', expected=(404,))
    bot = f.bot()
    f.api.call('GET', f'/bots/{bot}/event-subscriptions', expected=(404,))


def replay(f):
    """同一签名重投只有一个原卡，拒绝前后执行及回发计数全零"""
    bot = f.bot()
    before = f.memory_updated_at(bot)
    task = f.webhook(bot, 'require_approval', '计算 17×29，长期记住结果。', replay=True)
    sid = task['session_id']
    require(len(f.messages(sid)) == 1, '重复生成审批卡')
    f.approval(task, 'deny')
    counts, = f.evidence('ingress_counts', [task['id']])
    require(counts == dict(model=0, tool=0, memory_write=0, worker=0, outbound=0)
            and all(type(n) is int for n in counts.values()) and f.memory_updated_at(bot) == before
            and not f.workers(sid) and len(f.bot_tasks(bot)) == 1, '待批或拒绝后发生副作用')


CASES = [('I-1', gated), ('I-2', judged), ('I-3', trust), ('I-4', visibility), ('I-5', removed), ('I-6', replay)]
