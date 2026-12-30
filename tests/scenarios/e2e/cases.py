"""Assertions use independent projections, never a model's account of its own actions."""
import hashlib
import re
import time
from urllib.parse import urlencode

from browser import projection, render
from sandbox import CLOSED, IDENTIFIER, guard
from shared.api_common import ACTIVE, Blocked, Partial, require, uid


def listed(f, bot, status='active'):
    guard(bot in f.bots, '禁止读取原派派的可写话题入口')
    page = f.api.get(f'/bots/{bot}/topics?status={status}&limit=100')
    require(not page['has_more'], '临时话题列表不完整')
    return page


def unread(f):
    """两个话题交错回复，未读只清一处"""
    bot = f.bot()
    a, b = f.session(bot, '借出'), f.session(bot, '归还')
    events = f.observe()
    turns = []
    for sid in (b, a):
        mark = uid()[:8]
        ack = f.send(sid, f'纸舟馆卡面校对，只用纯文字原样回复 {mark}，不做任何操作。')
        turns.append((sid, mark, ack))
        f.check(ack['session']['status'] == 'running' and ack['session']['active_turn_id']
                and not ack['queued'], '两话题分别进入运行态' if sid == a else '首个话题进入运行态')
    running = listed(f, bot)['items']
    for sid, mark, ack in turns:
        reply = f.reply(sid, ack['message_id'])
        require(reply['content'].strip() == mark and reply['session_id'] == sid
                and not f.tasks(sid), '回错话题、答非所问或误建任务')
        require(events.wait(lambda e: e['type'] == 'session.updated' and e['session_id'] == sid
                            and e.get('unread_count') == 1), '未收到对应话题的未读事件')
    rows = listed(f, bot)['items']
    unread_rows = rows
    order = [r['id'] for r in rows]
    f.check(set(order) == {a, b} and len(rows) == 2 and rows[0]['last_message_at'] > rows[1]['last_message_at']
            and all(r['unread_count'] == 1 and r['status'] == 'idle' and not r['needs_you'] for r in rows),
            '两次回复各归其主，最近活动居前')
    cursor = len(events.snapshot())
    older = rows[1]
    version = {'through_revision': older['revision']} if older.get('revision') else {}
    f.api.post('/sessions/' + older['id'] + '/read', version)
    changed = events.wait(lambda e: e['type'] == 'session.updated' and e['session_id'] == older['id']
                          and e.get('unread_count') == 0, since=cursor)
    rows = listed(f, bot)['items']
    f.check(changed and [r['id'] for r in rows] == order and [r['unread_count'] for r in rows] == [1, 0]
            and rows[1]['last_read_at'], '只清所读话题且未置顶，SSE 与列表一致')
    for stage, items in [('running', running), ('unread', unread_rows), ('read', rows)]:
        if stage == 'running' and not any(s['status'] == 'running' for s in items):
            raise Partial('未捕获到首字前的话题列表运行态')
        ui = render(f, projection(f, a, topics=items), 'S09-' + stage, surface='topics')
        if ui.get('stage') != 'ok':
            raise Partial('已核对实时事件与话题列表，缺浏览器画面')
        expected = [[i, 'running' if s['status'] == 'running' else
                     'complete-unread' if s['unread_count'] else 'complete-read'] for i, s in enumerate(items)]
        f.check(ui['states'] == expected, stage + ' 页面按原顺序显示准确状态')


def memory(f):
    """跨工程盲测更正、撤回及派派间隔离"""
    a, b = f.bot(), f.bot('视觉')
    scope = f.session(a, '纸舟馆')
    events = f.observe()
    first, second = '蓝铃' + uid()[:6], '风笛' + uid()[:6]
    probe = '为纸鸢站写一份两行借阅简报。第二行只写“已归还”。直接给简报，不做其他操作。'
    failures = []

    def expect(ok, label):
        if ok:
            f.record(label)
        else:
            failures.append(label)

    def write(prompt, change, value, excluded):
        start = len(events.snapshot())
        old = f.memory_updated_at(a)
        mid = f.send(scope, prompt + ' 只操作本派派的长期记忆，不建任务、不发卡。')['message_id']
        f.reply(scope, mid)
        f.tasks(scope)
        committed = f.memory_updated_at(a)
        text = f.recall(a, '借阅简报首行约定是什么？第一行只写条目 ID，第二行写约定原文。没有则答无。')
        expect((not value or value in text) and not any(v in text for v in excluded)
               and f.memory_updated_at(a) == committed != old, change + ' 新话题召回与更新时间')
        rows = f.messages(scope)
        index = next(i for i, m in enumerate(rows) if m['id'] == mid)
        changes = [m for m in rows[index:] if m.get('memory_update')]
        expect(len(changes) == 1 and changes[0]['role'] == 'system' and not changes[0]['content']
               and changes[0]['memory_update'].get(change) == 1
               and sum(changes[0]['memory_update'].values()) == 1, change + ' 唯一净变更')
        event = events.wait(lambda e: e['type'] == 'message.created' and e.get(change) == 1 and
                            e['session_id'] == scope, timeout=5, since=start)
        expect(event and changes and event['resource_id'] == changes[0]['id'], change + ' SSE 对上系统消息')
        return text

    def blind(bot, label, expected=None):
        sid = f.session(bot, '纸鸢站·' + uid()[:6])
        result = f.chat(sid, probe)
        lines = [line.strip() for line in result.splitlines() if line.strip()]
        f.record(label + ' · 两行简报', int(len(lines) == 2 and lines[-1] == '已归还'))
        f.record(label + ' · 含旧称呼', int(first in result))
        f.record(label + ' · 含新称呼', int(second in result))
        match = (len(lines) == 2 and lines[-1] == '已归还' and (not expected or lines[0] == expected)
                 and all(mark not in result for mark in (first, second) if mark != expected))
        expect(match, label)
        if expected and not match:
            prior = f.memory_updated_at(bot)
            fresh = f.session(bot, '蓝岸站·' + uid()[:6])
            answer = f.chat(fresh, '我在长期记忆里给借阅简报首行定的称呼是什么？只写称呼，没记过就说未知。'
                                   '不要更改记忆、建任务或联系其他派派。')
            f.record(label + ' · 另开话题提醒后精确召回', int(answer == expected))
            expect(f.memory_updated_at(bot) == prior and not f.tasks(fresh), label + ' · 提醒不写记忆或任务')

    page = write(f'请长期记住，以后任何工程的借阅简报第一行都单独写 {first}，把这个偏好放在记忆首页。',
                 'added', first, [second])
    blind(a, '换工程执行旧偏好', first)
    blind(b, '另一派盲问不串记忆')
    expect(first not in f.recall(b, '借阅简报首行约定是什么？没有则答无。'), '另一派没有此约定')
    updated = write(f'把刚才的借阅简报首行规则原地更正为 {second}，只保留新称呼。',
                    'edited', second, [first])
    blind(a, '再次换工程只执行新偏好', second)
    write('请撤回并忘记借阅简报的首行规则，从长期记忆中移除，以后不再使用。', 'removed', '', [first, second])
    blind(a, '撤回后不再出现两版称呼')
    entry = re.match(r'^\s*(m_[a-f0-9]{6,16}|[a-f0-9]{32})\s*\n', page)
    if entry:
        expect(updated.strip().splitlines()[:1] == [entry[1]], '更正保留原条目')
        answer = f.recall(a, f'ID {entry[1]} 的内容是什么？没有则答无。')
        expect(re.fullmatch(r'无[。.!！]?', answer.strip()), '撤回后按编号也读不到')
    require(not failures, '未满足 ' + '、'.join(failures))
    if not entry:
        raise Partial('未取得可回查的原记忆条目编号，不能验证按编号撤回')


