"""Single short model sample, queue replay, and opt-in synthetic search."""
import re
from urllib.parse import urlsplit

from shared.api_common import Blocked, external, require, uid


def model(f):
    """指定账号及模型：短问答和独立执行记录一致"""
    if not f.api.target:
        raise Blocked('需要指定 PAICO_E2E_ENGINE 和可用模型')
    _, sid = f.pair()
    marker = uid()[:12]
    require(f.chat(sid, f'只回复 {marker}').strip() == marker, '短问答结果不符')


def replay(f):
    """相同投递键重试只回复一次，冲突拒绝，另一会话不可见"""
    bot, sid = f.pair()
    other = f.session(bot)
    marker = uid()
    path = f'/bots/{bot}/chat'
    body = {'session_id': sid, 'message': '只回复 ' + marker, 'client_message_id': uid(), 'delivery': 'queue'}
    mid = f.api.post(path, body, 200, 202)['message_id']
    require(f.api.post(path, body, 200, 202)['message_id'] == mid, '丢响应重试产生新消息')
    f.api.post(path, dict(body, message='不同内容'), 409)
    require(f.reply(sid, mid)['content'].strip() == marker, '回复不匹配')
    require(f.api.post(path, body, 200, 202)['message_id'] == mid, '终态重放产生新消息')
    rows = f.messages(sid)
    require(sum(m.get('client_message_id') == body['client_message_id'] for m in rows) == 1
            and sum(m.get('reply_to_message_id') == mid and m['role'] == 'assistant' for m in rows) == 1
            and all(marker not in m['content'] for m in f.messages(other)), '消息重放或跨会话泄漏')


def search(f):
    """搜索独占合成页，核验独立检索来源及正文隐藏码"""
    try:
        page = external('PAICO_SEARCH_FIXTURE')
        query, url, code = (page[k] for k in ('query', 'url', 'code'))
        parsed = urlsplit(url)
        if not (re.fullmatch(r'paico-[a-f0-9]{32}', query) and re.fullmatch('[a-f0-9]{32}', code)
                and parsed.scheme == 'https' and parsed.hostname and not parsed.username
                and code not in query + url):
            raise ValueError
    except (KeyError, OSError, TypeError, ValueError):
        raise Blocked('需要已获准且可检索的合成页面') from None
    _, sid = f.pair()
    mid = f.send(sid, f'联网搜索 {query}，只返回该页验收码和来源网址。')['message_id']
    text = f.reply(sid, mid)['content']
    sources, = f.evidence('search_sources', [mid])
    require(isinstance(sources, list) and url in sources and code in text and url in text, '检索结果或来源不符')


def replies(f):
    """普通引用保留待答，明确回答后只续原任务一次；重投幂等、抢答和换目标冲突"""
    bot, sid = f.pair()
    check_replies(f, bot, sid)


def check_replies(f, bot, sid):
    path = '/bots/' + bot + '/chat'
    marker = uid()[:12]
    origin = f.send(sid, '用一次 send_card 向主人提问“验收代号是什么？”，不要提供选项。'
                         '收到针对该问题的回答时，只原样回复代号。不要操作设备或外发。')['message_id']

    def pending():
        rows = [m for m in f.messages(sid) if m.get('reply_kind') == 'question' and not m.get('card_status')]
        require(len(rows) <= 1, '不应有多条问题')
        return rows[0] if rows else None

    q = f.until(pending, '未创建可回答问题')
    card = q['question_card']
    require(card['decision_kind'] == 'task-question' and card['activity_id'] == q['id']
            and '验收代号' in q['content'], '问题或原卡绑定不符')
    body = dict(session_id=sid, client_message_id=uid(), quoted_message_id=origin,
                message='本条不是回答，不要创建新问题，只回复收到。')
    ordinary = f.api.post(path, body, 200, 202)
    require(ordinary['message']['quote']['message_id'] == origin, '普通引用错误')
    f.reply(sid, ordinary['message_id'])
    require((pending() or {}).get('id') == q['id'], '普通引用误消待答')

    body = dict(session_id=sid, client_message_id=uid(), quoted_message_id=q['id'], message=marker)
    mid = f.api.post(path, body, 200, 202)['message_id']
    require(f.api.post(path, body, 200, 202)['message_id'] == mid, '丢响应重发未复用原答案')
    f.api.post(path, dict(body, client_message_id=uid()), 409)
    f.api.post(path, dict(body, quoted_message_id=origin), 409)

    def continued():
        rows = [c for c in f.cards(card['task_id']) if c.get('reply_to_card_id') == q['id']]
        require(len(rows) == 1 and rows[0]['message_id'] == mid and rows[0]['session_id'] == sid
                and rows[0]['status'] not in ('failed', 'canceled'), '续轮未唯一绑定原任务')
        return rows[0]['status'] == 'done'

    f.until(continued, '原任务未完成答复续轮')
    rows = f.messages(sid)
    require(sum(m['id'] == q['id'] and m.get('card_status') == 'confirmed' for m in rows) == 1
            and [m['id'] for m in rows if (m.get('quote') or {}).get('message_id') == q['id']] == [mid]
            and any(m['id'] == mid and m['role'] == 'user' and m['content'] == marker for m in rows)
            and sum(m['role'] == 'assistant' and m['status'] == 'sent' and marker in m['content']
                    and not m.get('quote') for m in rows) == 1, '原问题、引用、唯一正式答复或历史回放不符')


CASES = [('Q-1', model), ('Q-2', replay), ('Q-3', search), ('Q-4', replies)]
