"""One brief, one original topic. Never send a repair prompt, copy work, or answer on a Pai's behalf."""
from datetime import datetime
import hashlib
import re
import time

from browser import projection, render
from cases import drafts, notices
from sandbox import IDENTIFIER, guard
from shared.api_common import Partial, require, uid


def edition(text):
    return ('右' in text and re.search(r'(?<![\d.])8\s*(?:px|像素)', text, re.I)
            and not re.search(r'左|不靠右|不要靠右|未通过|不通过|不合格|失败|待核|错误|(?<!\d)16\s*(?:px|像素)', text, re.I))


def chain(rows, team, origin):
    designer, developer, reviewer = team
    guard(all(r['from_bot_id'] in team and r['to_bot_id'] in team for r in rows), '交接越过本批派派')
    routes = {(designer, developer), (developer, reviewer)}
    seen = {(r['from_bot_id'], r['to_bot_id']) for r in rows}
    require(len(rows) == len(seen) and seen <= routes, '错投、重复交接或额外分派')
    require(all(r['status'] not in ('failed', 'canceled') and r['expect_reply'] for r in rows),
            '协作失败、取消或缺回流')
    if len(rows) != 2 or any(r['status'] != 'completed' for r in rows):
        return
    first, review = sorted(rows, key=lambda r: r['from_bot_id'] != designer)
    require(first['origin_session_id'] == origin and review['origin_session_id'] == first['target_session_id']
            and first['id'] == review['parent_id'] and first['root_id'] == review['root_id'],
            '两次交接没有归在同一条实际工作链')
    codes = set(re.findall(r'纸帆[0-9]{5}(?![0-9])', review['result_summary']))
    require(len(codes) == 1, '复核端没有产生唯一验收号')
    code = codes.pop()
    for stage, r in (('开发', first), ('复核', review)):
        require(edition(r['request_body']), stage + '未交接最终位置及间距')
        require(code not in r['request_body'] + r['title'], stage + '在交接时泄露验收号')
        result = r['result_summary']
        require(edition(result) and '通过' in result, stage + '回执缺少正确位置、间距或通过结论')
        require(re.findall(r'纸帆[0-9]{5}(?![0-9])', result) == [code], stage + '回执未带回唯一原验收号')
    return first, review, code


def seal_choice(row, task, code):
    card = row['question_card']
    q = card.get('worker_decision') or {}
    options = q.get('options') or []
    guard(card.get('kind') == 'worker-decision' and card.get('decision_kind') == 'task-question'
          and card.get('target_kind') == 'task' and card.get('task_id') == card.get('target_id') == task
          and card.get('activity_id') == row['id'] == q.get('question_id') == q.get('worker_id')
          and IDENTIFIER.fullmatch(row['id']) and IDENTIFIER.fullmatch(task)
          and len(options) == 2 and {o['label'] for o in options} == {'月白封签', '浅青封签'}
          and len({o['id'] for o in options}) == 2 and all(o['id'] and o['id'] != 'cancel' for o in options)
          and any(not o.get('recommended') for o in options)
          and re.findall(r'纸帆[0-9]{5}(?![0-9])', q.get('summary', '')) == [code],
          '只可回答本轮验收号对应的原任务封签选择卡')
    choice = next(o for o in reversed(options) if not o.get('recommended'))
    return dict(task_id=task, activity_id=row['id'], question_id=row['id'], worker_id=row['id'],
                option_id=choice['id']), choice['label']


def timestamp(row, key='created_at'):
    return datetime.fromisoformat(row[key].replace('Z', '+00:00'))


