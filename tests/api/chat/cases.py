"""Single short model sample, queue replay, and opt-in synthetic search."""
import re
from urllib.parse import urlsplit

from api.common import Blocked, external, require, uid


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


CASES = [('Q-1', model), ('Q-2', replay), ('Q-3', search)]