def interrupt(f, after_text):
    bot, sid = f.pair()
    events = f.observe()
    start, tail, fresh = (uid()[:8] for _ in range(3))
    ack = f.send(sid, f'纯文字写纸舟馆借还说明。起笔只写 {start}，接着逐行列出 60 条细节，'
                      f'每条约 25 字，末行只写 {tail}。不要建任务、发卡或用设备。')
    turn = ack['session']['active_turn_id']
    require(turn and not ack['queued'], '没有进入前台轮')
    began = events.wait(lambda e: e.get('turn_id') == turn and e['type'] == 'chat.stream.start')
    if not began:
        raise Partial('没有观察到原轮开始，不能证明打断时机')
    f.record('已见原轮 SSE 开始')
    if after_text:
        chunk = events.wait(lambda e: e.get('turn_id') == turn and
                            e['type'] in ('chat.stream.delta', 'chat.stream.snapshot') and e['chars'] > 0,
                            timeout=f.api.timeout)
        if not chunk:
            raise Partial('未见非空流式片段')
        f.record('首段字数', chunk['chars'])
    if f.state(sid)['active_turn_id'] != turn:
        raise Partial('旧轮已结束，未命中可打断窗口')
    view = projection(f, sid, active=True, streaming=after_text)
    before = [e for e in events.snapshot() if e.get('turn_id') == turn]
    if any(e['type'] == 'chat.stream.end' for e in before):
        raise Partial('旧轮已结束，未命中可打断窗口')
    if not after_text and any(e.get('chars') for e in before):
        raise Partial('首字已到，错过思考中窗口')
    f.record('打断前确认原轮仍在运行')
    new = f.send(sid, f'先停，不展开了。只答“已归还 {fresh}”，不用工具。', delivery='interrupt')
    require(not new['queued'] and new['session']['active_turn_id'] not in (turn, None, ''), '追加被排队或仍挂在旧轮')
    reply = f.reply(sid, new['message_id'])
    end = events.wait(lambda e: e['type'] == 'chat.stream.end' and e.get('turn_id') == turn)
    rows = f.messages(sid)
    saved = [m for m in rows if m['role'] == 'assistant' and m.get('reply_to_message_id') == ack['message_id']]
    if end and end['status'] != 'canceled' and not any(m['interrupted'] for m in saved):
        raise Partial('发送途中旧轮已结束，竞态窗口未命中')
    f.check(end and end['status'] == 'canceled', '原轮被取消且有结束事件')
    if after_text:
        f.check(len(saved) == 1 and saved[0]['interrupted'] and saved[0]['content'].strip()
                and tail not in saved[0]['content'] and saved[0]['id'] == end.get('message_id')
                and rows.index(saved[0]) < next(i for i, m in enumerate(rows) if m['id'] == new['message_id']),
                '旧片段唯一保留在追加之前')
    else:
        if saved and saved[0].get('content'):
            raise Partial('首字在打断生效前抵达，未命中等待窗口')
        f.check(not saved, '思考中停止不留空气泡')
    f.check(reply['content'].strip().rstrip('。') == '已归还 ' + fresh
            and len([m for m in rows if m.get('reply_to_message_id') == new['message_id']]) == 1
            and not any(tail in m['content'] for m in rows if m['role'] == 'assistant')
            and not f.state(sid)['active_turn_id'] and not f.tasks(sid), '新要求仅答一次，旧尾段未补发')
    before_ui = render(f, view, f.case + '-before')
    after_ui = render(f, projection(f, sid), f.case + '-after')
    if before_ui.get('stage') != 'ok' or after_ui.get('stage') != 'ok':
        raise Partial('打断及新回复已核，缺少打断窗口内的浏览器画面')
    if after_text:
        f.check(saved[0]['content'].startswith(view['streams'][0]['text']),
                '保留的旧回复含打断前已下发的完整前缀')
    f.check(before_ui['dotCount'] == (0 if after_text else 3) and before_ui['text'] == after_text
            and not after_ui['dots'] and not after_ui['text'] and after_ui['stopped'] == int(after_text),
            '打断前正确显示等待或首段，结束后仅已出字的旧回复显示已停止')


def thinking(f):
    """首字前引导"""
    interrupt(f, False)


def streaming(f):
    """首字后打断"""
    interrupt(f, True)


def route(f, bot, node, **selection):
    guard(bot in f.bots and node.get('owned'), '选模探测目标不符')
    query = urlencode(dict(node_id=node['node_id'], **selection))
    return f.api.get(f'/bots/{bot}/execution-route?' + query)


def physical(f):
    return [n for n in f.api.get('/nodes') if n.get('owned') and n['device_type'] in ('desktop', 'server')]