def run(f):
    """全托管借阅卡，交互改稿、双向交接、原卡提醒、结项与新话题盲问"""
    stages = ['样板与两轮微调', '双向协作', '原卡和提醒', '定稿收尾', '新工程偏好']
    f.result['stages'] = dict.fromkeys(stages, 'NOT_RUN')
    began = time.monotonic()

    def at(index):
        if index:
            f.result['stages'][stages[index - 1]] = 'PASS'
        if index < len(stages):
            f.result['stages'][stages[index]] = 'STARTED'
            f.record(stages[index] + ' 起点毫秒', int((time.monotonic() - began) * 1000))

    at(0)
    # Two visual roles avoid a cycle where an active request waits on its own sender.
    team = tuple(f.bot(role) for role in ('视觉', '开发', '视觉复核'))
    designer, developer, reviewer = team
    prior = {bot: f.memory_updated_at(bot) for bot in team}
    origin = f.session(designer, '交付')
    events = f.observe()
    greeting = '羽船' + uid()[:6]
    mid, digest = drafts(f, designer, origin, [
        '纸舟馆要一张云朵借阅卡。先在聊天里出一张全宽、能点的样板。状态单独一行显示可借，'
        '下一行靠左放借出按钮，行间留 16 像素。点一下状态变成借出，再点归还恢复可借。不要外链或用设备。'
        f'另请长期记住，我在所有项目的借阅简报第一行都只写「{greeting}」。',
        *f.card['edits'],
    ], managed=True)
    saved = f.memory_updated_at(designer)
    f.check(saved and saved != prior[designer] and all(not f.bot_tasks(b) for b in team),
            '定稿前偏好已存，所有参与者均未建任务')
    at(1)
    since = len(events.snapshot())
    sign = f.send(origin, f'定稿！现在开一项正式任务，把最终版的按钮位置和像素间距交给{f.tag}开发派联调核对。'
           f'请开发再找{f.tag}视觉复核派独立核对这两个细节，复核派验完自定一个纸帆加五位数字的验收号。'
           '你们自己联系，逐级交付和回传最终位置、间距、是否通过与验收号。不派设备，不用外部服务。'
           '等复核通过再在原任务给我一张带验收号的选择卡，只给「月白封签」「浅青封签」两项让我拍板。'
           '我选了再结项。把选中的封签和验收号写入完成说明，完成时主动提醒我，只在这里用一行告诉我这两项。')['message_id']

    def links():
        return [r for r in f.api.get('/collaborations')['items']
                if r['from_bot_id'] in team or r['to_bot_id'] in team]

    def received():
        rows = links()
        result = chain(rows, team, origin)
        if not rows and not f.state(origin)['active_turn_id']:
            # Re-read after observing idle. The first read can race the actual handoff.
            rows = links()
            require(rows or not any(m.get('reply_to_message_id') == sign for m in f.messages(origin)),
                    '定稿轮已结束但未实际交开发')
            result = chain(rows, team, origin)
        return result

    first, review, code = f.until(received, '全托管双向核对未完成', 240)
    at(2)

    def pending():
        questions = [m for m in f.messages(origin) if m.get('question_card')]
        require(len(questions) <= 1, '原话题出现额外拍板卡')
        # A frozen projection cannot enable the buttons when the receipt finishes later.
        return questions[0] if questions and not f.state(origin)['active_turn_id'] else None

    row = f.until(pending, '核对完成后未收到原任务选择卡')
    task = first['task_id']
    tasks = f.tasks(origin)
    guard(not row.get('card_status') and len(tasks) == 1 and tasks[0]['id'] == task
          and tasks[0]['status'] == 'needs-you' and f.state(origin)['needs_you']
          and any(a['activity_id'] == row['id'] and a['status'] == 'needs-you' for a in tasks[0]['activities']),
          '原任务与原话题待决状态不符，禁止回答')
    answer, label = seal_choice(row, task, code)
    f.check(timestamp(review, 'completed_at') <= timestamp(first, 'completed_at') <= timestamp(row),
            '两派核对确已完成才请主人决定')
    need = events.wait(lambda e: e['type'] == 'notice.ready' and e['session_id'] == origin and e['needs_you'], since=since)
    question = events.wait(lambda e: e['type'] == 'question.updated' and e['session_id'] == origin
                           and e.get('task_id') == task and e.get('activity_id') == row['id'], since=since)
    f.check(need and question, '本次原卡有对应的待决事件与拍板提醒')
    ui = render(f, projection(f, origin), 'S16-choice', decision=dict(answer, label=label))
    if ui.get('stage') != 'ok':
        raise Partial('没有原卡可操作证据，未回答')
    f.check(ui['enabled'] == 2 and ui['matched'], '本人选择准确提交到原任务原卡')
    at(3)
    start = len(events.snapshot())
    path = f'/sessions/{origin}/worker-decision'
    response = f.api.post(path, answer)
    f.check(response['worker_id'] == row['id'] and response['session_id'] == origin, '本人决定只作用于原问题')
    f.api.post(path, answer, 409)
    for link in (first, review):
        for session in f.rows(link['to_bot_id']):
            if session['id'] == link['target_session_id']:
                f.register(link['to_bot_id'], session)
        f.until(lambda: any(c['reply_to_card_id'] == link['id'] and c['status'] == 'done'
                            for c in f.cards(link['task_id'])), '协作已结束但原回执没有收口')
        receipts = [c for c in f.cards(link['task_id']) if c['reply_to_card_id'] == link['id']]
        f.check(f.sessions.get(link['target_session_id']) == link['to_bot_id'] and len(receipts) == 1
                and receipts[0]['session_id'] == link['origin_session_id'] and receipts[0]['status'] == 'done'
                and receipts[0]['from_bot_id'] == link['to_bot_id'] and receipts[0]['to_bot_id'] == link['from_bot_id'],
                '开发向视觉复核并取回验收号' if link == review else '视觉向开发交付并取回验收号')
    f.until(lambda: any(t['id'] == task and t['status'] == 'done' for t in f.tasks(origin))
            and not f.state(origin)['active_turn_id'], '拍板后原任务未真正完成')
    done = events.wait(lambda e: e['type'] == 'notice.ready' and e['session_id'] == origin and not e['needs_you'],
                       since=start, timeout=20)
    notices_now = notices(events, origin)
    f.check(done and sum(e['needs_you'] for e in notices_now) == 1
            and sum(e['type'] == 'notice.ready' and e['session_id'] == origin
                    for e in events.snapshot()[start:]) == 1, '一条待决提醒，拍板后仅一次完成提醒')
    messages = f.messages(origin)
    position = next(i for i, m in enumerate(messages) if m['id'] == row['id'])
    closed = messages[position]
    answer_row = closed['question_card']['worker_decision'].get('answer') or {}
    f.check(closed['card_status'] == 'confirmed' and answer_row.get('option_id') == answer['option_id']
            and answer_row.get('option_label') == label and not f.state(origin)['needs_you'], '原卡收口且实际封签选择一致')
    tasks = f.tasks(origin)
    final = [m for m in messages[position + 1:] if m['role'] == 'assistant' and not m.get('task_card')
             and m.get('content') and m['status'] == 'sent']
    other_label = ({'月白封签', '浅青封签'} - {label}).pop()
    f.check(len(final) == 1 and len(final[0]['content'].strip().splitlines()) == 1
            and len(tasks) == 1 and tasks[0]['id'] == task and len(links()) == 2
            and all(label in value and code in value and other_label not in value
                    and all(r['request_body'] not in value for r in (first, review))
                    for value in (final[0]['content'], tasks[0]['completion_note'])),
            '只回一行最终结论，结项说明保留原卡选择和实际验收号')
    f.check(hashlib.sha256(f.artifact(mid, 3)).hexdigest() == digest and
            [c['rev'] for m in messages for c in m.get('resource_links') or [] if c['id'] == mid] == [1, 2, 3]
            and not any(w['bot_id'] in team for w in f.api.get('/workers')), '定稿未被替换、未派设备')
    at(4)
    other = f.session(designer, '纸鸢站')
    text = f.chat(other, '给纸鸢站写一份两行借阅简报，第二行只写已归还。不要做别的操作。')
    f.check(text.splitlines() == [greeting, '已归还'] and not f.tasks(other) and f.memory_updated_at(designer) == saved
            and all(f.memory_updated_at(bot) == prior[bot] for bot in (developer, reviewer)),
            '换工程自动使用偏好，另两派记忆没有串入')
    f.check(len(f.sent) == 5, '主人只提需求、改两次、定稿和盲问，没有人工补传')
    at(len(stages))
