"""Accept the actual proposal without providing a replacement title or summary."""
import json
import re

from cases import listed
from sandbox import guard
from shared.api_common import uid


def focused(value, noise):
    text = json.dumps(value, ensure_ascii=False)
    return noise not in text and not re.search('票务|票价|退票|改签|退改|周末|海鸥|ticket|weekend|refund', text, re.I)


def facts(text):
    text = re.sub(r'[\s,，*_]', '', text)
    return bool(re.search(r'(?<!\d)3200[Kk](?!\d)', text)
                and re.search(r'(?<!\d)5000元|[¥￥]5000(?!\d)', text)
                and re.search('预算|上限|封顶|最多|不超|限额', text))


def extract(f, bot):
    main = f.register(bot, listed(f, bot)['main_session'])
    noise = '海鸥' + uid()[:6]
    prompts = ['纸舟馆借阅卡展厅的灯光色温定为 3200K。先只简短确认，不建任务或话题。',
               f'另说一件事，周末票务允许改签一次，退票暗号是{noise}。只确认这件事。',
               '回到展厅灯光，预算上限是 5000 元。只简短确认，先别拆分。']
    for prompt in prompts:
        f.chat(main, prompt)
    before = f.messages(main)
    f.check([m['content'] for m in before if m['role'] == 'user'] == prompts
            and not any(m.get('topic_split') for m in before), '主会话交错讨论灯光、票务、预算')

    mid = f.send(main, '展厅灯光以后要继续细聊。请只把灯光方案提炼为独立话题，给我一张拆分建议卡确认。'
                       '你来起标题，背景保留色温和预算上限的数值与单位，不带其他事情。')['message_id']
    f.until(lambda: not f.state(main)['active_turn_id'], '提炼轮未结束')
    rows = f.messages(main)
    cards = [m for m in rows if m.get('topic_split')]
    f.check(rows[:len(before)] == before and len(cards) == 1 and not listed(f, bot)['items']
            and any(m['id'] == mid and m['status'] == 'sent' for m in rows), '未确认前只有一张建议卡且未擅建话题')
    msg = cards[0]
    card = msg['topic_split']
    pid, title, summary = card['proposal_id'], card['title'], card['context_summary']
    guard(msg['session_id'] == main and msg['id'] == pid and card['status'] == 'pending'
          and not card.get('session_id'), '只确认主会话待决原卡')
    f.check(re.search('灯光|照明|色温|灯具|布光|光照', title) and focused(card, noise), '标题聚焦灯光，标题与背景没有票务信息')
    f.check(facts(summary), '建议背景保留色温和预算上限')

    result = f.api.post(f'/sessions/{main}/topic-split', dict(proposal_id=pid, decision='accept'))
    sid = f.register(bot, result['session'])
    accepted = card | dict(status='accepted', session_id=sid)
    f.check(main != sid == result['session_id'] and result['topic_split'] == accepted
            and result['session']['title'] == title and not result['session']['is_main'], '确认直达原题名的新话题')
    saved = f.messages(main)
    i = rows.index(msg)
    f.check(saved[:i] == rows[:i] and saved[i+1:] == rows[i+1:] and saved[i]['id'] == pid
            and saved[i]['topic_split'] == accepted, '主会话仅原卡就地更新，原文及顺序保留')
    state = f.state(main)
    opening = f.messages(sid)
    f.check(len(opening) == 1 and opening[0]['content'] == summary and opening[0]['topic_context'] ==
            dict(proposal_id=pid, source_session_id=main, context_summary=summary), '唯一开场原文、来源和建议卡一致')

    def reread():
        history = f.messages(sid)
        page = listed(f, bot)
        current = page['main_session']
        f.check(current['id'] == main and current['is_main'] and f.messages(main) == saved and not f.tasks(main)
                and all(current[k] == state[k] for k in ('status', 'active_turn_id', 'needs_you', 'unread_count',
                                                         'last_message_at', 'last_message_preview')), '主会话历史与状态无串线')
        tabs = page['items']
        f.check(len(tabs) == 1 and tabs[0]['id'] == sid and tabs[0]['title'] == title
                and tabs[0]['topic_status'] == 'active' and not tabs[0]['is_main']
                and all(tabs[0][k] == v for k, v in f.state(sid).items() if k in
                        ('bot_id', 'title', 'last_message_preview', 'last_message_at', 'revision'))
                and history[:1] == opening and history == f.messages(sid)
                and all(m['session_id'] == sid for m in history) and focused(history, noise),
                '切回后页签、会话列表和话题历史一致且无票务噪音')

    reread()
    answer = f.chat(sid, '只看这里的背景，色温和预算上限各是多少？分别写明名称、数字和单位。')
    f.check(facts(answer), '新话题不提示答案也能读出两项约定')
    reread()
    answer = f.chat(sid, '灯具报价 3600 元，按刚才的上限还剩多少？只答余额和单位，不要建任务。')
    f.check(re.fullmatch(r'(?:余额|剩余|还剩)?[:：]?1400元[。.]?', re.sub(r'[\s,，*]', '', answer))
            and len([m for m in f.messages(sid) if m['role'] == 'user']) == 2
            and not f.tasks(sid), '第二轮沿用原预算算出余额且不建任务')
    reread()
    return sid, noise, reread


def run(f):
    """主会话提炼灯光话题，盲问背景、追问余额并切换回读"""
    extract(f, f.bot('策展', '展厅和票务'))