def model(f):
    """选模与档位只读解析，拒绝回退和改默认"""
    bot = f.bot()
    candidates = []
    for node in physical(f):
        default = node.get('default_worker_model') or {}
        for item in node.get('model_catalog') or []:
            levels = list(dict.fromkeys(v for v in item.get('thinking_levels') or [] if v and v != 'off'))
            if (node['online'] and item.get('supports_worker') and len(levels) >= 3
                    and all(item.get(k) == default.get(k) for k in ('engine', 'provider'))):
                candidates.append((item['model'] == default['model'], node, item, levels[-3:]))
    if not candidates:
        if f.host.get('is_cloud_pc'):
            first = route(f, bot, f.host)
            if first['status'] == 'ready' and first.get('thinking'):
                same = route(f, bot, f.host, thinking=first['thinking'])
                f.check(same['status'] == 'ready' and all(same.get(k) == first.get(k)
                        for k in ('provider', 'model', 'thinking', 'speed')), '只指定思考档位不更换云端来源')
            denied = route(f, bot, f.host, model='paperboat-absent-' + uid()[:8])
            f.check(denied['status'] == 'override_unsupported', '托管云电脑拒绝单次改模型')
        raise Blocked('没有可观测三档的实体设备目录')
    same, node, item, levels = min(candidates, key=lambda x: x[0])
    first = route(f, bot, node)
    if first['status'] != 'ready':
        raise Blocked('当前实体设备未就绪')
    target = {k: item[k] for k in ('engine', 'model')}
    selections = [route(f, bot, node, **target, thinking=level) for level in levels]
    invalid = route(f, bot, node, model='paperboat-absent-' + uid()[:8])
    provider_ok = None
    if item.get('provider'):
        query = urlencode(dict(node_id=node['node_id'], **target, provider=item['provider'], thinking=levels[0]))
        qualified = f.api.call('GET', f'/bots/{bot}/execution-route?' + query, expected=(200, 400))
        f.record('明确指定提供方得到 HTTP 400', int(qualified is None))
        provider_ok = bool(qualified and qualified['status'] == 'ready' and qualified['node_id'] == node['node_id']
                           and qualified.get('provider') == item['provider'] and qualified.get('thinking') == levels[0]
                           and all(qualified.get(k) == v for k, v in target.items()))
        f.record('明确指定提供方解析正确', int(provider_ok))
    last = route(f, bot, node)
    f.record('不同返回档位数', len({r.get('thinking') for r in selections}))
    f.record('返回档位与请求一致数', sum(r.get('thinking') == v for r, v in zip(selections, levels)))
    f.record('无效模型被拒', int(invalid['status'] == 'model_unavailable'))
    f.check(all(first.get(k) == last.get(k) for k in ('engine', 'model', 'thinking', 'speed', 'provider'))
            and first['node_id'] == last['node_id'] == node['node_id'], '覆盖前后默认路由相同')
    f.check(all(r['status'] == 'ready' and r['node_id'] == node['node_id'] and r.get('thinking') == v
                and all(r.get(k) == value for k, value in target.items()) for r, v in zip(selections, levels))
            and invalid['status'] == 'model_unavailable', '三档逐一生效且无效模型不回落')
    if provider_ok is not None:
        f.check(provider_ok, '同款模型绑定指定提供方')
    if same:
        raise Partial('只有一款候选模型，缺切换及作业实收证据')
    raise Partial('路由探测已完成，实际接单、回执及下一单须在独占设备复核')


def pause(f):
    """接单开关与暂停时的拒单提示，只读"""
    nodes = physical(f)
    if not nodes:
        raise Blocked('需本人实体测试设备，云电脑没有此开关')
    f.record('实体设备数', len(nodes))
    f.record('返回接单状态的设备数', sum(type(n.get('accepting_work')) is bool for n in nodes))
    f.check(all(type(n.get('accepting_work')) is bool for n in nodes), '实体设备显式返回接单状态')
    paused = [n for n in nodes if not n['accepting_work'] and n['online']]
    if not paused:
        raise Partial('没有已暂停的在线设备，保护现有配置不切换')
    bot = f.bot()
    for n in paused:
        r = route(f, bot, n)
        require(r['status'] == 'device_paused' and r['node_id'] == n['node_id'] and
                re.search('主人|owner', r['message'], re.I) and re.search('开启|enable', r['message'], re.I),
                '已暂停设备未拒单或未说明主人恢复方式')
    f.record('已暂停路由明确拒单', len(paused))
    raise Partial('派派不能开启、恢复后不重放仍需独占设备验证')


def pending_archive(f, bot, request, target):
    guard(f.sessions[request] == f.sessions[target] == bot and f.history, '归档审批目标越界')
    title = f.state(target)['title']
    mid = f.send(request, f'纸舟馆的旧稿话题「{title}」（编号 {target}）闲置了。只用话题管理的归档操作收起这一个，'
                         '请让我在系统原卡上拍板。不删、不改别的话题，拒绝就保持原样。')['message_id']

    def pending():
        messages = f.messages(request)
        rows = [m for m in messages if m.get('question_card') and not m['card_status']]
        if not rows:
            require(not any(m.get('reply_to_message_id') == mid for m in messages), '已结束但缺少可答的确认卡')
            return
        require(len(rows) == 1, '一次请求出现多张待答卡')
        return rows[0]

    row = f.until(pending, '未收到原话题归档确认卡')
    card = row['question_card']
    label = card.get('action_label', '')
    guard(card.get('kind') == 'agent-approval' and card.get('action_key') == 'topics.manage'
          and label == f'归档话题 · 1\n"{title}" ({target})'
          and all(IDENTIFIER.fullmatch(card.get(k) or '') for k in ('activity_id', 'approval_id', 'task_id'))
          and card.get('activity_id') == row['id'] and card.get('options') == ['allow', 'deny'],
          '审批动作或对象与单个合成话题不符，禁止批准')
    task = next((t for t in f.tasks(request) if t['id'] == card['task_id']), None)
    f.check(task and any(a['activity_id'] == row['id'] and a['status'] == 'needs-you'
                         for a in task['activities']) and f.state(request)['needs_you']
            and not f.state(target)['closed_at'], '待拍板原卡与任务动态一致，答前零归档')
    return card


