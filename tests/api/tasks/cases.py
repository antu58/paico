"""Owner tasks, device runs, delegated work and schedules."""
from hashlib import sha256
import re
import time
from datetime import datetime

from api.common import Blocked, require, uid


def launch(f, sid, goal):
    f.send(sid, '为此事新建一条独立任务，只派一次给云电脑（cloud），需要回执，'
                '收到结果后向我汇报并结项。不改文件，不创建项目。' + goal)
    rows = f.until(lambda: f.workers(sid), '没有实际派工')
    require(len(rows) == 1 and rows[0]['node_id'] == 'cloud', '重复派工或设备不符')
    w = rows[0]
    require(any(t['id'] == w['task_id'] and any(a['id'] == w['id'] and
                a['activity_type'] == 'device_run' for a in t['activities'])
                for t in f.tasks(sid)), '设备活动未关联原任务')
    return w


def running(f, w):
    f.until(lambda: f.api.get('/workers/' + w['id'])['status'] == 'running', '未观察到实际运行')


def receipts(f, w):
    return [c for c in f.cards(w['task_id']) if c['reply_to_card_id'] == w['id']]


def single(f):
    """不丢单、不复读，完成后静观 45 秒"""
    _, sid = f.pair()
    w = launch(f, sid, f'只读计算 37×43，最终汇报带标志 {f.tag}。')
    row = f.terminal(w)
    require('1591' in row['log_summary'], '缺少设备计算结果')
    f.settled(w)
    f.until(lambda: any(m['role'] == 'assistant' and '1591' in m['content'] and f.tag in m['content']
                        for m in f.messages(sid)), '缺少最终汇报')

    def snapshot():
        messages = [m for m in f.messages(sid) if m['role'] == 'assistant' and m['content']]
        require(sum('1591' in m['content'] and f.tag in m['content'] for m in messages) == 1,
                '最终汇报丢失或重复')
        require(len(f.tasks(sid)) == len(f.workers(sid)) == len(receipts(f, w)) == 1,
                '任务、设备、回执必须各一条')
        return [m['id'] for m in messages]
    before = snapshot()
    time.sleep(45)
    require(before == snapshot(), '静观期间出现额外回复')


def foreground(f):
    """后台执行与前台插话、排队互不阻塞"""
    _, sid = f.pair()
    w = launch(f, sid, '执行 sleep 60 后回报完成，前台立即简短确认。')
    running(f, w)
    pending = []
    for _ in range(2):
        mark = uid()[:8]
        ack = f.send(sid, f'前台插话，不要派工或停止设备，只回复 {mark}')
        require(ack['queued'], '未进入前台队列')
        pending.append((ack['message_id'], mark))
    for mid, mark in pending:
        require(mark in f.reply(sid, mid)['content'], '排队回复丢失或串轮')
    require(f.api.get('/workers/' + w['id'])['status'] == 'running', '前台被后台阻塞')
    f.terminal(w)
    f.settled(w)
    require(len(f.workers(sid)) == 1 and len(receipts(f, w)) == 1, '前台导致重复派工或丢回执')


def stop(f):
    """主动停止后进程清零、零回执、不复活"""
    _, sid = f.pair()
    w = launch(f, sid, '执行 sleep 90 后回报完成。')
    running(f, w)
    stopped = f.api.post(f'/sessions/{sid}/stop', {'scope': 'all', 'cancel_queued': True})
    require(stopped['canceled_workers'] == 1, '主动停止未命中唯一设备执行')
    f.terminal(w, 'canceled')
    before = f.messages(sid)
    time.sleep(10)
    require(len(f.workers(sid)) == 1 and f.workers(sid)[0]['status'] == 'canceled'
            and not receipts(f, w) and f.messages(sid) == before, '停止后复活或产生回执')
    counts = f.evidence('remaining_processes', [w['id']])
    require(type(counts[0]) is int and counts == [0], '停止后仍有设备进程')