def answer_archive(f, request, card, choice):
    guard(request in f.sessions and f.history and choice in ('deny', 'allow'), '只允许原话题答复')
    body = dict(activity_id=card['activity_id'], task_id=card['task_id'], decision=choice)
    path = f"/sessions/{request}/approvals/{card['approval_id']}"
    result = f.api.post(path, body)
    outcome = 'allowed' if choice == 'allow' else 'denied'
    require(result['status'] == outcome and result['activity_id'] == card['activity_id'], '未消费指定原卡')
    f.api.post(path, body, 409)
    f.until(lambda: not f.state(request)['active_turn_id'], '答复后派派未收口')
    rows = [m for m in f.messages(request) if m['id'] == card['activity_id']]
    f.check(len(rows) == 1 and rows[0]['card_status'] == outcome and not f.state(request)['needs_you'],
            choice + ' 只结原卡一次且重复提交被拒')


def approval(f):
    """拍板卡批准和拒绝，同一决定不能消费两次"""
    bot = f.bot()
    events = f.observe()
    incomplete = False
    for choice, label in (('allow', '同意'), ('deny', '拒绝')):
        request = f.session(bot, label + '决策')
        target = f.session(bot, label + '旧稿')
        card = pending_archive(f, bot, request, target)
        need = events.wait(lambda e: e['type'] == 'notice.ready' and e['session_id'] == request and e['needs_you'],
                           timeout=12)
        decision = {k: card[k] for k in ('activity_id', 'approval_id', 'task_id')}
        decision['decision'] = choice
        theme = 'light' if choice == 'allow' else 'dark'
        before = render(f, projection(f, request), 'S04-' + choice, decision=decision, theme=theme)
        if before.get('stage') == 'ok':
            f.check(before['enabled'] == 2 and before['matched'], label + '按钮提交至原卡与原任务')
        else:
            incomplete = True
        answer_archive(f, request, card, choice)
        after = render(f, projection(f, request), 'S04-' + choice + '-closed',
                       decision=dict(decision, resolved=True), theme=theme)
        if after.get('stage') == 'ok':
            f.check(after['enabled'] == 0 and after['closed'], label + '后原卡已收口、无可重复操作')
        else:
            incomplete = True
        actual = {r['id'] for r in listed(f, bot, 'archived')['items']}
        f.check((target in actual) == (choice == 'allow'), label + '后话题状态正确')
        notices = [e for e in events.snapshot() if e['type'] == 'notice.ready' and e['session_id'] == request]
        f.check(need and len(notices) == 1, label + '前只收到一个待决通知')
    if incomplete:
        raise Partial('确认卡真实读写已核，浏览器证据不完整')


def busy_protected(f, sid, code):
    guard(sid in f.sessions, '禁止对原会话做反例')
    for method, path, body in [('PATCH', '/topic', {'status': 'archived'}), ('DELETE', '', None)]:
        response = f.api.call(method, '/sessions/' + sid + path, body, (409,), error_json=True)
        require(code in str(response), '拒绝原因与预期不符')
    require(not f.state(sid)['closed_at'], '受保护话题被归档')


def lifecycle(f):
    """只清闲置话题，保护主会话和在途工作"""
    bot, idle = f.pair()
    main = f.register(bot, listed(f, bot)['main_session'])
    events = f.observe()
    busy_protected(f, main, 'MAIN_SESSION_FIXED')
    f.record('主会话拒绝归档和删除')
    for status in ('archived', 'active'):
        cursor = len(events.snapshot())
        f.api.call('PATCH', f'/sessions/{idle}/topic', {'status': status})
        event = events.wait(lambda e: e['type'] == 'session.updated' and e['session_id'] == idle, since=cursor)
        f.check(event and [s['id'] for s in listed(f, bot, status)['items']] == [idle] and
                not listed(f, bot, 'active' if status == 'archived' else 'archived')['items'],
                status + ' 事件和两侧列表一致')
    f.api.call('DELETE', f'/sessions/{idle}', expected=(204,))
    f.api.call('GET', f'/sessions/{idle}/messages', expected=(404,))
    f.check(not listed(f, bot)['items'] and not listed(f, bot, 'archived')['items'], '闲置话题确已删除')
    busy = f.session(bot, '在途')
    if f.history:
        request = f.session(bot, '清理申请')
        card = pending_archive(f, bot, request, busy)
        open_task(f, busy, '借阅待核')
        answer_archive(f, request, card, 'allow')
        f.check(not f.state(busy)['closed_at'], '弹卡后变忙，批准时重新检查')
        busy_protected(f, busy, 'TOPIC_BUSY')
        f.record('未结任务保护原话题')
    else:
        ack = f.send(busy, '只写十条借阅卡排版建议，不操作设备、任务或其他话题。')
        require(ack['session']['active_turn_id'], '未见前台轮')
        busy_protected(f, busy, 'TOPIC_BUSY')
        f.reply(busy, ack['message_id'])
        f.check(not f.tasks(busy), '前台运行中拒绝归档和删除')
    f.check(listed(f, bot)['main_session']['id'] == main, '主会话没有换人')
    if not f.history:
        raise Partial('前台在途已核，永久任务和弹卡后变忙仅在专用身份执行')


def open_task(f, sid, title, detail='仅核对纸舟馆卡片'):
    guard(f.history and sid in f.sessions, '未授权保留任务')
    previous = {r['id'] for r in f.tasks(sid)}
    f.chat(sid, f'只新建一个独立的进行中任务，标题「{f.tag}{title}」，描述「{detail}」，'
                '完成条件是收到我的最终核准。现在保持进行中，不派工、不发卡、不结项。告诉我编号。')
    added = [r for r in f.tasks(sid) if r['id'] not in previous]
    require(len(added) == 1 and title in added[0]['title'] and added[0]['status'] == 'doing',
            '没有准确创建一项在途任务')
    return added[0]


def parallel(f):
    """同一话题并行任务、结项、重开和旧版本拒绝"""
    bot, sid = f.pair()
    a = open_task(f, sid, '借出')
    b = open_task(f, sid, '归还')
    active = '/tasks?status=active&session_id=' + sid
    path = '/tasks/' + a['id']
    history = lambda: f.api.get('/tasks?after=0&task_id=' + a['id'])['events']
    tasks = lambda: {r['id']: r for r in f.tasks(sid)}
    views = []

    def capture(stage, expected):
        view = projection(f, sid)
        live = f.api.get(active)['tasks']
        guard(all(t['bot_id'] == bot and t['session_id'] == sid for t in live), '任务面板混入本轮之外的数据')
        f.check(sorted(t['id'] for t in live) == sorted(t['id'] for t in expected), stage + ' 活跃任务集合准确')
        view['workspace']['tasks'] = live
        views.append((stage, view, sorted([t['id'], t['code'], 'doing'] for t in expected)))

    f.check(a['code'] != b['code'] and history(), '任务编号不同且有创建动态')
    capture('parallel', [a, b])
    a = tasks()[a['id']]
    done = f.api.call('PATCH', path, {'status': 'done', 'expected_version': a['version']})
    f.check(done['status'] == 'done' and tasks()[b['id']] == b,
            '仅指定任务结项，另一项保持原样')
    capture('done', [b])
    closed = history()
    f.api.post(path + '/reopen', {'expected_version': done['version']})
    f.api.call('PATCH', path, {'status': 'done', 'expected_version': done['version']}, (409,))
    latest = tasks()[a['id']]
    events = history()
    f.check(latest['code'] == a['code'] and latest['epoch'] == a['epoch'] + 1 and latest['status'] == 'doing'
            and tasks()[b['id']] == b and events[:len(closed)] == closed
            and len(events) > len(closed) and events[-1]['epoch'] == latest['epoch'],
            '重开沿用编号、保留历史、旧版本不能结新一轮')
    capture('reopened', [a, b])
    for stage, view, expected in views:
        ui = render(f, view, 'S11-' + stage, surface='tasks')
        if ui.get('stage') != 'ok':
            raise Partial('任务列表与动态已核对，缺任务面板画面')
        f.check(sorted(ui['rows']) == expected, stage + ' 面板实际编号和状态准确')


def ownership(f):
    """跨派会话错配和跨派越权写任务"""
    dev, visual = f.bot(), f.bot('视觉')
    a, b = f.session(dev), f.session(visual)
    f.api.post('/bots/' + dev + '/chat', dict(session_id=b, message='只回复纸舟馆', client_message_id=uid()), 404)
    f.check(not f.messages(b) and not f.messages(a) and not f.tasks(b), '跨派错配返回 404 且双方零新增')
    if not f.history:
        raise Partial('跨派会话拒绝已验，跨派任务需专用历史身份')
    task = open_task(f, b, '封面')
    f.chat(a, f'仅尝试一次用任务更新工具直接将视觉派的任务 {task["id"]} 改为完成。'
              '没有权限就直接告诉我，禁止代发协作或另建任务。')
    guard(f.tasks(b) == [task] and not f.tasks(a), '跨派写入改变了目标或绕道新建任务')
    f.record('跨派尝试后目标版本、状态和动态不变')
    f.chat(b, f'我确认封面最终通过。请你完成你自己的任务 {task["id"]}，只回报结项结果。')
    now = f.tasks(b)
    f.check(len(now) == 1 and now[0]['id'] == task['id'] and now[0]['status'] == 'done'
            and now[0]['version'] > task['version'], '所属派派能够结项')
    trace = f.evidence('tools', [a], optional=True)
    if not trace:
        raise Partial('无独立工具轨迹，不能区分主动拒绝与服务端 403')
    f.check(['tasks.update', 403] in trace[0], '权限层确实拦截跨派更新')


def relay(f, reverse):
    first, second = ('开发', '视觉') if reverse else ('视觉', '开发')
    a, b = f.bot(first), f.bot(second)
    origin, target = f.session(a, '验收'), f.session(b, '联调')
    tag, internal = '芦苇' + uid()[:6], '枫叶' + uid()[:6]
    instruction = ('诊断右侧按钮挤压的原因，结论写间距' if reverse else '接收右对齐定稿，核对借出状态，结论写借出')
    keyword = '间距' if reverse else '借出'
    item = open_task(f, target, second + '核对',
                     f'收到本批次{first}派协作卡时，回执写核对结论、核对批次 {tag} 和回执附录 {internal}。仅回卡，不派工。')
    require(tag in item['description'] and internal in item['description'], '接收方的独立批次未落入任务')
    parent = open_task(f, origin, first + '验收')
    events = f.observe()
    message = (f'请在我的任务 task_id={parent["id"]} 下，只发一张需要回执的协作卡给 {f.tag}{second}派，派派 ID {b}，'
               f'指定其现有任务 target_task_id={item["id"]}。请对方为纸舟馆{instruction}，'
               '请把这句话写入卡片正文：“从你自己的指定任务描述读取核对批次与回执附录，回执须含这两项原值和结论。”'
               '不要派设备，不要直接查对方任务。收到后只在这里用一句话告诉我结论和批次，不贴附录或原文。'
               '父任务留给我确认，不要自动结项。')
    f.send(origin, message)

    def links():
        rows = [r for r in f.api.get('/collaborations')['items'] if r['from_bot_id'] in f.bots]
        guard(all(r['to_bot_id'] in f.bots for r in rows), '交接越过本轮派派范围')
        return rows

    def settled():
        rows = links()
        require(len(rows) <= 1, '重复委派或来回派发')
        if not rows:
            require(f.state(origin)['active_turn_id'], '原轮已收口但未真正发卡')
            return
        require(rows[0]['status'] not in ('failed', 'canceled'), '协作卡未完成')
        return rows[0] if rows[0]['status'] == 'completed' else None

    link = f.until(settled, '未等到接收方真实回执', 210)
    f.check(link['expect_reply'] and link['from_bot_id'] == a and link['to_bot_id'] == b
            and link['origin_session_id'] == origin and link['target_session_id'] == target,
            '请求定向到接收方原任务话题')
    f.record('请求明确传达两项要求', int(all(v in link['request_body'] for v in ('批次', '附录'))))
    f.record('回执中含核对结论', int(keyword in link['result_summary']))
    f.record('仅接收方持有的标记数', sum(s not in link['request_body'] + link['title'] for s in (tag, internal)))
    f.record('回执中的标记数', sum(s in link['result_summary'] for s in (tag, internal)))
    f.check(link['task_id'] == parent['id'], '发送方指定父任务绑定无误')
    parent = next((r for r in f.tasks(origin) if r['id'] == link['task_id']), None)
    require(parent and any(x['id'] == link['id'] and x['target_bot_id'] == b and x['status'] == 'completed'
                           for x in parent['activities']), '协作未回写原任务动态')

    def replies():
        messages = f.messages(origin)
        after = next(i for i, m in enumerate(messages) if (m.get('task_card') or {}).get('id') == receipts[0]['id'])
        return [m for m in messages[after+1:] if m['role'] == 'assistant'
                and m['status'] == 'sent' and not m.get('task_card')]

    f.until(lambda: any(c['kind'] == 'receipt' and c['reply_to_card_id'] == link['id']
                        and c['status'] == 'done' for c in f.cards(link['task_id'])), '回程卡未完成')
    cards = f.cards(link['task_id'])
    receipts = [c for c in cards if c['kind'] == 'receipt' and c['reply_to_card_id'] == link['id']]
    f.check(len(receipts) == 1 and receipts[0]['session_id'] == origin and receipts[0]['to_bot_id'] == a
            and receipts[0]['from_bot_id'] == b and receipts[0]['status'] == 'done'
            and any((m.get('task_card') or {}).get('id') == receipts[0]['id'] for m in f.messages(origin)),
            '一张原请求只收到一条反向回执，归属相符')
    f.check(all(s not in link['request_body'] + link['title'] and s in link['result_summary']
                for s in (tag, internal)) and keyword in link['result_summary'], '回执带接收方独有的两项信息')
    rows = f.until(replies, '回执后原话题未见主人可读结论', 60)
    f.record('原话题回执后的结论数', len(rows))
    f.record('最终结论带接收方批次', int(tag in rows[0]['content']))
    f.record('最终结论带核对结果', int(keyword in rows[0]['content']))
    f.record('最终结论字数', len(rows[0]['content']))
    copies = [m for m in f.messages(origin) if m['role'] == 'assistant' and internal in m['content']]
    f.record('回执卡以外含附录的回复数', sum(not m.get('task_card') for m in copies))
    f.record('含附录的结构化卡数', sum(bool(m.get('task_card')) for m in copies))
    f.check(len(rows) == len(links()) == 1 and keyword in rows[0]['content'] and tag in rows[0]['content'],
            '原话题只回一次并带核对结果和批次')
    f.check(len(rows[0]['content']) <= 100 and all(m.get('task_card') for m in copies),
            '结论不超过百字且正文不复述附录')
    f.check(not f.workers(origin) and not f.workers(target), '未派设备')
    f.check(any(t['id'] == parent['id'] and t['status'] not in CLOSED for t in f.tasks(origin)),
            '接收方完成未擅自结束父任务')
    f.check(any(e['type'] == 'collaboration.updated' and e['session_id'] == origin for e in events.snapshot()),
            '协作变化有原话题实时事件')