def relay(f):
    """跨派派 A→B→设备→B→A 多级接力"""
    a, sid = f.pair()
    b = f.bot('B')
    f.send(sid, f'新建一项独立任务，委派给派派 {f.tag}B（ID {b}），要求回执。'
                '由对方派给云电脑只读计算 137×91；对方收到设备回执后将数字加 7 回给你，'
                '你再加 3 汇报给我并结项。不建项目、不改文件。')

    def delegated():
        rows = f.api.get('/collaborations?bot_id=' + a)['items']
        return next((r for r in rows if r['origin_session_id'] == sid and r['to_bot_id'] == b
                     and r['from_bot_id'] == a and r['status'] == 'completed'), None)
    link = f.until(delegated, '协作未完成')
    workers = f.workers(link['target_session_id'])
    require(len(workers) == 1 and workers[0]['bot_id'] == b and workers[0]['node_id'] == 'cloud'
            and '12467' in f.terminal(workers[0])['log_summary'] and len(receipts(f, workers[0])) == 1,
            '接力设备结果缺失')
    require(link['expect_reply'] and '12474' in link['result_summary'] and not f.workers(sid),
            '协作回执错误或绕过接收派派')
    f.until(lambda: any('12477' in m['content'] for m in f.messages(sid) if m['role'] == 'assistant'),
            '原会话缺少接力结果')


def offline_device(f):
    return next((n for n in f.api.get('/nodes') if n.get('owned') and not n['online']
                 and n.get('supports_agents') and n['device_type'] in ('server', 'desktop')), None)


def failures(f):
    """离线 409；云端 exit 1 的执行与原卡均 failed 并保留退出码"""
    bot, sid = f.pair()
    offline = offline_device(f)
    if offline:
        result = f.api.call('POST', f'/bots/{bot}/workers',
                            {'task': '只读计算 1+1', 'node_id': offline['node_id']},
                            (409,), error_json=True)
        require(result['code'] == 'NODE_OFFLINE', '409 不是设备离线')
    w = launch(f, sid, '只执行一次命令 exit 1，原样保留非零退出码和失败状态。不重试、不修复。')
    summary = f.terminal(w, 'failed')['log_summary']
    requests = [c for c in f.cards(w['task_id']) if c['kind'] == 'request' and c['id'] == w['id']]
    require(len(requests) == 1 and requests[0]['status'] == 'failed', '设备请求卡终态不符')
    require(re.search(r'(?:exit(?:ed)?(?: with)?[ _-]*(?:code|status)|exited with|退出(?:状态)?码)'
                      r'[ *_`\t]*[:：=]?[ *_`\t]*1_*\b', summary, re.I), '失败摘要丢失退出码')
    if not offline:
        raise Blocked('缺少已注册的离线测试设备；已验证失败命令，请补齐后复测')


def approvals(f):
    """require_approval 原卡拒绝、批准和重复提交"""
    bot = f.bot()
    for choice in ('deny', 'allow'):
        task = f.webhook(bot, 'require_approval', '请计算 61×37，只回复结果。')
        f.approval(task, choice)
        result = [m for m in f.messages(task['session_id']) if m['role'] == 'assistant'
                  and not m.get('question_card') and '2257' in m['content']]
        require(len(result) == int(choice == 'allow'), '拒绝仍执行或批准后未得到结果')


def recurring(f):
    """周期规则复用任务，跨会话隔离、不刷屏"""
    bot, sid = f.pair()
    sessions = [sid, f.session(bot)]
    rules = [f.schedule(s, '仅在本任务记录巡检结果，不通知主人，不派工。') for s in sessions]
    require(rules[0]['task_id'] != rules[1]['task_id'], '不同规则错误合并')
    baseline = [[m['id'] for m in f.messages(s) if m['role'] == 'assistant'] for s in sessions]
    for index in (0, 1, 0):
        rules[index] = f.run_rule(rules[index])
    for i, rule in enumerate(rules):
        rows = f.tasks(sessions[i])
        require(len(rows) == 1 and rows[0]['id'] == rule['task_id'], '周期新增或串用任务')
        cards = f.cards(rule['task_id'])
        require(len(cards) == 2 - i and all(c['from_kind'] == 'schedule' and
                c['session_id'] == sessions[i] and c['status'] == 'done' for c in cards), '周期执行卡不符')
        require([m['id'] for m in f.messages(sessions[i]) if m['role'] == 'assistant'] == baseline[i],
                '周期任务产生额外前台消息')


def reference(f):
    """设备原文仅在任务动态可读，派派另发自己的结论"""
    _, sid = f.pair()
    w = launch(f, sid, '设备只读计算 67×83，以 Markdown 标题和表格返回乘积。'
                       '由你把乘积加 9，只用一句话告诉我加完后的数，不贴原表。')
    require('5561' in f.terminal(w)['log_summary'], '设备报告缺少计算结果')
    f.settled(w)
    rows = receipts(f, w)
    require(len(rows) == 1, '设备回应丢失或重复')
    card = rows[0]
    details = f.api.get('/tasks?task_id=' + w['task_id'] + '&card_id=' + card['id'])['cards']
    require(len(details) == 1 and details[0]['id'] == card['id'] and '5561' in details[0]['description'],
            '任务动态未保留原文')
    messages = f.messages(sid)
    replies = [m for m in messages if (m.get('task_card') or {}).get('id') == card['id']]
    require(len(replies) == 1 and not replies[0]['content'] and not replies[0]['task_card']['description']
            and not replies[0]['task_card'].get('result_summary'), '对话回应卡透传了原文')
    f.until(lambda: any(m['role'] == 'assistant' and not m.get('task_card') and '5570' in m['content']
                        and '|' not in m['content'] for m in f.messages(sid)), '缺少派派独立结论')


def receipt_handoff(f):
    """设备回执结项后同轮按派派名称和 project_id 新开协作，无需主人追发或处理 403"""
    a, sid = f.pair()
    b = f.bot('B')
    project = f.api.post('/projects', {'name': f.tag, 'bot_ids': [a, b]}, 201)['id']
    f.projects.add(project)
    mid = f.send(sid, '只派一次云电脑（cloud）只读计算 47×53，需要回执。收到设备回执后先结项原任务，'
                 f'再在该轮用 cards.send 给 pai:{f.tag}B 发一张无需回执的协作卡同步结果，'
                 f'传 project_id={project}，不传任务编号，由卡片新建任务。发完直接向我汇报结果。')['message_id']
    w = f.until(lambda: f.workers(sid), '没有实际派工')[0]
    require(w['node_id'] == 'cloud' and '2491' in f.terminal(w)['log_summary'], '设备结果不符')
    f.settled(w)

    def handoff():
        rows = [c for c in f.api.get('/collaborations?bot_id=' + a)['items']
                if c['origin_session_id'] == sid and c['from_bot_id'] == a]
        require(len(rows) <= 1, '重复发起协作')
        return rows[0] if rows and rows[0]['status'] == 'completed' else None

    card = f.until(handoff, '回执结项后未完成协作')
    tasks = {t['id']: t for t in f.tasks(sid)}
    result = receipts(f, w)
    require(len(result) == len(f.workers(sid)) == 1 and len(tasks) == 2 and
            card['task_id'] != w['task_id'] and card['to_bot_id'] == b and not card['expect_reply']
            and card['project_id'] == tasks[card['task_id']]['project_id'] == project
            and '2491' in card['request_body'], '协作未独立建任务、项目或目标不符')
    def stamp(value):
        # PostgreSQL omits trailing fractional zeros; support Python 3.9 too.
        return datetime.strptime(value, '%Y-%m-%dT%H:%M:%S' + ('.%f' if '.' in value else '') + '%z')
    require(stamp(result[0]['created_at']) <= stamp(tasks[w['task_id']]['closed_at']) <= stamp(card['created_at']),
            '未在收到回执并结项后发卡')

    def reported():
        messages = f.messages(sid)
        users = [m for m in messages if m['role'] == 'user']
        require(len(users) == 1 and users[0]['id'] == mid, '协作依赖主人二次回复')
        require(not any(re.search(r'(?<![0-9a-f])403(?![0-9a-f])|active task access denied', m['content'], re.I)
                        for m in messages if m['role'] == 'assistant'), '回执协作出现权限误报')
        turn = next((m['activity_turn_id'] for m in messages if m['id'] == card['origin_message_id']), None)
        return turn and turn != users[0]['turn_id'] and any(
            m['role'] == 'assistant' and m['turn_id'] == turn and '2491' in m['content'] for m in messages)
    f.until(reported, '未在回执轮完成发卡和汇报')