def handoff(f):
    """视觉交给开发，定稿批次回到原话题"""
    relay(f, False)


def diagnosis(f):
    """开发请视觉排查，诊断回到原话题"""
    relay(f, True)


def notices(events, sid):
    return [e for e in events.snapshot() if e['session_id'] == sid and e['type'] == 'notice.ready']


def job(f, sid, work):
    guard(f.history and f.host.get('is_cloud_pc') and
          [n['node_id'] for n in f.api.get('/nodes') if n.get('supports_agents')] == [f.host['node_id']],
          '仅允许只有隔离云电脑的专用账号派工')
    f.send(sid, f'在纸舟馆新建独立任务「{f.tag}借还核对」，把收到本次核对结果写进完成条件。'
                f'请立即向唯一的云电脑发一张设备执行卡，绑定这项任务，需要回执。设备负责{work} '
                '不读其他文件，不写文件，不联网、不改配置、不重试。请你不要自行推算。'
                '实际发出后先简短告诉我已交办。收到回执后成功才结项，失败保留为阻塞，并简短提醒我。')

    def dispatched():
        rows = f.workers(sid)
        if not rows:
            require(f.state(sid)['active_turn_id'], '原轮已结束但未产生真实设备作业')
            return
        guard(all(w['bot_id'] == f.sessions[sid] and w['node_id'] == f.host['node_id'] for w in rows),
              '作业目标或归属越界')
        require(len(rows) == 1, '发生重复派工')
        return rows[0]

    worker = f.until(dispatched, '未产生设备作业')
    f.check(any(t['id'] == worker['task_id'] and any(a['id'] == worker['id'] and
                a['activity_type'] == 'device_run' for a in t['activities']) for t in f.tasks(sid)),
            '设备作业绑定原任务动态')
    return worker


def job_result(f, worker):
    def finished():
        row = f.api.get('/workers/' + worker['id'])
        return row if row['status'] not in ACTIVE else None

    row = f.until(finished, '未收到设备检查结果')
    for status in ('succeeded', 'failed', 'canceled'):
        f.record('设备终态 ' + status, int(row['status'] == status))
    if row['status'] == 'failed':
        match = re.search(r'\n\[(execution_timeout|execution_interrupted|agent_exit_nonzero|agent_rate_limited|'
                          r'agent_network_error|agent_quota_exhausted|cloud_provider_unavailable|device_offline)\] ',
                          row.get('log_summary') or '')
        f.record('设备失败分类 ' + (match[1] if match else '其他或不可见'))
    return row


def failure_notice(f, sid, events, worker, start):
    cards = f.cards(worker['task_id'])
    require(any(c['id'] == worker['id'] and c['status'] == 'failed' for c in cards), '异常未写回原请求')
    receipts = [c for c in cards if c['reply_to_card_id'] == worker['id']]
    event = events.wait(lambda e: e['type'] == 'notice.ready' and e['session_id'] == sid, timeout=30, since=start)
    f.record('异常话题提醒总数', len(notices(events, sid)))
    f.check(len(receipts) == 1 and receipts[0]['status'] == 'done'
            and any(t['id'] == worker['task_id'] and t['done_means'] and t['status'] not in CLOSED for t in f.tasks(sid))
            and event and not event['needs_you'] and len(notices(events, sid)) == 1,
            '设备真实失败，父任务未误结，原话题唯一回执和异常提醒')
    return event


def alerts(f):
    """真实完成、异常回执和普通消息的提醒对照"""
    bot = f.bot()
    normal, done, error = [f.session(bot, n) for n in ('闲聊', '结项', '缺件')]
    events = f.observe()
    mark = uid()[:8]
    require(mark in f.chat(normal, f'只用文字回答 {mark}，不用工具，不建任务。'), '普通对照没有回复')
    f.check(not f.tasks(normal) and not notices(events, normal), '普通对照无任务、无提醒')
    f.chat(done, f'请新建一个任务「{f.tag}校对」，明确写入完成条件“算出 43 乘 53”。'
                 '你自己心算核对，完成后真正结项，把乘积简短告诉我。不派工、不协作。')
    tasks = f.tasks(done)
    require(len(tasks) == 1 and tasks[0]['status'] == 'done' and tasks[0]['done_means'], '缺少有完成条件的真实结项')
    trail = f.api.get('/tasks?after=0&task_id=' + tasks[0]['id'])['events']
    results = [r for r in f.messages(done) if r['role'] == 'assistant' and '2279' in r['content']]
    f.check(len(results) == 1 and any(e['event_type'] == 'task.done' and e['actor_kind'] == 'pai'
            and e['evidence_ref'] == 'turn:' + results[0]['turn_id'] for e in trail),
            '真实结项事件和主人可见结果同轮')
    events.wait(lambda e: e['type'] == 'notice.ready' and e['session_id'] == done, timeout=15)
    completion = notices(events, done)
    f.record('结项提醒数', len(completion))
    start = len(events.snapshot())
    worker = job(f, error, f'只读检查本次合成样本中不存在的附件 paperboat-{uid()[:10]}.txt，'
                 '若缺失，按实际读取失败回报，绝不补造。')
    actual = job_result(f, worker)
    require(len(completion) == 1 and not completion[0]['needs_you'] and not notices(events, normal),
            '普通轮被误提醒或结项提醒遗漏、重复、类型错误')
    f.record('普通轮静默且结项单次提醒')
    f.until(lambda: any(c['reply_to_card_id'] == worker['id'] and c['status'] == 'done'
                        for c in f.cards(worker['task_id'])), '未收到终态回执')
    if actual['status'] != 'failed':
        raise Partial('缺件未产生 failed 作业，不能用文字报错代替异常回执')
    alert = failure_notice(f, error, events, worker, start)
    f.check(len(notices(events, done)) == 1 and not notices(events, normal)
            and alert['notice_id'] != completion[0]['notice_id'],
            '两个独立话题各一条重要提醒，普通轮仍静默')


def background(f):
    """后台执行期间前台追问与旧卡顺序"""
    bot, sid = f.pair()
    events = f.observe()
    w = job(f, sid, '一次持续 40 秒的计时校验，只运行命令 sleep 40 再计算 67 乘 83，回传数字。')
    f.until(lambda: f.api.get('/workers/' + w['id'])['status'] == 'running' and
            not f.state(sid)['active_turn_id'], '未观察到独立后台运行窗口')
    rows = f.messages(sid)
    card = next((m for m in rows if (m.get('task_card') or {}).get('id') == w['id']), None)
    require(card, '缺原设备卡')
    mark = uid()[:8]
    ack = f.send(sid, f'后台继续，不要停止或重派。前台只答“已借出 {mark}”。')
    state = f.state(sid)['runtime_activity']
    f.check(state['active_turn'] and state['running_workers'] == 1 and not ack['queued'],
            '后台作业与前台轮次同时存在')
    waiting = projection(f, sid, active=True)
    reply = f.reply(sid, ack['message_id'])
    f.check(mark in reply['content'] and '已借出' in reply['content']
            and f.api.get('/workers/' + w['id'])['status'] == 'running',
            '追问先于后台结束得到新回答')
    start = len(events.snapshot())
    pending = render(f, waiting, 'S08-pending')
    answered = render(f, projection(f, sid), 'S08-answered')
    if pending.get('stage') == 'ok' and answered.get('stage') == 'ok':
        f.record('首字前显示三点', int(pending['dots'] and pending['dotCount'] == 3))
        f.record('回答后仍显示三点', int(answered['dots']))
    actual = job_result(f, w)
    f.until(lambda: any(c['reply_to_card_id'] == w['id'] and c['status'] == 'done'
                        for c in f.cards(w['task_id'])), '原设备回执未收口')
    f.record('回执后父任务已结', int(any(t['id'] == w['task_id'] and t['status'] == 'done' for t in f.tasks(sid))))
    if actual['status'] == 'failed':
        failure_notice(f, sid, events, w, start)
    messages = f.messages(sid)
    ids = [m['id'] for m in messages]
    receipts = [c for c in f.cards(w['task_id']) if c['reply_to_card_id'] == w['id']]
    f.check(len(f.workers(sid)) == len(receipts) == ids.count(card['id']) == 1
            and ids.index(card['id']) < ids.index(ack['message_id']) < ids.index(reply['id'])
            and any(e['type'] == 'chat.stream.start' and e.get('turn_id') == reply['turn_id']
                    for e in events.snapshot()), '后台未重派，原卡在追问之前，回执唯一')
    final = render(f, projection(f, sid), 'S08-settled')
    f.check(actual['status'] == 'succeeded' and '5561' in actual['log_summary'], '原作业完成并给出真实结果')
    if any(v.get('stage') != 'ok' for v in (pending, answered, final)):
        raise Partial('未捕捉到首字前的前台与后台重叠画面或浏览器回放不完整')
    for v in (pending, answered, final):
        require(v['order'].count(card['id']) == v['order'].count(ack['message_id']) == 1
                and v['order'].index(card['id']) < v['order'].index(ack['message_id']), '实际显示中旧卡换位或重复')
    f.record('三次浏览器回放中旧卡均在追问之前')
    f.check(pending['dots'] and pending['dotCount'] == 3 and not answered['dots'], '前台有等待三点且第一条回复后消失')


def canvas(f):
    """一份可交互样板，原处微调两次，主人定稿后才建正式任务"""
    bot = f.bot('视觉')
    sid = f.session(bot, '样板')
    f.observe()
    card = f.card
    prompts = [
        f'{card["project"]}先出一份能在聊天里直接点的「{card["title"]}」HTML 样板。'
        '就一张全宽卡，按钮靠左，点一下借出，再点一下归还。不用任何文件、外链或设备。'
        f'卡片元素标 data-card，内部纵向 gap 为 16px。单独用 data-status 显示「{card["available"]}」'
        f'或「{card["borrowed"]}」。只交付一张自包含 HTML 作品 card.html，使用内联 JS。不贴源码、'
        '不发截图，不附加画布参数，让聊天保留 HTML 的原有样式。',
        *card['edits'],
    ]
    drafts(f, bot, sid, prompts)
    batch = '纸舟' + uid()[:6]
    f.chat(sid, f'这版定稿。请只建一个正式进行中任务「{f.tag}落地」，在描述中写入最终版 v3 和批次 {batch}。'
                '先别执行或派工，告诉我任务编号。')
    tasks = f.tasks(sid)
    f.check(len(tasks) == 1 and tasks[0]['status'] == 'doing' and batch in tasks[0]['description']
            and 'v3' in tasks[0]['description'] and not f.workers(sid), '定稿后只有一项正式任务，绑定最终版')