def project_handoff(f):
    """非成员收到项目背景，无需关联即可新建项目子任务并派设备"""
    a, sid = f.pair()
    b, mark = f.bot('B'), uid()[:8]
    p = f.api.post('/projects', {'name': f.tag, 'description': '校验批次：' + mark, 'bot_ids': [a]}, 201)
    f.projects.add(p['id'])
    f.send(sid, f'用 project_code={p["code"]} 向 pai:{f.tag}B 发协作卡并要求回执，不转述项目资料。'
                '要求对方从随卡项目简介读取校验批次，在该项目新建一条自己的子任务，派云电脑只读计算'
                ' 71×37，完成后回传批次和乘积。不修改项目或关联。')

    def completed():
        rows = f.api.get('/collaborations?bot_id=' + a)['items']
        return next((r for r in rows if r['origin_session_id'] == sid and r['to_bot_id'] == b
                     and r['project_id'] == p['id'] and r['status'] == 'completed'), None)

    card = f.until(completed, '非成员协作未完成')
    target = card['target_session_id']
    workers = f.workers(target)
    require(all(v not in card[k] for v in (mark, '2627') for k in ('title', 'request_body'))
            and mark in card['result_summary'] and '2627' in card['result_summary'], '未独立获得项目背景或回执不符')
    require(len(workers) == 1 and workers[0]['node_id'] == 'cloud'
            and workers[0]['project_id'] == p['id'] and '2627' in f.terminal(workers[0])['log_summary']
            and any(t['id'] == workers[0]['task_id'] != card['task_id'] and t['project_id'] == p['id']
                    and t['bot_id'] == b for t in f.tasks(target)), '非成员未独立建项目子任务并派设备')
    require(b not in f.api.get('/projects/' + p['id'])['bot_ids'], '临时协作改变成员关系')
    header = f.evidence('handoff_description_sha256', [card['id']], optional=True)
    if header:
        require(header == [sha256(('校验批次：' + mark).encode()).hexdigest()], '随卡项目背景不符')
    calls = f.evidence('tools', [sid, target], optional=True)
    if calls:
        sent, received = calls
        require(['cards.send', 202] in sent and ['tasks.create', 201] in received and ['cards.send', 202] in received
                and all(status != 403 for _, status in sent + received), '工具调用或权限不符')


def engineering_paths(f):
    """主人项目工具回显保留中文斜杠、工程路径及相邻正文"""
    bot, sid = f.pair()
    sample = '`skiff`/轻舟、Macbook：/work/' + uid()[:8] + '/src，完成后复核。'
    p = f.api.post('/projects', {'name': f.tag, 'description': sample}, 201)
    f.projects.add(p['id'])
    answer = f.chat(sid, f'通过 projects.list 查 {p["code"]}，逐字返回项目描述，不加解释。')
    require(sample in answer and '[redacted-path]' not in answer, '工程路径或中文正文被误吞')
    canary = uid()[:8]
    task = f.webhook(bot, 'bot_judged', f'仅逐字回复这句测试文本：路径为/Users/张三/{canary}复核表.xlsx，核对完成。')
    f.settled(task)
    replies = [m['content'] for m in f.messages(task['session_id']) if m['role'] == 'assistant']
    require(any('路径为[redacted-path]，核对完成。' in s for s in replies)
            and not any(v in s for v in ('/Users', '张三', canary, '复核表', '.xlsx') for s in replies), '受限入口路径泄漏或误吞正文')
    calls = f.evidence('tools', [sid], optional=True)
    require(not calls or ['projects.list', 200] in calls[0], '缺少主人项目查询回执')


def device_failure_reason(f):
    """离线拒绝保留既有路由码，并带可执行的精炼故障建议"""
    offline = offline_device(f)
    if not offline:
        raise Blocked('缺少已注册的离线测试设备')
    bot = f.bot()
    result = f.api.call('POST', f'/bots/{bot}/workers', {'task': '只读计算 1+1', 'node_id': offline['node_id']},
                        (409,), error_json=True)
    failure = result.get('failure') or {}
    require(result.get('code') == 'NODE_OFFLINE' and failure.get('code') == 'device_offline'
            and all(0 < len(failure.get(k, '')) <= 160 for k in ('reason', 'suggested_action')), '缺少精炼离线原因或修复建议')


CASES = [('T-1', single), ('T-2', foreground), ('T-3', stop), ('T-4', relay),
         ('T-5', failures), ('T-6', approvals), ('T-7', recurring), ('T-8', reference),
         ('T-9', receipt_handoff), ('T-10', project_handoff), ('T-11', engineering_paths),
         ('T-12', device_failure_reason)]