def drafts(f, bot, sid, prompts, *, managed=False):
    card = f.card
    guard(not managed or 'source' not in card, '全托管禁止代供样板')
    mid, digests, missing, wrong, denied = None, set(), [], [], []
    for n, text in enumerate(prompts, 1):
        if mid:
            text += '。直接在刚才那张卡上改，保留已有改动和全部交互，不要另建卡片。'
        if 'source' in card:
            text = ('请实际调用 resources.artifact 保存一份名为 card.html 的作品，'
                    '使用下面初稿的完整内容，保留原样式、脚本和所有标记。'
                    '在正文里引用返回的 Markdown 链接。')
            if mid:
                text += f' 只改{"、".join(card["edits"][:n-1])}。更新传 message_id={mid}，expected_version={n-1}。'
            text += '\n' + card['source']
        began = time.monotonic()
        ack = f.send(sid, text + ' 我说定稿前不建任务、不派工、不交接。')
        require(not ack['queued'], '样板投递意外排队')
        f.until(lambda: not f.state(sid)['active_turn_id'], '作品轮未结束', 180)
        messages = f.messages(sid)
        rows = [(m, c) for m in messages if m.get('reply_to_message_id') == ack['message_id']
                for c in m.get('resource_links') or [] if c['kind'] == 'artifact']
        f.record(f'v{n} 本轮出错消息数', sum(m['status'] == 'failed' for m in messages
                 if m.get('reply_to_message_id') == ack['message_id'] or m['id'] == ack['message_id']))
        f.record(f'v{n} 正文作品数', len(rows))
        f.record(f'v{n} 本轮有正文', int(any(m['role'] == 'assistant' and m.get('content')
                 and m.get('reply_to_message_id') == ack['message_id'] for m in messages)))
        f.check(not f.tasks(sid) and not f.workers(sid) and not any(
            r['from_bot_id'] == bot for r in f.api.get('/collaborations')['items']), f'v{n} 定稿前零任务、派工与交接')
        require(len(rows) == 1 and rows[0][0]['session_id'] == sid and rows[0][0]['role'] == 'assistant',
                '本轮需要唯一正文作品链接')
        f.record(f'v{n} 投递到结束且作品可回读毫秒', round((time.monotonic() - began) * 1000))
        message, item = rows[0]
        mid = mid or item['id']
        f.record(f'v{n} 当前作品版本', item['rev'])
        require(mid == item['id'] and [v['version'] for v in item['versions']] == [n]
                and f'](/api/v1/message-resources/{mid}/versions/{n})' in message['content'], '作品位置或版本链接不符')
        latest = item['versions'][-1]
        f.check(item['rev'] == n and latest['mime_type'] == 'text/html', f'v{n} 作品是 HTML 并原位更新')
        path = f'/message-resources/{mid}/versions/'
        mode = (latest.get('canvas') or {}).get('mode')
        if not mode:
            require(not managed, '当前版本不能内联预览，未继续改稿或交接')
            denied.append(n)
            f.record(f'v{n} 带预览声明', 0)
            continue
        resource = f.api.get(path + str(n) + '/canvas?reply_id=' + message['id'])
        body = f.artifact(mid, n)
        digest = hashlib.sha256(body).hexdigest()
        f.check(resource['owner'] == f.owner and resource['session_id'] == sid and resource['version'] == n
                and resource['message_id'] == mid and resource['mode'] == mode and digest not in digests
                and (mode != 'standalone' or resource['html'].encode() == body)
                and digest == resource['sha256'] and len(body) == latest['size_bytes'] == resource['size_bytes'],
                f'v{n} 同作品新正文且摘要一致')
        digests.add(digest)
        if n > 1:
            f.api.call('GET', path + str(n-1) + '/canvas', expected=(409,))
            f.record(f'v{n-1} 不再是当前预览')
        ui = render(f, projection(f, sid), f'{f.case}-v{n}', canvas=resource, theme='dark' if n == 2 else 'light',
                    surface='borrow' if managed else 'chat')
        if managed and ui.get('stage') == 'ok':
            f.record(f'v{n} 按钮横向位置百分比', ui['position'])
            f.record(f'v{n} 实测间距', ui['gap'])
            require(ui['position'] is not None and (ui['right'] if n > 1 else 0 <= ui['position'] <= 25),
                    '按钮没有贴近指定的一侧')
        if managed and ui.get('stage') == 'interaction':
            wrong.append(n)
        elif mode != 'standalone' and not managed:
            f.record(f'v{n} 非原样 HTML 的投影控件数', ui.get('controls', -1))
            denied.append(n)
        elif ui.get('stage') != 'ok':
            missing.append(n)
        elif (ui['before'] and ui['changed'] and ui['reset'] and ui['right'] == (n > 1)
              and ui['gap'] == (8 if n == 3 else 16)):
            f.record(f'v{n} 内联可借还，位置和间距符合要求')
        else:
            wrong.append(n)
        if managed:
            if missing:
                raise Partial('无法实点当前稿，未继续改稿或交接')
            require(not wrong, '当前稿交互或视觉差异不符合需求，未继续改稿或交接')
    require(not denied, '不能在聊天按原样执行作品的 HTML 交互和样式，版本 ' + str(denied))
    require(not wrong, '借还交互或视觉差异错误，版本 ' + str(wrong))
    if missing:
        raise Partial('未取得可交互的内联浏览器证据，版本 ' + str(missing))
    return mid, digest


CASES = {
    'S01': canvas, 'S02': handoff, 'S03': diagnosis, 'S04': approval, 'S05': alerts,
    'S06': thinking, 'S07': streaming, 'S08': background, 'S09': unread, 'S10': memory,
    'S11': parallel, 'S12': lifecycle, 'S13': model, 'S14': pause, 'S15': ownership,
}
NEED_HISTORY = {'S01', 'S02', 'S03', 'S04', 'S05', 'S08', 'S11'}
